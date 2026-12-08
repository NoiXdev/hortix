package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
)

// ErrTokenRejected means the hub refused the enrollment token.
var ErrTokenRejected = errors.New("enrollment token rejected")

// Enroll trades the enrollment token for an identity and persists it under
// dir. hubAddr is host:port. The hub's CA is pinned to the token's CA hash on
// the first dial, and nothing is written unless the CA in the response
// matches the pin too.
func Enroll(ctx context.Context, hubAddr, token, name, version, dir string, opts ...grpc.DialOption) (*Identity, error) {
	tok, err := enroll.Parse(token)
	if err != nil {
		return nil, errors.New("parse enrollment token: malformed")
	}
	if err := ca.CheckAgentName(name); err != nil {
		return nil, fmt.Errorf("check agent name: %w", err)
	}
	host, _, err := net.SplitHostPort(hubAddr)
	if err != nil {
		return nil, fmt.Errorf("parse hub address: %w", err)
	}
	if err := checkNotEnrolled(dir); err != nil {
		return nil, err
	}
	key, err := generateKey()
	if err != nil {
		return nil, fmt.Errorf("generate agent key: %w", err)
	}
	csr, err := makeCSR(key, name)
	if err != nil {
		return nil, err
	}

	conn, err := grpc.NewClient("passthrough:///"+hubAddr, append([]grpc.DialOption{
		grpc.WithTransportCredentials(credentials.NewTLS(pinnedConfig(host, tok.CAPin))),
	}, opts...)...)
	if err != nil {
		return nil, fmt.Errorf("dial hub: %w", err)
	}
	defer func() { _ = conn.Close() }()

	resp, err := agentpb.NewAgentServiceClient(conn).Enroll(ctx, &agentpb.EnrollRequest{
		Token: token, CsrPem: csr, Name: name, Version: version,
	})
	if err != nil {
		if status.Code(err) == codes.PermissionDenied {
			return nil, ErrTokenRejected
		}
		return nil, fmt.Errorf("enroll with hub: %w", err)
	}
	id, err := uuid.Parse(resp.GetAgentId())
	if err != nil {
		return nil, fmt.Errorf("parse agent id from hub: %w", err)
	}
	caCert, err := parseCACert(resp.GetCaPem())
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(caCert.Raw) != tok.CAPin {
		return nil, errors.New("hub CA does not match the pinned hash")
	}
	return persistIdentity(dir, id, name, key, resp.GetCertPem(), resp.GetCaPem())
}

// persistIdentity checks that certPEM belongs to key and writes the identity
// under dir; agent.json goes last, as it marks the enrollment complete.
func persistIdentity(dir string, id uuid.UUID, name string, key *ecdsa.PrivateKey, certPEM, caPEM []byte) (*Identity, error) {
	if _, _, err := parseCert(certPEM, key); err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("encode agent key: %w", err)
	}
	metaJSON, err := json.Marshal(meta{AgentID: id.String(), Name: name, EnrolledAt: time.Now().UTC()})
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", metaFile, err)
	}
	base := filepath.Join(dir, identityDir)
	for _, f := range []struct {
		name    string
		content []byte
	}{
		{keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})},
		{certFile, certPEM},
		{caFile, caPEM},
		{metaFile, metaJSON},
	} {
		if err := writeFileAtomic(base, f.name, f.content, 0o600); err != nil {
			return nil, fmt.Errorf("persist %s: %w", f.name, err)
		}
	}
	return LoadIdentity(dir)
}

// checkNotEnrolled refuses to overwrite a completed enrollment under dir.
func checkNotEnrolled(dir string) error {
	base := filepath.Join(dir, identityDir)
	if _, err := os.Stat(filepath.Join(base, metaFile)); err == nil {
		return fmt.Errorf("agent already enrolled in %s", base)
	}
	return nil
}

// pinnedConfig trusts exactly the CA whose DER hashes to pin. Standard
// verification is replaced by a check that the presented chain carries that
// CA and that the leaf verifies against it for serverName.
func pinnedConfig(serverName string, pin [32]byte) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		ServerName:         serverName,
		InsecureSkipVerify: true, // #nosec G402 -- replaced by the pin check in VerifyConnection.
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("hub presented no certificate")
			}
			pool := x509.NewCertPool()
			found := false
			for _, c := range cs.PeerCertificates {
				if c.IsCA && sha256.Sum256(c.Raw) == pin {
					pool.AddCert(c)
					found = true
				}
			}
			if !found {
				return errors.New("hub CA does not match the pinned hash")
			}
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{
				Roots: pool, DNSName: serverName, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			})
			if err != nil {
				return fmt.Errorf("verify hub certificate: %w", err)
			}
			return nil
		},
	}
}

func parseCACert(caPEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(caPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("parse hub CA: no certificate")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse hub CA: %w", err)
	}
	return c, nil
}

// Renew asks the hub (over an authenticated conn) for a new certificate for
// the same key and swaps it in, on disk and in memory. Callers must redial
// afterwards: existing connections keep presenting the old certificate, and
// once the hub has seen the new one (first use) the old one is revoked, so
// RPCs on those connections fail.
func Renew(ctx context.Context, conn *grpc.ClientConn, id *Identity) error {
	csr, err := makeCSR(id.key, id.name)
	if err != nil {
		return err
	}
	resp, err := agentpb.NewAgentServiceClient(conn).Renew(ctx, &agentpb.RenewRequest{CsrPem: csr})
	if err != nil {
		return fmt.Errorf("renew certificate: %w", err)
	}
	if resp.GetAgentId() != id.agentID.String() {
		return errors.New("renew certificate: hub answered for another agent")
	}
	return id.swapCert(resp.GetCertPem())
}

// LocalSigner issues the first certificate for csrPEM in-process: it
// registers the agent named name and returns its id, the certificate and the
// hub CA, all PEM.
type LocalSigner func(ctx context.Context, csrPEM []byte, name string) (agentID uuid.UUID, certPEM, caPEM []byte, err error)

// EnrollLocal creates and persists an identity under dir without a token or
// a network round trip; the all-in-one hub enrolls its embedded agent this
// way.
func EnrollLocal(ctx context.Context, name, dir string, sign LocalSigner) (*Identity, error) {
	if err := ca.CheckAgentName(name); err != nil {
		return nil, fmt.Errorf("check agent name: %w", err)
	}
	if err := checkNotEnrolled(dir); err != nil {
		return nil, err
	}
	key, err := generateKey()
	if err != nil {
		return nil, fmt.Errorf("generate agent key: %w", err)
	}
	csr, err := makeCSR(key, name)
	if err != nil {
		return nil, err
	}
	id, certPEM, caPEM, err := sign(ctx, csr, name)
	if err != nil {
		return nil, fmt.Errorf("sign agent certificate: %w", err)
	}
	return persistIdentity(dir, id, name, key, certPEM, caPEM)
}
