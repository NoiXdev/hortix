package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

func TestResetTOTPCommand(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	keyBytes := make([]byte, 32)
	_, _ = rand.Read(keyBytes)
	keyHex := hex.EncodeToString(keyBytes)
	var key [32]byte
	copy(key[:], keyBytes)

	run := func(t *testing.T, dataDir, secret string, args ...string) (int, string, string) {
		t.Helper()
		env := map[string]string{
			"HORTIX_CONFIG":     writeTemp(t, "hub: {}\n"),
			"HORTIX_DATA_DIR":   dataDir,
			"HORTIX_SECRET_KEY": secret,
		}
		d := Deps{Now: func() time.Time { return now }, Getenv: func(k string) string { return env[k] }}
		var out, errOut bytes.Buffer
		code := newRegistryWith(d).run(context.Background(), append([]string{"user"}, args...), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	// seed creates bob with TOTP enabled and a pending login challenge in a
	// fresh hub store.
	seed := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		st, err := store.Open(context.Background(), filepath.Join(dir, "hub.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		ctx := context.Background()
		s := &auth.Service{DB: st.DB(), Now: func() time.Time { return now }, Box: secretbox.New(key)}
		u, err := s.CreateUser(ctx, "bob", "bob-password-1", auth.RoleAdmin)
		if err != nil {
			t.Fatal(err)
		}
		k, err := s.SetupTOTP(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		code, err := totp.GenerateCodeCustom(k.Secret, now, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ConfirmTOTP(ctx, u.ID, "", "bob-password-1", code); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Login(ctx, "bob", "bob-password-1"); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	query := func(t *testing.T, dir, q string, dest ...any) {
		t.Helper()
		st, err := store.Open(context.Background(), filepath.Join(dir, "hub.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		if err := st.DB().QueryRow(q).Scan(dest...); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("disables TOTP", func(t *testing.T) {
		dir := seed(t)
		code, stdout, stderr := run(t, dir, keyHex, "reset-totp", "bob")
		if code != 0 || stdout != "TOTP disabled for bob\n" || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		var sealed []byte
		var enabledAt sql.NullInt64
		query(t, dir, `SELECT totp_secret_sealed, totp_enabled_at FROM users WHERE username = 'bob'`, &sealed, &enabledAt)
		if sealed != nil || enabledAt.Valid {
			t.Errorf("after reset: sealed=%v enabled_at=%v", sealed != nil, enabledAt)
		}
		var challenges int
		query(t, dir, `SELECT count(*) FROM login_challenges`, &challenges)
		if challenges != 0 {
			t.Errorf("challenges after reset = %d", challenges)
		}
		var row string
		query(t, dir, `SELECT actor || ' ' || action || ' ' || object FROM audit WHERE action = 'user.totp_reset'`, &row)
		if row != "cli user.totp_reset bob" {
			t.Errorf("audit row = %q", row)
		}
	})

	errs := []struct {
		name     string
		secret   string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"unknown user", keyHex, []string{"reset-totp", "mallory"}, 1, "user mallory not found"},
		{"missing secret key", "", []string{"reset-totp", "bob"}, 1, "hub.secret_key (HORTIX_SECRET_KEY) is required"},
		{"no subcommand", keyHex, nil, 2, "usage: hortix user reset-totp <username>"},
		{"unknown subcommand", keyHex, []string{"list"}, 2, "usage: hortix user reset-totp <username>"},
		{"no username", keyHex, []string{"reset-totp"}, 2, "usage: hortix user reset-totp <username>"},
		{"two usernames", keyHex, []string{"reset-totp", "bob", "alice"}, 2, "usage: hortix user reset-totp <username>"},
	}
	for _, tt := range errs {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := run(t, seed(t), tt.secret, tt.args...)
			if code != tt.wantCode || stdout != "" || !strings.Contains(stderr, tt.wantErr) {
				t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
}
