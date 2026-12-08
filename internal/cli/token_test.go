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
		{"unknown subcommand", keyHex, []string{"list"}, 2, "usage: hortix token create"},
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

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hortix.yml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
