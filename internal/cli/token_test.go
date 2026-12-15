package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

func TestTokenCreateCommand(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	keyBytes := make([]byte, 32)
	_, _ = rand.Read(keyBytes)
	keyHex := hex.EncodeToString(keyBytes)

	run := func(t *testing.T, dataDir, secret string, args ...string) (int, string, string) {
		t.Helper()
		env := map[string]string{
			// An explicit path that does not exist would be an error; point it at
			// an empty config so only the env overrides apply.
			"HORTIX_CONFIG":     writeTemp(t, "hub: {}\n"),
			"HORTIX_DATA_DIR":   dataDir,
			"HORTIX_SECRET_KEY": secret,
		}
		d := Deps{Now: func() time.Time { return now }, Getenv: func(k string) string { return env[k] }}
		var out, errOut bytes.Buffer
		code := newRegistryWith(d).run(context.Background(), append([]string{"token"}, args...), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	t.Run("creates a token bound to the stored CA", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		code, stdout, stderr := run(t, dir, keyHex, "create", "--max-uses", "3", "--ttl", "2h")
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		if strings.Count(stdout, "\n") != 1 {
			t.Fatalf("stdout must be exactly one line, got %q", stdout)
		}
		tok, err := enroll.Parse(stdout)
		if err != nil {
			t.Fatal(err)
		}
		if want := "expires 2026-12-08T14:00:00Z, max uses 3\n"; stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}

		st, err := store.Open(context.Background(), filepath.Join(dir, "hub.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		var k [32]byte
		copy(k[:], keyBytes)
		authority := ca.New(st, secretbox.New(k), func() time.Time { return now })
		if err := authority.Ensure(context.Background()); err != nil {
			t.Fatal(err)
		}
		if tok.CAPin != authority.Pin() {
			t.Error("token pin differs from the stored CA's pin")
		}
		var maxUses int
		var expires int64
		if err := st.DB().QueryRow(`SELECT max_uses, expires_at FROM enroll_tokens WHERE id = ?`, tok.ID.String()).Scan(&maxUses, &expires); err != nil {
			t.Fatal(err)
		}
		if maxUses != 3 || expires != now.Add(2*time.Hour).UnixMilli() {
			t.Errorf("row max_uses=%d expires_at=%d", maxUses, expires)
		}
	})

	t.Run("defaults and second run keeps the CA", func(t *testing.T) {
		dir := t.TempDir()
		_, first, _ := run(t, dir, keyHex, "create")
		code, second, stderr := run(t, dir, keyHex, "create")
		if code != 0 || !strings.Contains(stderr, "expires 2026-12-09T12:00:00Z, max uses 1") {
			t.Fatalf("exit %d stderr %q", code, stderr)
		}
		a, _ := enroll.Parse(first)
		b, _ := enroll.Parse(second)
		if a.CAPin != b.CAPin || a.ID == b.ID {
			t.Error("want same pin and distinct ids")
		}
	})

	errs := []struct {
		name     string
		secret   string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"missing secret key", "", []string{"create"}, 1, "hub.secret_key (HORTIX_SECRET_KEY) is required"},
		{"no subcommand", keyHex, nil, 2, "usage: hortix token create"},
		{"unknown subcommand", keyHex, []string{"frobnicate"}, 2, "usage: hortix token create"},
		{"revoke without id", keyHex, []string{"revoke"}, 2, "usage: hortix token revoke <id>"},
		{"revoke a malformed id", keyHex, []string{"revoke", "nope"}, 2, "not a token id"},
		{"revoke an unknown token", keyHex, []string{"revoke", "00000000-0000-4000-8000-000000000000"}, 1, "unknown enrollment token"},
		{"list with an argument", keyHex, []string{"list", "x"}, 2, "unexpected argument"},
		{"zero max uses", keyHex, []string{"create", "--max-uses", "0"}, 2, "--max-uses"},
		{"negative ttl", keyHex, []string{"create", "--ttl", "-1h"}, 2, "--ttl"},
		{"extra argument", keyHex, []string{"create", "x"}, 2, "unexpected argument"},
	}
	for _, tt := range errs {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := run(t, t.TempDir(), tt.secret, tt.args...)
			if code != tt.wantCode || stdout != "" || !strings.Contains(stderr, tt.wantErr) {
				t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
}

// TestTokenListAndRevoke: list shows a token's uses and state, and revoke
// ends it for every later enrollment.
func TestTokenListAndRevoke(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	keyBytes := make([]byte, 32)
	_, _ = rand.Read(keyBytes)
	env := map[string]string{
		"HORTIX_CONFIG":     writeTemp(t, "hub: {}\n"),
		"HORTIX_DATA_DIR":   t.TempDir(),
		"HORTIX_SECRET_KEY": hex.EncodeToString(keyBytes),
	}
	run := func(args ...string) (int, string, string) {
		d := Deps{Now: func() time.Time { return now }, Getenv: func(k string) string { return env[k] }}
		var out, errOut bytes.Buffer
		code := newRegistryWith(d).run(context.Background(), append([]string{"token"}, args...), &out, &errOut)
		return code, out.String(), errOut.String()
	}
	_, created, _ := run("create", "--max-uses", "3")
	tok, err := enroll.Parse(created)
	if err != nil {
		t.Fatal(err)
	}
	code, list, stderr := run("list")
	if code != 0 || !strings.Contains(list, tok.ID.String()) || !strings.Contains(list, "0/3") || !strings.Contains(list, "active") ||
		strings.Contains(list, enroll.Format(tok)) {
		t.Fatalf("list: exit %d stdout %q stderr %q", code, list, stderr)
	}
	if code, _, stderr := run("revoke", tok.ID.String()); code != 0 {
		t.Fatalf("revoke: exit %d: %s", code, stderr)
	}
	if _, list, _ := run("list"); !strings.Contains(list, "revoked") {
		t.Errorf("list after revoke = %q", list)
	}
}

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hortix.yml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
