package auth

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

// configActor is the audit actor of changes made by ReconcileUsers.
const configActor = "config"

// userChange is the audit detail of a reconciled user. It never carries a
// password or a hash.
type userChange struct {
	Role    Role     `json:"role"`
	Changed []string `json:"changed,omitempty"`
}

// existingUser is a users row as ReconcileUsers sees it.
type existingUser struct {
	User
	hash string
}

// ReconcileUsers makes the users of the config file managed users. In one
// transaction it:
//
//   - creates each config user that does not exist, as a managed user;
//   - adopts an existing user of the same username (compared
//     case-insensitively): it becomes managed, takes the config username,
//     role and password, and is re-enabled;
//   - replaces a stored password hash only when the config password does not
//     verify against it;
//   - ends the sessions of a user whose password changed or who was adopted;
//   - disables a managed user that is no longer in the file and deletes its
//     sessions.
//
// Unmanaged users are never touched. Changes are audited with actor "config".
// Invalid input fails before anything is written.
func (s *Service) ReconcileUsers(ctx context.Context, users []config.User) error {
	if err := checkConfigUsers(users); err != nil {
		return fmt.Errorf("reconcile users: %w", err)
	}
	// argon2 runs before the transaction so the write lock is not held for
	// it.
	hashes, err := s.configHashes(ctx, users)
	if err != nil {
		return fmt.Errorf("reconcile users: %w", err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("reconcile users: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.reconcileTx(ctx, tx, users, hashes); err != nil {
		return fmt.Errorf("reconcile users: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("reconcile users: commit: %w", err)
	}
	return nil
}

func checkConfigUsers(users []config.User) error {
	seen := map[string]bool{}
	for i, u := range users {
		if err := checkUsername(u.Username); err != nil {
			return fmt.Errorf("users[%d]: %w", i, err)
		}
		if !Role(u.Role).valid() {
			return fmt.Errorf("users[%d]: %w", i, ErrInvalidRole)
		}
		if err := checkPasswordPolicy(u.Password); err != nil {
			return fmt.Errorf("users[%d]: %w", i, err)
		}
		key := strings.ToLower(u.Username)
		if seen[key] {
			return fmt.Errorf("users[%d]: %w: %q", i, ErrUserExists, u.Username)
		}
		seen[key] = true
	}
	return nil
}

// configHashes returns, per config user, the stored hash when the config
// password verifies against it, and a fresh hash otherwise.
func (s *Service) configHashes(ctx context.Context, users []config.User) ([]string, error) {
	existing, err := readUsers(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	hashes := make([]string, len(users))
	for i, u := range users {
		if e, ok := existing[strings.ToLower(u.Username)]; ok {
			// A stored hash that cannot be parsed is replaced like one that
			// does not match.
			if ok, err := s.checkPassword(e.hash, u.Password); err == nil && ok {
				hashes[i] = e.hash
				continue
			}
		}
		h, err := s.hashPassword(u.Password)
		if err != nil {
			return nil, fmt.Errorf("users[%d]: %w", i, err)
		}
		hashes[i] = h
	}
	return hashes, nil
}

func (s *Service) reconcileTx(ctx context.Context, tx *sql.Tx, users []config.User, hashes []string) error {
	existing, err := readUsers(ctx, tx)
	if err != nil {
		return err
	}
	now := s.Now()
	inConfig := map[string]bool{}
	for i, cu := range users {
		key := strings.ToLower(cu.Username)
		inConfig[key] = true
		role := Role(cu.Role)
		e, ok := existing[key]
		if !ok {
			u := User{ID: uuid.New(), Username: cu.Username, Role: role, Managed: true, CreatedAt: msTime(now.UnixMilli())}
			if err := insertUser(ctx, tx, u, hashes[i]); err != nil {
				return fmt.Errorf("users[%d]: %w", i, err)
			}
			if err := insertAudit(ctx, tx, now, configActor, "user.create", cu.Username, userChange{Role: role}); err != nil {
				return err
			}
			continue
		}
		changed := userChanges(e, cu.Username, role, hashes[i])
		if len(changed) == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET username = ?, password_hash = ?, role = ?, managed = 1, disabled_at = NULL WHERE id = ?`,
			cu.Username, hashes[i], string(role), e.ID.String()); err != nil {
			return fmt.Errorf("users[%d]: update user: %w", i, err)
		}
		// A new password or an adoption (which may raise the role of a
		// UI-created user) ends the user's sessions. A role change alone
		// needs nothing: Session reads the role on every request.
		if slices.Contains(changed, "password") || slices.Contains(changed, "adopted") {
			if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, e.ID.String()); err != nil {
				return fmt.Errorf("users[%d]: delete sessions: %w", i, err)
			}
		}
		if err := insertAudit(ctx, tx, now, configActor, "user.update", cu.Username, userChange{Role: role, Changed: changed}); err != nil {
			return err
		}
	}

	for _, key := range slices.Sorted(maps.Keys(existing)) {
		e := existing[key]
		if !e.Managed || e.DisabledAt != nil || inConfig[key] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET disabled_at = ? WHERE id = ?`, now.UnixMilli(), e.ID.String()); err != nil {
			return fmt.Errorf("disable user: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, e.ID.String()); err != nil {
			return fmt.Errorf("delete sessions of disabled user: %w", err)
		}
		if err := insertAudit(ctx, tx, now, configActor, "user.disable", e.Username, userChange{Role: e.Role}); err != nil {
			return err
		}
	}
	return nil
}

// userChanges lists what reconciling e to the config values changes.
func userChanges(e existingUser, username string, role Role, hash string) []string {
	var changed []string
	if !e.Managed {
		changed = append(changed, "adopted")
	}
	if e.DisabledAt != nil {
		changed = append(changed, "enabled")
	}
	if e.Username != username {
		changed = append(changed, "username")
	}
	if e.Role != role {
		changed = append(changed, "role")
	}
	if e.hash != hash {
		changed = append(changed, "password")
	}
	return changed
}

// queryer is satisfied by *sql.DB and *sql.Tx.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// readUsers returns all users with their hashes, keyed by lower-cased
// username.
func readUsers(ctx context.Context, db queryer) (map[string]existingUser, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+userColumns+` FROM users`)
	if err != nil {
		return nil, fmt.Errorf("read users: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]existingUser{}
	for rows.Next() {
		u, hash, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("read users: %w", err)
		}
		out[strings.ToLower(u.Username)] = existingUser{User: u, hash: hash}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read users: %w", err)
	}
	return out, nil
}
