package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

var (
	// ErrUserNotFound means no user has the id.
	ErrUserNotFound = errors.New("user not found")
	// ErrManagedUser means the user comes from the config file and changes
	// only there.
	ErrManagedUser = errors.New("user is managed by the config file")
	// ErrLastAdmin means the change would leave no enabled admin.
	ErrLastAdmin = errors.New("the last admin cannot be removed")
	// ErrWrongPassword means the current password given for a password change
	// does not match.
	ErrWrongPassword = errors.New("current password is wrong")
)

// UserChange is a partial update of an unmanaged user; nil fields keep their
// value.
type UserChange struct {
	Role     *Role
	Password *string
	Disabled *bool
}

// UpdateUser applies c to the unmanaged user id and returns the user and what
// changed ("role", "password", "disabled", "enabled"; nil when nothing did).
// A changed role or password, and disabling, end the user's sessions.
// Demoting or disabling the last enabled admin is ErrLastAdmin; the check and
// the write share one transaction, so concurrent requests cannot both remove
// an admin. A password is hashed before the transaction starts.
func (s *Service) UpdateUser(ctx context.Context, id uuid.UUID, c UserChange) (User, []string, error) {
	if c.Role != nil && !c.Role.valid() {
		return User{}, nil, fmt.Errorf("update user: %w", ErrInvalidRole)
	}
	var hash string
	if c.Password != nil {
		if err := checkPasswordPolicy(*c.Password); err != nil {
			return User{}, nil, fmt.Errorf("update user: %w", err)
		}
		h, err := s.hashPassword(*c.Password)
		if err != nil {
			return User{}, nil, fmt.Errorf("update user: %w", err)
		}
		hash = h
	}
	var (
		u       User
		changed []string
	)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		cur, err := unmanagedUser(ctx, tx, id)
		if err != nil {
			return err
		}
		u = cur
		if c.Role != nil && *c.Role != cur.Role {
			u.Role = *c.Role
			changed = append(changed, "role")
		}
		if c.Password != nil {
			changed = append(changed, "password")
		}
		if c.Disabled != nil && *c.Disabled != (cur.DisabledAt != nil) {
			if *c.Disabled {
				at := msTime(s.Now().UnixMilli())
				u.DisabledAt = &at
				changed = append(changed, "disabled")
			} else {
				u.DisabledAt = nil
				changed = append(changed, "enabled")
			}
		}
		if len(changed) == 0 {
			return nil
		}
		if isEnabledAdmin(cur) && !isEnabledAdmin(u) {
			if err := checkOtherAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		return writeUser(ctx, tx, u, hash, changed)
	})
	if err != nil {
		return User{}, nil, fmt.Errorf("update user: %w", err)
	}
	return u, changed, nil
}

// writeUser stores u's role and disabled state, and hash when it is set, and
// ends the user's sessions unless the change only enabled the user.
func writeUser(ctx context.Context, tx *sql.Tx, u User, hash string, changed []string) error {
	var disabled sql.NullInt64
	if u.DisabledAt != nil {
		disabled = sql.NullInt64{Int64: u.DisabledAt.UnixMilli(), Valid: true}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET role = ?, disabled_at = ?, password_hash = coalesce(nullif(?, ''), password_hash) WHERE id = ?`,
		string(u.Role), disabled, hash, u.ID.String()); err != nil {
		return fmt.Errorf("write user: %w", err)
	}
	if len(changed) == 1 && changed[0] == "enabled" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, u.ID.String()); err != nil {
		return fmt.Errorf("delete sessions: %w", err)
	}
	return nil
}

// DeleteUser deletes the unmanaged user id with its sessions and returns it.
// Deleting the last enabled admin is ErrLastAdmin, checked in the deleting
// transaction.
func (s *Service) DeleteUser(ctx context.Context, id uuid.UUID) (User, error) {
	var u User
	err := s.tx(ctx, func(tx *sql.Tx) error {
		cur, err := unmanagedUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if isEnabledAdmin(cur) {
			if err := checkOtherAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		// Sessions go with the user (ON DELETE CASCADE).
		if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id.String()); err != nil {
			return fmt.Errorf("delete user row: %w", err)
		}
		u = cur
		return nil
	})
	if err != nil {
		return User{}, fmt.Errorf("delete user: %w", err)
	}
	return u, nil
}

// ChangePassword sets the password of the unmanaged user id after verifying
// current, and ends every session of the user except the one of keepToken.
// A wrong current password is ErrWrongPassword, also when the password
// changed concurrently. It runs two argon2 operations.
func (s *Service) ChangePassword(ctx context.Context, id uuid.UUID, keepToken, current, next string) error {
	if err := checkPasswordPolicy(next); err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	row := s.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id.String())
	u, old, err := scanUser(row)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("change password: %w", ErrUserNotFound)
	case err != nil:
		return fmt.Errorf("change password: read user: %w", err)
	case u.Managed:
		return fmt.Errorf("change password: %w", ErrManagedUser)
	}
	ok, err := s.checkPassword(old, current)
	if err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	if !ok {
		return fmt.Errorf("change password: %w", ErrWrongPassword)
	}
	hash, err := s.hashPassword(next)
	if err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	// A malformed token keeps no session.
	var keep any
	if h, ok := tokenHash(keepToken); ok {
		keep = h
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE users SET password_hash = ? WHERE id = ? AND password_hash = ? AND managed = 0`,
			hash, id.String(), old)
		if err != nil {
			return fmt.Errorf("write password: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("write password: rows affected: %w", err)
		} else if n == 0 {
			return ErrWrongPassword
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM sessions WHERE user_id = ? AND (?2 IS NULL OR id_sha256 != ?2)`, id.String(), keep); err != nil {
			return fmt.Errorf("delete other sessions: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	return nil
}

// unmanagedUser reads the user id: ErrUserNotFound when it does not exist,
// ErrManagedUser when the config file owns it.
func unmanagedUser(ctx context.Context, tx *sql.Tx, id uuid.UUID) (User, error) {
	u, _, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id.String()))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return User{}, ErrUserNotFound
	case err != nil:
		return User{}, fmt.Errorf("read user: %w", err)
	case u.Managed:
		return User{}, ErrManagedUser
	}
	return u, nil
}

func isEnabledAdmin(u User) bool { return u.Role == RoleAdmin && u.DisabledAt == nil }

// checkOtherAdmin returns ErrLastAdmin unless an enabled admin other than id
// exists.
func checkOtherAdmin(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	var other bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM users WHERE role = 'admin' AND disabled_at IS NULL AND id != ?)`,
		id.String()).Scan(&other); err != nil {
		return fmt.Errorf("count admins: %w", err)
	}
	if !other {
		return ErrLastAdmin
	}
	return nil
}

// tx runs fn in one transaction, committing when fn returns nil. The store
// opens every transaction with BEGIN IMMEDIATE, so fn holds the write lock
// from its first read and concurrent transactions run one after another.
func (s *Service) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
