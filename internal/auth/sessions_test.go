package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// countingCheck wraps CheckPassword and counts its calls.
func countingCheck(n *atomic.Int32) func(hash, pw string) (bool, error) {
	return func(hash, pw string) (bool, error) {
		n.Add(1)
		return CheckPassword(hash, pw)
	}
}

func TestLoginTimingSameWork(t *testing.T) {
	tests := []struct {
		name     string
		username string
		pw       string
		want     error
	}{
		{"right password", "alice", "alice-password", nil},
		{"username in other case", "ALICE", "alice-password", nil},
		{"wrong password", "alice", "wrong-password", ErrBadCredentials},
		{"empty password", "alice", "", ErrBadCredentials},
		{"unknown user", "mallory", "alice-password", ErrBadCredentials},
		{"invalid username", "a b/c", "alice-password", ErrBadCredentials},
		{"disabled user, right password", "dora", "dora-password", ErrBadCredentials},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, st, clk := newService(t)
			var checks, hashes atomic.Int32
			s.check = countingCheck(&checks)
			mustCreate(t, s, "alice", "alice-password", RoleAdmin)
			mustCreate(t, s, "dora", "dora-password", RoleViewer)
			if _, err := st.DB().Exec(`UPDATE users SET disabled_at = ? WHERE username = 'dora'`, clk.Now().UnixMilli()); err != nil {
				t.Fatal(err)
			}
			s.hash = func(pw string) (string, error) { hashes.Add(1); return cheapHash(pw) }

			for i := range 2 {
				tok, u, err := loginToken(context.Background(), s, tt.username, tt.pw)
				if !errors.Is(err, tt.want) {
					t.Fatalf("Login #%d err = %v, want %v", i, err, tt.want)
				}
				if err != nil && (tok != "" || u != (User{})) {
					t.Errorf("failed Login returned token %q / user %+v", tok, u)
				}
				if err == nil && (tok == "" || u.Username != "alice") {
					t.Errorf("Login = %q %+v", tok, u)
				}
			}
			if got := checks.Load(); got != 2 {
				t.Errorf("argon2 verifications = %d over two logins, want 2 (one per login)", got)
			}
			if got := hashes.Load(); got > 1 {
				t.Errorf("hashes = %d, want the dummy hash created at most once per Service", got)
			}
		})
	}
}

func TestLoginStoresOnlyTokenHash(t *testing.T) {
	s, st, _ := newService(t)
	mustCreate(t, s, "alice", "alice-password", RoleAdmin)

	tok, u, err := loginToken(context.Background(), s, "alice", "alice-password")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %d bytes (err %v), want 32 bytes unpadded base64url", len(raw), err)
	}
	sum := sha256.Sum256(raw)
	var id []byte
	var userID string
	var created, expires int64
	if err := st.DB().QueryRow(`SELECT id_sha256, user_id, created_at, expires_at FROM sessions`).Scan(&id, &userID, &created, &expires); err != nil {
		t.Fatal(err)
	}
	if string(id) != string(sum[:]) || userID != u.ID.String() || created != t0.UnixMilli() || expires != t0.Add(12*time.Hour).UnixMilli() {
		t.Errorf("session row = %x %s %d %d", id, userID, created, expires)
	}
	if n := countRows(t, st.DB(), `SELECT count(*) FROM sessions WHERE id_sha256 = ? OR CAST(id_sha256 AS TEXT) = ?`, raw, tok); n != 0 {
		t.Error("the plain token is stored")
	}
}

func TestLoginPurgesExpiredSessions(t *testing.T) {
	s, st, clk := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "alice", "alice-password", RoleAdmin)
	if _, _, err := loginToken(ctx, s, "alice", "alice-password"); err != nil {
		t.Fatal(err)
	}
	clk.Add(12 * time.Hour)
	if _, _, err := loginToken(ctx, s, "alice", "alice-password"); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, st.DB(), `SELECT count(*) FROM sessions`); n != 1 {
		t.Errorf("sessions = %d, want the expired one purged", n)
	}
}

func TestSessionSlidingExpiry(t *testing.T) {
	s, st, clk := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "alice", "alice-password", RoleViewer)
	tok, _, err := loginToken(ctx, s, "alice", "alice-password")
	if err != nil {
		t.Fatal(err)
	}
	expiresAt := func() int64 {
		var e int64
		if err := st.DB().QueryRow(`SELECT expires_at FROM sessions`).Scan(&e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	steps := []struct {
		name        string
		advance     time.Duration
		want        error
		wantExpires time.Time
	}{
		{"fresh session", 0, nil, t0.Add(12 * time.Hour)},
		{"more than 11h left: no write", 59 * time.Minute, nil, t0.Add(12 * time.Hour)},
		{"exactly 11h left: no write", time.Minute, nil, t0.Add(12 * time.Hour)},
		{"less than 11h left: extended to now+12h", time.Millisecond, nil, t0.Add(time.Hour + time.Millisecond + 12*time.Hour)},
		{"2ms before expiry: extended again", 12*time.Hour - 2*time.Millisecond, nil, t0.Add(25*time.Hour - time.Millisecond)},
		{"idle 12h: expired", 12 * time.Hour, ErrNoSession, time.Time{}},
	}
	for _, step := range steps {
		clk.Add(step.advance)
		u, err := s.Session(ctx, tok)
		if !errors.Is(err, step.want) {
			t.Fatalf("%s: Session err = %v, want %v", step.name, err, step.want)
		}
		if step.want != nil {
			continue
		}
		if u.Username != "alice" || u.Role != RoleViewer {
			t.Errorf("%s: Session = %+v", step.name, u)
		}
		if got := expiresAt(); got != step.wantExpires.UnixMilli() {
			t.Errorf("%s: expires_at = %v, want %v", step.name, time.UnixMilli(got).UTC(), step.wantExpires)
		}
	}
	if n := countRows(t, st.DB(), `SELECT count(*) FROM sessions`); n != 0 {
		t.Errorf("sessions = %d, want the expired session deleted on lookup", n)
	}
}

func TestSessionRejects(t *testing.T) {
	tests := []struct {
		name  string
		token func(tok string) string
		setup func(t *testing.T, s *Service, clk *testClock)
	}{
		{"empty token", func(string) string { return "" }, nil},
		{"not base64url", func(string) string { return "!!not-a-token!!" }, nil},
		{"wrong length", func(string) string { return base64.RawURLEncoding.EncodeToString(make([]byte, 16)) }, nil},
		{"unknown token", func(string) string { return base64.RawURLEncoding.EncodeToString(make([]byte, 32)) }, nil},
		{"padded token", func(tok string) string { return tok + "=" }, nil},
		{"expired", func(tok string) string { return tok }, func(_ *testing.T, _ *Service, clk *testClock) { clk.Add(12 * time.Hour) }},
		{"user disabled", func(tok string) string { return tok }, func(t *testing.T, s *Service, clk *testClock) {
			if _, err := s.DB.Exec(`UPDATE users SET disabled_at = ?`, clk.Now().UnixMilli()); err != nil {
				t.Fatal(err)
			}
		}},
		{"logged out", func(tok string) string { return tok }, func(t *testing.T, s *Service, _ *testClock) {
			if _, err := s.DB.Exec(`DELETE FROM sessions`); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _, clk := newService(t)
			ctx := context.Background()
			mustCreate(t, s, "alice", "alice-password", RoleAdmin)
			tok, _, err := loginToken(ctx, s, "alice", "alice-password")
			if err != nil {
				t.Fatal(err)
			}
			if tt.setup != nil {
				tt.setup(t, s, clk)
			}
			u, err := s.Session(ctx, tt.token(tok))
			if !errors.Is(err, ErrNoSession) || u != (User{}) {
				t.Errorf("Session = %+v, %v; want ErrNoSession", u, err)
			}
		})
	}
}

func TestLogout(t *testing.T) {
	s, st, _ := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "alice", "alice-password", RoleAdmin)
	keep, _, err := loginToken(ctx, s, "alice", "alice-password")
	if err != nil {
		t.Fatal(err)
	}
	drop, _, err := loginToken(ctx, s, "alice", "alice-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{drop, drop, "", "!!", base64.RawURLEncoding.EncodeToString(make([]byte, 32))} {
		if err := s.Logout(ctx, tok); err != nil {
			t.Errorf("Logout(%q) = %v, want nil", tok, err)
		}
	}
	if _, err := s.Session(ctx, drop); !errors.Is(err, ErrNoSession) {
		t.Errorf("Session after Logout = %v, want ErrNoSession", err)
	}
	if _, err := s.Session(ctx, keep); err != nil {
		t.Errorf("other session after Logout = %v, want valid", err)
	}
	if n := countRows(t, st.DB(), `SELECT count(*) FROM sessions`); n != 1 {
		t.Errorf("sessions = %d, want 1", n)
	}
}
