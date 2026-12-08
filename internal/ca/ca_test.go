package ca

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/noixdev/hortix/internal/secretbox"
)

type memStore struct{ m map[string][]byte }

func newMem() *memStore { return &memStore{m: map[string][]byte{}} }

func (s *memStore) Setting(_ context.Context, k string) ([]byte, bool, error) {
	v, ok := s.m[k]
	return v, ok, nil
}

func (s *memStore) CreateSetting(_ context.Context, k string, v []byte) (bool, error) {
	if _, ok := s.m[k]; ok {
		return false, nil
	}
	s.m[k] = v
	return true, nil
}

// racingStore reports the setting absent once, then lets another "process"
// store its root before CreateSetting runs.
type racingStore struct {
	*memStore
	winner []byte
	reads  int
}

func (s *racingStore) Setting(ctx context.Context, k string) ([]byte, bool, error) {
	s.reads++
	if s.reads == 1 {
		return nil, false, nil
	}
	return s.memStore.Setting(ctx, k)
}

func (s *racingStore) CreateSetting(_ context.Context, k string, _ []byte) (bool, error) {
	s.m[k] = s.winner
	return false, nil
}

func TestEnsureAdoptsRootStoredByRacingProcess(t *testing.T) {
	now := func() time.Time { return t0 }
	winnerStore := newMem()
	winner := newCA(t, winnerStore, now)

	racing := &racingStore{memStore: newMem(), winner: winnerStore.m["ca"]}
	loser := newCA(t, racing, now)
	if loser.Pin() != winner.Pin() {
		t.Fatal("loser kept its own root instead of adopting the stored one")
	}
	if string(racing.m["ca"]) != string(winnerStore.m["ca"]) {
		t.Error("stored root was overwritten")
	}
}

var t0 = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func newCA(t *testing.T, st Store, now func() time.Time) *CA {
	t.Helper()
	var key [32]byte
	key[0] = 1
	c := New(st, secretbox.New(key), now)
	if err := c.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c
}

func csrFor(t *testing.T, key any) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: "evil"},
		DNSNames: []string{"evil.example"},
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func TestCAEnsureIsStable(t *testing.T) {
	st := newMem()
	now := func() time.Time { return t0 }
	first := newCA(t, st, now)
	second := newCA(t, st, now)
	if first.Pin() != second.Pin() {
		t.Fatal("second Ensure changed the CA pin")
	}
	if first.cert.Subject.CommonName != "hortix-ca" || !first.cert.IsCA || first.cert.MaxPathLen != 0 || !first.cert.MaxPathLenZero {
		t.Errorf("unexpected root %+v", first.cert.Subject)
	}
	if got := first.cert.NotAfter.Sub(t0); got != 3650*24*time.Hour {
		t.Errorf("root validity = %v", got)
	}
	if first.cert.PublicKeyAlgorithm != x509.ECDSA || first.cert.PublicKey.(*ecdsa.PublicKey).Curve != elliptic.P384() {
		t.Error("root is not P-384")
	}
	if p, _ := pem.Decode(first.CAPEM()); p == nil || p.Type != "CERTIFICATE" {
		t.Error("CAPEM is not a certificate")
	}

	t.Run("wrong key is an error not a regeneration", func(t *testing.T) {
		var other [32]byte
		other[0] = 2
		c := New(st, secretbox.New(other), now)
		if err := c.Ensure(context.Background()); err == nil {
			t.Fatal("want error")
		}
		if got := newCA(t, st, now).Pin(); got != first.Pin() {
			t.Error("stored CA was replaced")
		}
	})
}

func TestSignAgentCSR(t *testing.T) {
	now := func() time.Time { return t0 }
	c := newCA(t, newMem(), now)
	p256, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	_, ed, _ := ed25519.GenerateKey(rand.Reader)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	p521, _ := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	id := uuid.New()

	tests := []struct {
		name    string
		csr     []byte
		agent   string
		wantErr bool
	}{
		{"p256", csrFor(t, p256), "web-1", false},
		{"p384", csrFor(t, p384), "web-1", false},
		{"ed25519", csrFor(t, ed), "web-1", false},
		{"rsa rejected", csrFor(t, rsaKey), "web-1", true},
		{"p521 rejected", csrFor(t, p521), "web-1", true},
		{"garbage", []byte("nope"), "web-1", true},
		{"empty name", csrFor(t, p256), "", true},
		{"long name", csrFor(t, p256), strings.Repeat("a", 65), true},
		{"control char name", csrFor(t, p256), "a\nb", true},
		{"invalid utf8 name", csrFor(t, p256), "a\xffb", true},
		{"bidi override name", csrFor(t, p256), "a\u202eb", true},
		{"zero-width name", csrFor(t, p256), "a\u200bb", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			certPEM, cert, err := c.SignAgentCSR(tt.csr, id, tt.agent)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := pem.Decode(certPEM); b == nil || b.Type != "CERTIFICATE" {
				t.Fatal("not PEM")
			}
			if cert.Subject.CommonName != "hortix-agent "+tt.agent {
				t.Errorf("CN = %q", cert.Subject.CommonName)
			}
			if len(cert.DNSNames) != 0 || len(cert.URIs) != 1 || cert.URIs[0].String() != "urn:hortix:agent:"+id.String() {
				t.Errorf("SANs not CA-controlled: dns=%v uris=%v", cert.DNSNames, cert.URIs)
			}
			if len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || cert.KeyUsage != x509.KeyUsageDigitalSignature {
				t.Errorf("usages eku=%v ku=%v", cert.ExtKeyUsage, cert.KeyUsage)
			}
			if cert.NotAfter.Sub(t0) != 90*24*time.Hour || t0.Sub(cert.NotBefore) != 5*time.Minute {
				t.Errorf("validity %v..%v", cert.NotBefore, cert.NotAfter)
			}
			if cert.SerialNumber.Sign() <= 0 || cert.SerialNumber.BitLen() < 100 {
				t.Errorf("serial %v", cert.SerialNumber)
			}
			if _, err := cert.Verify(x509.VerifyOptions{Roots: c.Pool(), CurrentTime: t0, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
				t.Errorf("does not verify: %v", err)
			}
			got, err := AgentIDFromCert(cert)
			if err != nil || got != id {
				t.Errorf("AgentIDFromCert = %v, %v", got, err)
			}
		})
	}
}

func TestAgentIDFromCertRejects(t *testing.T) {
	if _, err := AgentIDFromCert(&x509.Certificate{}); !errors.Is(err, ErrBadIdentity) {
		t.Errorf("err = %v", err)
	}
}

func TestServerCert(t *testing.T) {
	cur := t0
	c := newCA(t, newMem(), func() time.Time { return cur })
	names := []string{"hub.example", "127.0.0.1"}
	first, err := c.ServerCert(names)
	if err != nil {
		t.Fatal(err)
	}
	leaf := first.Leaf
	if leaf == nil || len(first.Certificate) != 2 {
		t.Fatal("want Leaf set and chain of leaf+root")
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "hub.example" || len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "127.0.0.1" {
		t.Errorf("SANs dns=%v ip=%v", leaf.DNSNames, leaf.IPAddresses)
	}
	if len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("eku %v", leaf.ExtKeyUsage)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: c.Pool(), CurrentTime: t0, DNSName: "hub.example"}); err != nil {
		t.Errorf("verify: %v", err)
	}

	// Each step is judged against the previous certificate.
	steps := []struct {
		name    string
		advance time.Duration
		names   []string
		reissue bool
	}{
		{"cached", 0, names, false},
		{"more than a third left", 59 * 24 * time.Hour, names, false},
		{"names changed", 59 * 24 * time.Hour, []string{"other.example"}, true},
		{"names changed back", 59 * 24 * time.Hour, names, true},
		{"less than a third left", 120 * 24 * time.Hour, names, true},
		{"cached again", 120 * 24 * time.Hour, names, false},
	}
	prev := leaf.SerialNumber
	for _, st := range steps {
		cur = t0.Add(st.advance)
		got, err := c.ServerCert(st.names)
		if err != nil {
			t.Fatalf("%s: %v", st.name, err)
		}
		if reissued := got.Leaf.SerialNumber.Cmp(prev) != 0; reissued != st.reissue {
			t.Errorf("%s: reissued = %v, want %v", st.name, reissued, st.reissue)
		}
		prev = got.Leaf.SerialNumber
	}
}

func TestVerifyClient(t *testing.T) {
	cur := t0
	c := newCA(t, newMem(), func() time.Time { return cur })
	other := newCA(t, newMem(), func() time.Time { return cur })
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := uuid.New()
	_, leaf, err := c.SignAgentCSR(csrFor(t, key), id, "web-1")
	if err != nil {
		t.Fatal(err)
	}
	_, foreign, err := other.SignAgentCSR(csrFor(t, key), id, "web-1")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := c.ServerCert([]string{"hub.example"})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		cert *x509.Certificate
		at   time.Duration
		ok   bool
	}{
		{"valid", leaf, 0, true},
		{"expired", leaf, 91 * 24 * time.Hour, false},
		{"foreign CA", foreign, 0, false},
		{"server cert", srv.Leaf, 0, false},
		{"no agent SAN", &x509.Certificate{}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cur = t0.Add(tt.at)
			got, err := c.VerifyClient(tt.cert)
			if tt.ok {
				if err != nil || got != id {
					t.Fatalf("VerifyClient = %v, %v", got, err)
				}
				return
			}
			if !errors.Is(err, ErrBadIdentity) {
				t.Fatalf("err = %v, want ErrBadIdentity", err)
			}
		})
	}
}

func TestSerialHex(t *testing.T) {
	cert := &x509.Certificate{SerialNumber: big.NewInt(0xABCDEF)}
	if got := SerialHex(cert); got != "abcdef" {
		t.Errorf("SerialHex = %q", got)
	}
}

func TestCheckCSR(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err := CheckCSR(csrFor(t, key)); err != nil {
		t.Errorf("valid CSR: %v", err)
	}
	if err := CheckCSR([]byte("nope")); !errors.Is(err, ErrBadCSR) {
		t.Errorf("garbage: %v", err)
	}
}

func TestPoolPanicsBeforeEnsure(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Pool before Ensure must panic")
		}
	}()
	New(newMem(), secretbox.New([32]byte{1}), func() time.Time { return t0 }).Pool()
}
