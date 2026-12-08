// Package ca is the hub's internal certificate authority. On first start it
// generates a self-signed ECDSA P-384 root, seals it with the hub's master
// key and stores it as a setting; afterwards it signs agent client
// certificates from CSRs and issues the gRPC server certificate. It knows
// nothing about gRPC: the transport layer verifies chains against Pool and
// reads the agent identity with AgentIDFromCert.
package ca

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/noixdev/hortix/internal/secretbox"
)

// Sentinel errors.
var (
	// ErrBadIdentity rejects a certificate that is not a hortix agent's.
	ErrBadIdentity = errors.New("bad client identity")
	// ErrNotReady reports use before Ensure.
	ErrNotReady = errors.New("CA not initialised; call Ensure first")
	// ErrCASealed marks failures producing or unsealing the stored CA.
	ErrCASealed = errors.New("sealed CA material unusable")
	// ErrInvalidInput rejects a malformed agent name.
	ErrInvalidInput = errors.New("invalid input")
)

const (
	commonName     = "hortix-ca"
	settingKey     = "ca"
	agentCNPrefix  = "hortix-agent "
	agentURIPrefix = "urn:hortix:agent:"

	rootValidity = 3650 * 24 * time.Hour
	// LeafValidity is the lifetime of agent and server certificates.
	LeafValidity = 90 * 24 * time.Hour
	// clockSkew backdates leaf NotBefore to tolerate unsynchronised clocks.
	clockSkew = 5 * time.Minute

	maxAgentNameRunes = 64
)

// Store is the slice of the hub store the CA needs.
type Store interface {
	Setting(ctx context.Context, key string) ([]byte, bool, error)
	CreateSetting(ctx context.Context, key string, v []byte) (created bool, err error)
}

// blob is what is sealed into the setting: the root certificate and its
// PKCS#8 private key, both DER.
type blob struct {
	CertDER []byte `json:"cert_der"`
	KeyDER  []byte `json:"key_der"`
}

// CA issues certificates from the hub's root. Ensure must run before any
// other method. A CA is safe for concurrent use after Ensure.
type CA struct {
	store Store
	box   *secretbox.Box
	now   func() time.Time

	key  *ecdsa.PrivateKey
	cert *x509.Certificate
	pool *x509.CertPool

	srv serverCache
}

// New wires the store, the sealing box and the clock.
func New(st Store, box *secretbox.Box, now func() time.Time) *CA {
	return &CA{store: st, box: box, now: now}
}

func aad() []byte { return []byte("ca:" + commonName) }

// Ensure adopts the stored root or, when none is stored, generates, seals and
// stores one. A stored blob that does not open is an error, never a silent
// regeneration.
func (c *CA) Ensure(ctx context.Context) error {
	sealed, found, err := c.store.Setting(ctx, settingKey)
	if err != nil {
		return fmt.Errorf("load CA: %w", err)
	}
	var b blob
	if found {
		if b, err = c.open(sealed); err != nil {
			return err
		}
	} else {
		if b, err = c.generate(); err != nil {
			return err
		}
		plain, err := json.Marshal(b)
		if err != nil {
			return fmt.Errorf("%w: encode CA: %v", ErrCASealed, err)
		}
		out, err := c.box.Seal(plain, aad())
		if err != nil {
			return fmt.Errorf("%w: seal CA: %v", ErrCASealed, err)
		}
		created, err := c.store.CreateSetting(ctx, settingKey, out)
		if err != nil {
			return fmt.Errorf("save CA: %w", err)
		}
		if !created {
			// Another process stored a root first: discard ours and adopt
			// the stored one, never overwrite it.
			stored, found, err := c.store.Setting(ctx, settingKey)
			if err != nil {
				return fmt.Errorf("reload CA: %w", err)
			}
			if !found {
				return fmt.Errorf("%w: stored CA vanished", ErrCASealed)
			}
			if b, err = c.open(stored); err != nil {
				return err
			}
		}
	}
	return c.adopt(b)
}

func (c *CA) open(sealed []byte) (blob, error) {
	plain, err := c.box.Open(sealed, aad())
	if err != nil {
		return blob{}, fmt.Errorf("%w: open sealed CA: %v", ErrCASealed, err)
	}
	var b blob
	if err := json.Unmarshal(plain, &b); err != nil {
		return blob{}, fmt.Errorf("%w: decode sealed CA: %v", ErrCASealed, err)
	}
	return b, nil
}

func (c *CA) adopt(b blob) error {
	k, err := x509.ParsePKCS8PrivateKey(b.KeyDER)
	if err != nil {
		return fmt.Errorf("%w: parse CA key: %v", ErrCASealed, err)
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return fmt.Errorf("%w: CA key is not ECDSA", ErrCASealed)
	}
	cert, err := x509.ParseCertificate(b.CertDER)
	if err != nil {
		return fmt.Errorf("%w: parse CA certificate: %v", ErrCASealed, err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	c.key, c.cert, c.pool = key, cert, pool
	return nil
}

func (c *CA) generate() (blob, error) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), crand.Reader)
	if err != nil {
		return blob{}, fmt.Errorf("%w: generate CA key: %v", ErrCASealed, err)
	}
	serial, err := newSerial()
	if err != nil {
		return blob{}, fmt.Errorf("%w: draw CA serial: %v", ErrCASealed, err)
	}
	now := c.now()
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              now.Add(rootValidity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(crand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return blob{}, fmt.Errorf("%w: self-sign CA certificate: %v", ErrCASealed, err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return blob{}, fmt.Errorf("%w: marshal CA key: %v", ErrCASealed, err)
	}
	return blob{CertDER: der, KeyDER: keyDER}, nil
}

// leaf is the shape shared by every leaf the CA signs.
func (c *CA) leaf(cn string, validity time.Duration, eku x509.ExtKeyUsage) (*x509.Certificate, error) {
	serial, err := newSerial()
	if err != nil {
		return nil, fmt.Errorf("draw serial: %w", err)
	}
	now := c.now()
	return &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              now.Add(validity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{eku},
		BasicConstraintsValid: true,
	}, nil
}

// Pool is the trust pool for client verification. It panics before Ensure:
// a nil pool would make verification fail open or crash far from the cause.
func (c *CA) Pool() *x509.CertPool {
	if c.pool == nil {
		panic("ca: Pool called before Ensure")
	}
	return c.pool
}

// VerifyClient verifies leaf against the root for client authentication at
// the injected time and returns the agent id from its SAN. Every failure
// wraps ErrBadIdentity.
func (c *CA) VerifyClient(leaf *x509.Certificate) (uuid.UUID, error) {
	if leaf == nil {
		return uuid.Nil, fmt.Errorf("%w: no certificate", ErrBadIdentity)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots:       c.Pool(),
		CurrentTime: c.now(),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		return uuid.Nil, fmt.Errorf("%w: verify certificate: %v", ErrBadIdentity, err)
	}
	return AgentIDFromCert(leaf)
}

// SerialHex is the canonical serial string stored in the registry: the
// certificate serial in lowercase hex.
func SerialHex(c *x509.Certificate) string { return c.SerialNumber.Text(16) }

// CAPEM is the root certificate as PEM.
func (c *CA) CAPEM() []byte { return pemCert(c.cert.Raw) }

// Pin is the SHA-256 of the root certificate's DER; enrollment tokens carry
// it so agents can pin the CA before their first connection. It panics
// before Ensure: a zero pin would match nothing and hide a wiring bug.
func (c *CA) Pin() [32]byte { return sha256.Sum256(c.cert.Raw) }

// CheckAgentName reports whether name can go behind the "hortix-agent "
// common-name prefix: 1-64 characters of valid UTF-8, no control or format
// characters (bidi overrides, zero-width).
func CheckAgentName(name string) error {
	if !utf8.ValidString(name) {
		return fmt.Errorf("%w: agent name must be valid UTF-8", ErrInvalidInput)
	}
	if name == "" || utf8.RuneCountInString(name) > maxAgentNameRunes {
		return fmt.Errorf("%w: agent name must be 1-%d characters", ErrInvalidInput, maxAgentNameRunes)
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return fmt.Errorf("%w: agent name must not contain control or format characters", ErrInvalidInput)
		}
	}
	return nil
}

// AgentIDFromCert extracts the agent id from the urn:hortix:agent:<uuid> URI
// SAN of a certificate the CA verified.
func AgentIDFromCert(cert *x509.Certificate) (uuid.UUID, error) {
	for _, u := range cert.URIs {
		if s, ok := strings.CutPrefix(u.String(), agentURIPrefix); ok {
			id, err := uuid.Parse(s)
			if err != nil {
				return uuid.Nil, fmt.Errorf("%w: agent SAN %q: %v", ErrBadIdentity, u.String(), err)
			}
			return id, nil
		}
	}
	return uuid.Nil, fmt.Errorf("%w: certificate has no %s<uuid> SAN", ErrBadIdentity, agentURIPrefix)
}

// newSerial draws a random positive 128-bit serial number.
func newSerial() (*big.Int, error) {
	for {
		s, err := crand.Int(crand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if err != nil {
			return nil, err
		}
		if s.BitLen() > 100 { // positive, and never a degenerate small value
			return s, nil
		}
	}
}

func agentURI(id uuid.UUID) *url.URL {
	return &url.URL{Scheme: "urn", Opaque: "hortix:agent:" + id.String()}
}

func pemCert(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
