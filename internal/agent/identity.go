// Package agent is the agent side of the hub connection: it enrolls with a
// pinned CA, persists the identity (key, certificate, CA), renews the
// certificate and dials the hub over mTLS.
package agent

import (
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	identityDir   = "agent"
	keyFile       = "agent.key"
	certFile      = "agent.crt"
	caFile        = "ca.pem"
	metaFile      = "agent.json"
	cacheKeyInfo  = "hortix policy cache v1"
	renewFraction = 3
)

type meta struct {
	AgentID    string    `json:"agent_id"`
	Name       string    `json:"name"`
	EnrolledAt time.Time `json:"enrolled_at"`
}

// Identity is the agent's enrolled identity. The certificate can be swapped
// by Renew while connections are being made; the key and CA never change.
type Identity struct {
	dir     string
	agentID uuid.UUID
	name    string
	key     *ecdsa.PrivateKey
	caPEM   []byte
	caPool  *x509.CertPool

	mu   sync.RWMutex
	cert tls.Certificate
	leaf *x509.Certificate
}

// LoadIdentity reads the identity stored under dir. It returns an error
// wrapping os.ErrNotExist when the agent is not enrolled (agent.json absent)
// and a descriptive error when the stored identity is incomplete or invalid.
func LoadIdentity(dir string) (*Identity, error) {
	base := filepath.Join(dir, identityDir)
	metaBytes, err := os.ReadFile(filepath.Join(base, metaFile)) //nolint:gosec // base is the agent data directory chosen by the operator
	if err != nil {
		return nil, fmt.Errorf("read agent identity: %w", err)
	}
	var m meta
	if err := json.Unmarshal(metaBytes, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", metaFile, err)
	}
	id, err := uuid.Parse(m.AgentID)
	if err != nil {
		return nil, fmt.Errorf("parse agent id in %s: %w", metaFile, err)
	}
	read := func(name string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(base, name)) //nolint:gosec // fixed file names under the agent data directory
		if err != nil {
			// Not ErrNotExist: the enrollment is marked complete but damaged.
			return nil, fmt.Errorf("incomplete agent identity, read %s: %v", name, err)
		}
		return b, nil
	}
	keyPEM, err := read(keyFile)
	if err != nil {
		return nil, err
	}
	certPEM, err := read(certFile)
	if err != nil {
		return nil, err
	}
	caPEM, err := read(caFile)
	if err != nil {
		return nil, err
	}
	key, err := parseKey(keyPEM)
	if err != nil {
		return nil, err
	}
	cert, leaf, err := parseCert(certPEM, key)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("parse %s: no certificate", caFile)
	}
	return &Identity{dir: dir, agentID: id, name: m.Name, key: key, caPEM: caPEM, caPool: pool, cert: cert, leaf: leaf}, nil
}

func parseKey(keyPEM []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, fmt.Errorf("parse %s: no PEM block", keyFile)
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", keyFile, err)
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("parse %s: not an ECDSA key", keyFile)
	}
	return key, nil
}

// parseCert parses a PEM leaf certificate and checks that it belongs to key.
func parseCert(certPEM []byte, key *ecdsa.PrivateKey) (tls.Certificate, *x509.Certificate, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return tls.Certificate{}, nil, fmt.Errorf("parse %s: no certificate", certFile)
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("parse %s: %w", certFile, err)
	}
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || !pub.Equal(key.Public()) {
		return tls.Certificate{}, nil, errors.New("agent certificate does not match the agent key")
	}
	return tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: key, Leaf: leaf}, leaf, nil
}

// AgentID is the id the hub assigned at enrollment.
func (i *Identity) AgentID() uuid.UUID { return i.agentID }

// Name is the name the agent enrolled with.
func (i *Identity) Name() string { return i.name }

// NeedsRenewal reports whether less than a third of the certificate's
// validity is left at now.
func (i *Identity) NeedsRenewal(now time.Time) bool {
	i.mu.RLock()
	leaf := i.leaf
	i.mu.RUnlock()
	return leaf.NotAfter.Sub(now) < leaf.NotAfter.Sub(leaf.NotBefore)/renewFraction
}

// TLSConfig is the client configuration for dialling the hub: it trusts only
// the stored CA and presents whatever certificate is current at handshake
// time, so connections made after Renew use the new one.
func (i *Identity) TLSConfig(serverName string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs:    i.caPool,
		ServerName: serverName,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			i.mu.RLock()
			defer i.mu.RUnlock()
			c := i.cert
			return &c, nil
		},
	}
}

// CacheKey derives the policy cache key from the private key (HKDF-SHA256 over
// its PKCS#8 DER). It is stable across reloads and renewals, because Renew
// keeps the key.
func (i *Identity) CacheKey() [32]byte {
	der, err := x509.MarshalPKCS8PrivateKey(i.key)
	if err != nil {
		// Cannot happen for a key that parsed or was generated here.
		panic(fmt.Sprintf("marshal agent key: %v", err))
	}
	out, err := hkdf.Key(sha256.New, der, nil, cacheKeyInfo, 32)
	if err != nil {
		panic(fmt.Sprintf("derive cache key: %v", err))
	}
	var k [32]byte
	copy(k[:], out)
	return k
}

func (i *Identity) swapCert(certPEM []byte) error {
	cert, leaf, err := parseCert(certPEM, i.key)
	if err != nil {
		return err
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: i.caPool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("verify agent certificate: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(i.dir, identityDir), certFile, certPEM, 0o600); err != nil {
		return fmt.Errorf("persist agent certificate: %w", err)
	}
	i.mu.Lock()
	i.cert, i.leaf = cert, leaf
	i.mu.Unlock()
	return nil
}
