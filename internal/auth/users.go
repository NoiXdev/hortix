package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/secretbox"
)

// Role is a user's role. An admin may do everything a viewer may.
type Role string

// The roles.
const (
	RoleAdmin  Role = "admin"
	RoleViewer Role = "viewer"
)

func (r Role) valid() bool { return r == RoleAdmin || r == RoleViewer }

// satisfies reports whether a user with role r may act as want.
func (r Role) satisfies(want Role) bool {
	return r == RoleAdmin || (r == RoleViewer && want == RoleViewer)
}

var (
	// ErrInvalidRole means the role is neither admin nor viewer.
	ErrInvalidRole = errors.New("role must be admin or viewer")
	// ErrUserExists means the username is taken (usernames compare
	// case-insensitively).
	ErrUserExists = errors.New("username already exists")
)

// User is a hub user. It never carries the password hash.
type User struct {
	ID       uuid.UUID
	Username string
	Role     Role
	// Managed users come from the config file.
	Managed   bool
	CreatedAt time.Time
	// DisabledAt is set while a managed user is missing from the config file
	// and while an admin has disabled an unmanaged user.
	DisabledAt *time.Time
	// TOTPEnabled is set while the user signs in with a TOTP code after the
	// password.
	TOTPEnabled bool
}

// Service manages users, sessions and the audit log. Instants are stored as
// unix milliseconds UTC. Use it by pointer; the zero seams default to the
// real argon2id functions. Log (nil discards) receives errors that cannot be
// returned to a caller, such as a failed session lookup in Require.
type Service struct {
	DB  *sql.DB
	Now func() time.Time
	Log *slog.Logger
	// Box seals TOTP secrets; without it TOTP cannot be set up.
	Box *secretbox.Box
	// Rand is the randomness of TOTP secrets and login challenges; nil
	// means crypto/rand.
	Rand io.Reader

	// check and hash are test seams; nil means CheckPassword and
	// HashPassword.
	check func(hash, pw string) (bool, error)
	hash  func(pw string) (string, error)

	dummyOnce sync.Once
	dummyHash string
	dummyErr  error
}

func (s *Service) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.New(slog.DiscardHandler)
}

func (s *Service) checkPassword(hash, pw string) (bool, error) {
	if s.check != nil {
		return s.check(hash, pw)
	}
	return CheckPassword(hash, pw)
}

func (s *Service) hashPassword(pw string) (string, error) {
	if s.hash != nil {
		return s.hash(pw)
	}
	return HashPassword(pw)
}

// dummy returns a hash of a random password, created once per Service. Login
// verifies against it for unknown and disabled users so they cost the same
// argon2 work as a wrong password.
func (s *Service) dummy() (string, error) {
	s.dummyOnce.Do(func() {
		pw := make([]byte, 32)
		if _, err := rand.Read(pw); err != nil {
			s.dummyErr = fmt.Errorf("create dummy hash: read randomness: %w", err)
			return
		}
		s.dummyHash, s.dummyErr = s.hashPassword(hex.EncodeToString(pw))
	})
	return s.dummyHash, s.dummyErr
}

// random returns the source of TOTP secrets, session tokens and login
// challenges.
func (s *Service) random() io.Reader {
	if s.Rand != nil {
		return s.Rand
	}
	return rand.Reader
}

// newToken returns tokenLen random bytes, the raw form of a session token or
// a login challenge.
func (s *Service) newToken() ([]byte, error) {
	raw := make([]byte, tokenLen)
	if _, err := io.ReadFull(s.random(), raw); err != nil {
		return nil, fmt.Errorf("read randomness: %w", err)
	}
	return raw, nil
}

// CreateUser creates an unmanaged user. The username must pass
// config.ValidUsername and be unique regardless of case; the password must
// have at least config.MinPasswordLength characters.
func (s *Service) CreateUser(ctx context.Context, username, pw string, role Role) (User, error) {
	hash, err := s.prepareUser(username, pw, role)
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	u := User{ID: uuid.New(), Username: username, Role: role, CreatedAt: msTime(s.Now().UnixMilli())}
	if err := insertUser(ctx, s.DB, u, hash); err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return u, nil
}

// prepareUser validates a new user and hashes its password.
func (s *Service) prepareUser(username, pw string, role Role) (string, error) {
	if err := checkUsername(username); err != nil {
		return "", err
	}
	if !role.valid() {
		return "", ErrInvalidRole
	}
	if err := checkPasswordPolicy(pw); err != nil {
		return "", err
	}
	return s.hashPassword(pw)
}

// execer is satisfied by *sql.DB and *sql.Tx.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// insertUser inserts u with the given hash; a taken username is
// ErrUserExists.
func insertUser(ctx context.Context, db execer, u User, hash string) error {
	var disabled sql.NullInt64
	if u.DisabledAt != nil {
		disabled = sql.NullInt64{Int64: u.DisabledAt.UnixMilli(), Valid: true}
	}
	res, err := db.ExecContext(ctx,
		`INSERT INTO users(id, username, password_hash, role, managed, created_at, disabled_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?) ON CONFLICT(username) DO NOTHING`,
		u.ID.String(), u.Username, hash, string(u.Role), u.Managed, u.CreatedAt.UnixMilli(), disabled)
	if err != nil {
		return fmt.Errorf("insert user: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("insert user: rows affected: %w", err)
	}
	if n == 0 {
		return ErrUserExists
	}
	return nil
}

// ListUsers returns all users ordered by username (case-insensitive).
func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY username`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []User
	for rows.Next() {
		u, _, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("list users: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return out, nil
}

// userColumns are the columns scanUser reads, in order. They name only users
// columns that no table joined to users repeats.
const userColumns = `id, username, role, managed, created_at, disabled_at, totp_enabled_at IS NOT NULL, password_hash`

// scanUser reads userColumns into a User and the password hash.
func scanUser(row interface{ Scan(...any) error }) (User, string, error) {
	var (
		u              User
		id, role, hash string
		created        int64
		disabled       sql.NullInt64
	)
	if err := row.Scan(&id, &u.Username, &role, &u.Managed, &created, &disabled, &u.TOTPEnabled, &hash); err != nil {
		return User{}, "", err
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return User{}, "", fmt.Errorf("parse user id: %w", err)
	}
	u.ID, u.Role, u.CreatedAt = parsed, Role(role), msTime(created)
	if disabled.Valid {
		t := msTime(disabled.Int64)
		u.DisabledAt = &t
	}
	return u, hash, nil
}

func msTime(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
