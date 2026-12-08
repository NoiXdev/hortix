package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
)

func TestEnrollPinsCA(t *testing.T) {
	h := newHub(t)
	dir := t.TempDir()
	wrong := h.ca.Pin()
	wrong[0] ^= 0xff
	tok := h.token(t, wrong)
	_, err := Enroll(context.Background(), hubAddr, tok, "alpha", "test", dir, h.dialer())
	if err == nil {
		t.Fatal("enroll with a wrong pin succeeded")
	}
	if strings.Contains(err.Error(), tok) {
		t.Fatal("error contains the token")
	}
	if _, err := os.Stat(filepath.Join(dir, "agent")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("identity dir written after a failed pin: %v", err)
	}
	// The handshake failed before any request, so the single-use token is
	// still unused: the same token with the right pin enrolls.
	parsed, err := enroll.Parse(tok)
	if err != nil {
		t.Fatal(err)
	}
	parsed.CAPin = h.ca.Pin()
	good := enroll.Format(parsed)
	if _, err := Enroll(context.Background(), hubAddr, good, "alpha", "test", dir, h.dialer()); err != nil {
		t.Fatalf("enroll with the right pin: %v", err)
	}
}

func TestEnrollPersistsIdentity(t *testing.T) {
	h := newHub(t)
	id, dir := h.enrolled(t, "alpha")
	base := filepath.Join(dir, "agent")
	if fi, err := os.Stat(base); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode: %v %v", fi, err)
	}
	for _, f := range []string{"agent.key", "agent.crt", "ca.pem", "agent.json"} {
		fi, err := os.Stat(filepath.Join(base, f))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", f, fi.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(base)
	if len(entries) != 4 {
		t.Errorf("%d files in identity dir, want 4 (no temp leftovers)", len(entries))
	}
	re, err := LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if re.AgentID() != id.AgentID() {
		t.Fatalf("agent id %v != %v", re.AgentID(), id.AgentID())
	}
	if re.CacheKey() != id.CacheKey() {
		t.Fatal("cache key changed across reload")
	}
	other, _ := h.enrolled(t, "beta")
	if other.CacheKey() == id.CacheKey() {
		t.Fatal("two identities share a cache key")
	}
	// A second enroll into the same dir must not clobber the identity.
	if _, err := Enroll(context.Background(), hubAddr, h.token(t, h.ca.Pin()), "alpha", "test", dir, h.dialer()); err == nil {
		t.Fatal("re-enroll over an existing identity succeeded")
	}
}

func TestEnrollRejections(t *testing.T) {
	h := newHub(t)
	used := h.token(t, h.ca.Pin())
	if _, err := Enroll(context.Background(), hubAddr, used, "alpha", "test", t.TempDir(), h.dialer()); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, addr, token, agent string
		wantRejected             bool
	}{
		{"used token", hubAddr, used, "alpha", true},
		{"malformed token", hubAddr, "nope", "alpha", false},
		{"bad name", hubAddr, h.token(t, h.ca.Pin()), "", false},
		{"bad address", "nohostport", h.token(t, h.ca.Pin()), "alpha", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			_, err := Enroll(context.Background(), tt.addr, tt.token, tt.agent, "test", dir, h.dialer())
			if err == nil {
				t.Fatal("want error")
			}
			if errors.Is(err, ErrTokenRejected) != tt.wantRejected {
				t.Fatalf("ErrTokenRejected = %v, want %v (%v)", !tt.wantRejected, tt.wantRejected, err)
			}
			if strings.Contains(err.Error(), tt.token) {
				t.Fatal("error contains the token")
			}
			if _, err := LoadIdentity(dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("LoadIdentity after failure: %v", err)
			}
		})
	}
}

func TestLoadIdentity(t *testing.T) {
	h := newHub(t)
	_, dir := h.enrolled(t, "alpha")
	if _, err := LoadIdentity(t.TempDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty dir: %v", err)
	}
	for _, f := range []string{"agent.key", "agent.crt", "ca.pem"} {
		t.Run("missing "+f, func(t *testing.T) {
			cp := t.TempDir()
			copyDir(t, filepath.Join(dir, "agent"), filepath.Join(cp, "agent"))
			if err := os.Remove(filepath.Join(cp, "agent", f)); err != nil {
				t.Fatal(err)
			}
			_, err := LoadIdentity(cp)
			if err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("want a descriptive non-ErrNotExist error, got %v", err)
			}
		})
	}
	t.Run("key mismatch", func(t *testing.T) {
		other, odir := h.enrolled(t, "beta")
		_ = other
		cp := t.TempDir()
		copyDir(t, filepath.Join(dir, "agent"), filepath.Join(cp, "agent"))
		b := readFile(t, filepath.Join(odir, "agent", "agent.key"))
		err := os.WriteFile(filepath.Join(cp, "agent", "agent.key"), b, 0o600) //nolint:gosec // test path under t.TempDir
		if err != nil {
			t.Fatal(err)
		}
		if _, err := LoadIdentity(cp); err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("want key mismatch, got %v", err)
		}
	})
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(to, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b := readFile(t, filepath.Join(from, e.Name()))
		err = os.WriteFile(filepath.Join(to, e.Name()), b, 0o600) //nolint:gosec // test path under t.TempDir
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestNeedsRenewal(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	notBefore := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	validity := 90 * time.Hour
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "x"},
		NotBefore: notBefore, NotAfter: notBefore.Add(validity),
	}, &x509.Certificate{}, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	id := &Identity{leaf: leaf}
	tests := []struct {
		name string
		at   time.Duration // offset from notBefore
		want bool
	}{
		{"fresh", 0, false},
		{"half way", validity / 2, false},
		{"just before two thirds", validity*2/3 - time.Second, false},
		{"exactly two thirds (a third left)", validity * 2 / 3, false},
		{"just after two thirds", validity*2/3 + time.Second, true},
		{"at expiry", validity, true},
		{"expired", validity + time.Hour, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := id.NeedsRenewal(notBefore.Add(tt.at)); got != tt.want {
				t.Fatalf("NeedsRenewal = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRenewReplacesCert(t *testing.T) {
	h := newHub(t)
	id, dir := h.enrolled(t, "alpha")
	ctx := context.Background()
	keyBefore := readFile(t, filepath.Join(dir, "agent", "agent.key"))
	certBefore := readFile(t, filepath.Join(dir, "agent", "agent.crt"))
	cacheBefore := id.CacheKey()

	// Captured before the renewal: it must hand out the new cert afterwards.
	cfg := id.TLSConfig(hubName)
	if cfg.GetClientCertificate == nil {
		t.Fatal("TLSConfig must resolve the client cert lazily (GetClientCertificate)")
	}
	serial := func() string {
		c, err := cfg.GetClientCertificate(&tls.CertificateRequestInfo{})
		if err != nil {
			t.Fatal(err)
		}
		return ca.SerialHex(c.Leaf)
	}
	serialBefore := serial()

	conn, err := Dial(ctx, hubAddr, id, h.dialer())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := Renew(ctx, conn, id); err != nil {
		t.Fatal(err)
	}
	if serial() == serialBefore {
		t.Fatal("an existing TLS config still presents the old certificate after Renew")
	}

	certAfter := readFile(t, filepath.Join(dir, "agent", "agent.crt"))
	if string(certAfter) == string(certBefore) {
		t.Fatal("agent.crt not replaced")
	}
	if keyAfter := readFile(t, filepath.Join(dir, "agent", "agent.key")); string(keyAfter) != string(keyBefore) {
		t.Fatal("key changed on renewal")
	}
	if id.CacheKey() != cacheBefore {
		t.Fatal("cache key changed on renewal")
	}
	re, err := LoadIdentity(dir)
	if err != nil || re.AgentID() != id.AgentID() {
		t.Fatalf("reload after renew: %v", err)
	}
	// A fresh connection authenticates with the renewed identity.
	conn2, err := Dial(ctx, hubAddr, id, h.dialer())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn2.Close() }()
	if err := Renew(ctx, conn2, id); err != nil {
		t.Fatalf("second renewal on a new connection: %v", err)
	}
}

func TestDialTrustsOnlyStoredCA(t *testing.T) {
	h := newHub(t)
	id, _ := h.enrolled(t, "alpha")
	// A plain TLS server (no client-cert requirement) whose certificate comes
	// from a different CA: only the agent's server verification can reject it.
	foreign := newHub(t)
	cert, err := foreign.ca.ServerCert([]string{hubName})
	if err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	tlsLis := tls.NewListener(lis, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
	t.Cleanup(func() { _ = tlsLis.Close() })
	go func() {
		for {
			c, err := tlsLis.Accept()
			if err != nil {
				return
			}
			go func() { _ = c.(*tls.Conn).Handshake(); _ = c.Close() }()
		}
	}()
	dialer := grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() })
	conn, err := Dial(context.Background(), hubAddr, id, dialer)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = Renew(ctx, conn, id)
	if err == nil || !strings.Contains(err.Error(), "certificate signed by unknown authority") {
		t.Fatalf("want an unknown-authority failure, got %v", err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // test path under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	return b
}
