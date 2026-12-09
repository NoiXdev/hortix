package auth

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

// t0 is the start instant of every test clock.
var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

// testClock is a settable clock.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// cheapHash hashes with the smallest argon2id parameters so tests stay fast.
// CheckPassword reads the parameters from the hash, so verification runs the
// real code path.
func cheapHash(pw string) (string, error) {
	return hashPassword(pw, params{time: 1, memoryKiB: 8, threads: 1, keyLen: 32})
}

// newService returns a Service on a fresh hub database with cheap hashing.
func newService(t *testing.T) (*Service, *store.Store, *testClock) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	clk := &testClock{now: t0}
	return &Service{DB: st.DB(), Now: clk.Now, Box: secretbox.New(testBoxKey), hash: cheapHash}, st, clk
}

// testBoxKey is the secretbox key of every test Service.
var testBoxKey = [32]byte{7, 7, 7}

// loginToken signs in with a password and returns the session token; it
// fails when the user needs a second factor.
func loginToken(ctx context.Context, s *Service, username, pw string) (string, User, error) {
	r, err := s.Login(ctx, username, pw)
	if err != nil {
		return "", User{}, err
	}
	if r.Challenge != "" {
		return "", User{}, errors.New("login needs a TOTP code")
	}
	return r.Token, r.User, nil
}

// mustCreate creates a user or fails the test.
func mustCreate(t *testing.T, s *Service, username, pw string, role Role) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), username, pw, role)
	if err != nil {
		t.Fatalf("CreateUser(%q): %v", username, err)
	}
	return u
}

// storedHash returns the password hash stored for username.
func storedHash(t *testing.T, db *sql.DB, username string) string {
	t.Helper()
	var h string
	if err := db.QueryRow(`SELECT password_hash FROM users WHERE username = ?`, username).Scan(&h); err != nil {
		t.Fatalf("read hash of %q: %v", username, err)
	}
	return h
}

// countRows returns the number of rows in table matching where.
func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}
