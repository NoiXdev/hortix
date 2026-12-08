package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/store"
)

// setupTokenKey is the settings key of the first-run setup token.
const setupTokenKey = "setup.token"

var (
	// ErrBadSetupToken means the setup token is wrong, or there is none
	// (setup already completed).
	ErrBadSetupToken = errors.New("invalid setup token")
	// ErrSetupDone means users already exist, so setup is not needed.
	ErrSetupDone = errors.New("setup already completed")
)

// Setup runs the first-run setup: while there are no users, the holder of the
// setup token may create the first admin.
type Setup struct {
	Store   *store.Store
	Service *Service
}

// NeedsSetup reports whether there are no users at all.
func (s *Setup) NeedsSetup(ctx context.Context) (bool, error) {
	var exists bool
	if err := s.Store.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users)`).Scan(&exists); err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return !exists, nil
}

// SetupToken returns the setup token, creating it (32 random bytes, unpadded
// base64url) on first use. Concurrent callers all get the stored token. The
// hub logs it at start while setup is needed.
func (s *Setup) SetupToken(ctx context.Context) (string, error) {
	raw := make([]byte, tokenLen)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("create setup token: read randomness: %w", err)
	}
	if _, err := s.Store.CreateSetting(ctx, setupTokenKey, []byte(base64.RawURLEncoding.EncodeToString(raw))); err != nil {
		return "", fmt.Errorf("create setup token: %w", err)
	}
	v, ok, err := s.Store.Setting(ctx, setupTokenKey)
	if err != nil {
		return "", fmt.Errorf("read setup token: %w", err)
	}
	if !ok {
		// Complete consumed it between the create and the read.
		return "", ErrSetupDone
	}
	return string(v), nil
}

// Complete creates the first admin. It is single-use: it needs the setup
// token (ErrBadSetupToken otherwise, also after a completed setup) and no
// existing users (ErrSetupDone), and consumes the token. The token is checked
// before the input, and before any argon2 work.
func (s *Setup) Complete(ctx context.Context, token, username, pw string) error {
	stored, ok, err := s.Store.Setting(ctx, setupTokenKey)
	if err != nil {
		return fmt.Errorf("complete setup: read token: %w", err)
	}
	if !ok || !tokenMatches(stored, token) {
		return ErrBadSetupToken
	}
	hash, err := s.Service.prepareUser(username, pw, RoleAdmin)
	if err != nil {
		return fmt.Errorf("complete setup: %w", err)
	}
	u := User{ID: uuid.New(), Username: username, Role: RoleAdmin, CreatedAt: msTime(s.Service.Now().UnixMilli())}

	return s.Store.Tx(ctx, func(tx *sql.Tx) error {
		var stored []byte
		err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, setupTokenKey).Scan(&stored)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrBadSetupToken
		}
		if err != nil {
			return fmt.Errorf("complete setup: read token: %w", err)
		}
		if !tokenMatches(stored, token) {
			return ErrBadSetupToken
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users)`).Scan(&exists); err != nil {
			return fmt.Errorf("complete setup: count users: %w", err)
		}
		if exists {
			return ErrSetupDone
		}
		if err := insertUser(ctx, tx, u, hash); err != nil {
			return fmt.Errorf("complete setup: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, setupTokenKey); err != nil {
			return fmt.Errorf("complete setup: delete token: %w", err)
		}
		return nil
	})
}

// tokenMatches compares in constant time; an empty stored token never
// matches.
func tokenMatches(stored []byte, token string) bool {
	return len(stored) > 0 && subtle.ConstantTimeCompare(stored, []byte(token)) == 1
}
