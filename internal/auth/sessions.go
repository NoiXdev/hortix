package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

// SessionCookie is the name of the cookie that carries the session token.
const SessionCookie = "hortix_session"

const (
	// sessionTTL is the idle lifetime of a session.
	sessionTTL = 12 * time.Hour
	// sessionRenewBelow is the remaining lifetime below which a lookup slides
	// the expiry to now+sessionTTL; above it a lookup writes nothing.
	sessionRenewBelow = 11 * time.Hour
	tokenLen          = 32
)

var (
	// ErrBadCredentials covers every login failure (unknown user, disabled
	// user, wrong password) so a caller cannot tell them apart.
	ErrBadCredentials = errors.New("invalid username or password")
	// ErrNoSession means the token is malformed, unknown, expired or belongs
	// to a disabled user.
	ErrNoSession = errors.New("no valid session")
)

// Login checks the credentials and opens a session. It returns the session
// token (32 random bytes, unpadded base64url); only its sha256 is stored. An
// unknown or disabled user is verified against a dummy hash, so every failure
// costs the same argon2 work and returns ErrBadCredentials. Login also purges
// expired sessions.
func (s *Service) Login(ctx context.Context, username, pw string) (string, User, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = ?`, username)
	u, hash, err := scanUser(row)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", User{}, s.failLogin(pw)
	case err != nil:
		return "", User{}, fmt.Errorf("login: read user: %w", err)
	case u.DisabledAt != nil:
		return "", User{}, s.failLogin(pw)
	}
	ok, err := s.checkPassword(hash, pw)
	if err != nil {
		return "", User{}, fmt.Errorf("login: %w", err)
	}
	if !ok {
		return "", User{}, ErrBadCredentials
	}

	raw := make([]byte, tokenLen)
	if _, err := rand.Read(raw); err != nil {
		return "", User{}, fmt.Errorf("login: read randomness: %w", err)
	}
	sum := sha256.Sum256(raw)
	now := s.Now()
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now.UnixMilli()); err != nil {
		return "", User{}, fmt.Errorf("login: purge expired sessions: %w", err)
	}
	// The user may have been disabled since it was read; insert only while
	// it is still enabled.
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO sessions(id_sha256, user_id, created_at, expires_at)
		 SELECT ?, id, ?, ? FROM users WHERE id = ? AND disabled_at IS NULL`,
		sum[:], now.UnixMilli(), now.Add(sessionTTL).UnixMilli(), u.ID.String())
	if err != nil {
		return "", User{}, fmt.Errorf("login: insert session: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", User{}, fmt.Errorf("login: insert session: rows affected: %w", err)
	} else if n == 0 {
		return "", User{}, ErrBadCredentials
	}
	return base64.RawURLEncoding.EncodeToString(raw), u, nil
}

// failLogin runs the same argon2 verification as a real login against the
// dummy hash and returns ErrBadCredentials.
func (s *Service) failLogin(pw string) error {
	dummy, err := s.dummy()
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if _, err := s.checkPassword(dummy, pw); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	return ErrBadCredentials
}

// Session returns the user of a valid session: now is before its expiry and
// the user is not disabled. The expiry slides to now+12h once less than 11h
// remain. An expired session is deleted. Every invalid token is ErrNoSession.
func (s *Service) Session(ctx context.Context, token string) (User, error) {
	u, _, err := s.session(ctx, token)
	return u, err
}

// session is Session that also reports whether it slid the expiry.
func (s *Service) session(ctx context.Context, token string) (User, bool, error) {
	sum, ok := tokenHash(token)
	if !ok {
		return User{}, false, ErrNoSession
	}
	var expiresAt int64
	row := s.DB.QueryRowContext(ctx,
		`SELECT s.expires_at, u.id, u.username, u.role, u.managed, u.created_at, u.disabled_at, u.password_hash
		 FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id_sha256 = ?`, sum)
	u, _, err := scanUser(scanFunc(func(dest ...any) error {
		return row.Scan(append([]any{&expiresAt}, dest...)...)
	}))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, ErrNoSession
	}
	if err != nil {
		return User{}, false, fmt.Errorf("read session: %w", err)
	}

	now := s.Now()
	if now.UnixMilli() >= expiresAt {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE id_sha256 = ?`, sum); err != nil {
			return User{}, false, fmt.Errorf("delete expired session: %w", err)
		}
		return User{}, false, ErrNoSession
	}
	if u.DisabledAt != nil {
		return User{}, false, ErrNoSession
	}
	if time.Duration(expiresAt-now.UnixMilli())*time.Millisecond >= sessionRenewBelow {
		return u, false, nil
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE id_sha256 = ?`,
		now.Add(sessionTTL).UnixMilli(), sum); err != nil {
		return User{}, false, fmt.Errorf("extend session: %w", err)
	}
	return u, true, nil
}

// Logout deletes the session. An unknown or malformed token is not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	sum, ok := tokenHash(token)
	if !ok {
		return nil
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE id_sha256 = ?`, sum); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// tokenHash decodes a session token and returns the sha256 of its bytes, the
// key it is stored under. ok is false for anything but 32 bytes of unpadded
// base64url.
func tokenHash(token string) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != tokenLen {
		return nil, false
	}
	sum := sha256.Sum256(raw)
	return sum[:], true
}

// scanFunc adapts a function to the Scan method scanUser needs.
type scanFunc func(dest ...any) error

func (f scanFunc) Scan(dest ...any) error { return f(dest...) }
