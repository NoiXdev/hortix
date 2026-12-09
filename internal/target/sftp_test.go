package target_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/noixdev/hortix/internal/target"
)

// newSSHKey returns a fresh ed25519 key as an OpenSSH PEM and its signer.
func newSSHKey(t *testing.T) (string, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block)), signer
}

// pemBody returns the base64 lines of a PEM block, the part that carries the key.
func pemBody(t *testing.T, s string) []string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if !strings.HasPrefix(line, "-----") && strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		t.Fatal("empty PEM body")
	}
	return out
}

func TestNewSFTP(t *testing.T) {
	key, signer := newSSHKey(t)
	fp := target.HostKeyFingerprint(signer.PublicKey())

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encBlock, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("hunter2"))
	if err != nil {
		t.Fatal(err)
	}
	encKey := string(pem.EncodeToMemory(encBlock))
	garbageKey := "-----BEGIN OPENSSH PRIVATE KEY-----\nc2VjcmV0LWtleS1tYXRlcmlhbA==\n-----END OPENSSH PRIVATE KEY-----\n"

	valid := func() target.SFTPConfig {
		return target.SFTPConfig{
			Name: "nas", Host: "nas.example", Port: 2222, User: "hortix",
			Path: "/srv/backups", PrivateKey: key, HostKey: fp,
		}
	}

	tests := []struct {
		name        string
		mut         func(*target.SFTPConfig)
		wantErr     string // substring; empty means success
		wantAddr    string
		wantTimeout time.Duration
		secret      string // must not appear in the error
	}{
		{name: "valid", mut: func(*target.SFTPConfig) {}, wantAddr: "nas.example:2222", wantTimeout: 30 * time.Second},
		{name: "port 0 means 22", mut: func(c *target.SFTPConfig) { c.Port = 0 }, wantAddr: "nas.example:22", wantTimeout: 30 * time.Second},
		{name: "ipv6 host", mut: func(c *target.SFTPConfig) { c.Host = "fd00::1" }, wantAddr: "[fd00::1]:2222", wantTimeout: 30 * time.Second},
		{name: "explicit timeout", mut: func(c *target.SFTPConfig) { c.Timeout = 5 * time.Second }, wantAddr: "nas.example:2222", wantTimeout: 5 * time.Second},
		{name: "port too large", mut: func(c *target.SFTPConfig) { c.Port = 70000 }, wantErr: "port"},
		{name: "negative port", mut: func(c *target.SFTPConfig) { c.Port = -1 }, wantErr: "port"},
		{name: "missing host", mut: func(c *target.SFTPConfig) { c.Host = "" }, wantErr: "host"},
		{name: "missing user", mut: func(c *target.SFTPConfig) { c.User = "" }, wantErr: "user"},
		{name: "missing path", mut: func(c *target.SFTPConfig) { c.Path = "" }, wantErr: "path"},
		{name: "missing private key", mut: func(c *target.SFTPConfig) { c.PrivateKey = "" }, wantErr: "private key"},
		{name: "missing host key", mut: func(c *target.SFTPConfig) { c.HostKey = "" }, wantErr: "host key"},
		{name: "md5 fingerprint", mut: func(c *target.SFTPConfig) { c.HostKey = "MD5:16:27:ac:a5:76:28:2d:36:63:1b:56:4d:eb:df:a6:48" }, wantErr: "host key"},
		{name: "sha256 too short", mut: func(c *target.SFTPConfig) { c.HostKey = fp[:len(fp)-1] }, wantErr: "host key"},
		{name: "sha256 too long", mut: func(c *target.SFTPConfig) { c.HostKey = fp + "A" }, wantErr: "host key"},
		{name: "sha256 bad alphabet", mut: func(c *target.SFTPConfig) { c.HostKey = "SHA256:" + strings.Repeat("-", 43) }, wantErr: "host key"},
		{name: "sha256 with padding", mut: func(c *target.SFTPConfig) { c.HostKey = fp + "=" }, wantErr: "host key"},
		{
			name:    "encrypted key",
			mut:     func(c *target.SFTPConfig) { c.PrivateKey = encKey },
			wantErr: "encrypted private keys are not supported",
			secret:  encKey,
		},
		{
			name:    "garbage key",
			mut:     func(c *target.SFTPConfig) { c.PrivateKey = garbageKey },
			wantErr: "private key",
			secret:  garbageKey,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid()
			tc.mut(&cfg)
			tg, err := target.NewSFTP(cfg)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("NewSFTP: want error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error = %q, want it to contain %q", err, tc.wantErr)
				}
				if tc.secret != "" {
					for _, line := range pemBody(t, tc.secret) {
						if strings.Contains(err.Error(), line) {
							t.Errorf("error %q leaks key material %q", err, line)
						}
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("NewSFTP: %v", err)
			}
			if tg.Name() != "nas" {
				t.Errorf("Name = %q", tg.Name())
			}
			if got := target.SFTPAddr(tg); got != tc.wantAddr {
				t.Errorf("addr = %q, want %q", got, tc.wantAddr)
			}
			if got := target.SFTPTimeout(tg); got != tc.wantTimeout {
				t.Errorf("timeout = %v, want %v", got, tc.wantTimeout)
			}
		})
	}
}

// TestSFTPRefusesBadKeys checks key validation, which runs before any dial:
// the target points at a closed port, so a dial would surface as a
// connection error instead of "invalid key".
func TestSFTPRefusesBadKeys(t *testing.T) {
	key, signer := newSSHKey(t)
	tg, err := target.NewSFTP(target.SFTPConfig{
		Name: "nas", Host: "127.0.0.1", Port: 1, User: "hortix", Path: "/srv/backups",
		PrivateKey: key, HostKey: target.HostKeyFingerprint(signer.PublicKey()),
		Timeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, k := range []string{"a/../b", "../b", "a/..", "./a", "a/./b", "/a/b", "a//b", "", "a/b/", "a/b.partial"} {
		t.Run(k, func(t *testing.T) {
			ops := map[string]error{
				"put":    tg.Put(ctx, k, bytes.NewReader(nil), 0),
				"delete": tg.Delete(ctx, k),
			}
			_, getErr := tg.Get(ctx, k)
			ops["get"] = getErr
			for op, err := range ops {
				if err == nil || !strings.Contains(err.Error(), "invalid key") {
					t.Errorf("%s(%q) = %v, want an invalid key error", op, k, err)
				}
			}
		})
	}
	for _, p := range []string{"../x", "a/../b", "/a", "a//b", "./a"} {
		if _, err := tg.List(ctx, p); err == nil || !strings.Contains(err.Error(), "invalid key") {
			t.Errorf("List(%q) = %v, want an invalid key error", p, err)
		}
	}
}

func TestSFTPHostKeyCallback(t *testing.T) {
	_, good := newSSHKey(t)
	_, other := newSSHKey(t)
	want := target.HostKeyFingerprint(good.PublicKey())
	cb := target.SFTPHostKeyCallback(want)

	if err := cb("nas:22", nil, good.PublicKey()); err != nil {
		t.Errorf("matching key: %v", err)
	}
	err := cb("nas:22", nil, other.PublicKey())
	wantMsg := "host key mismatch: got " + target.HostKeyFingerprint(other.PublicKey()) + " (ssh-ed25519), want " + want
	if err == nil || err.Error() != wantMsg {
		t.Errorf("other key: err = %v, want %q", err, wantMsg)
	}
}

func TestHostKeyFingerprint(t *testing.T) {
	_, signer := newSSHKey(t)
	got := target.HostKeyFingerprint(signer.PublicKey())
	if got != ssh.FingerprintSHA256(signer.PublicKey()) {
		t.Errorf("HostKeyFingerprint = %q", got)
	}
	if !strings.HasPrefix(got, "SHA256:") || len(got) != len("SHA256:")+43 {
		t.Errorf("unexpected form %q", got)
	}
}
