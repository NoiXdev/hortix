package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/noixdev/hortix/internal/config"
)

// Credential is a database login referenced by the label
// hortix.db.credential: <id>. The password is write-only and never returned.
type Credential struct {
	ID, User               string
	Managed, ConfigRemoved bool
}

const credentialColumns = `id, username, managed, config_removed` //nolint:gosec // column list, not a credential

func aadCredential(id string) string { return "credential:" + id }

// ListCredentials returns all credentials ordered by id.
func (c *Catalog) ListCredentials(ctx context.Context) ([]Credential, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+credentialColumns+` FROM credentials ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Credential
	for rows.Next() {
		cr, err := scanCredential(rows)
		if err != nil {
			return nil, fmt.Errorf("list credentials: %w", err)
		}
		out = append(out, cr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	return out, nil
}

// CreateCredential stores a new UI-owned credential under the caller-chosen
// id, which labels reference.
func (c *Catalog) CreateCredential(ctx context.Context, id, user, password string) (Credential, error) {
	if errs := config.ValidateCredential(config.Credential{ID: id, User: user, Password: password}); len(errs) > 0 {
		return Credential{}, fmt.Errorf("create credential: %w", invalid(errs...))
	}
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if _, err := getCredential(ctx, tx, id); err == nil {
			return errTaken("id", id)
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		return c.insertCredential(ctx, tx, id, user, password, false)
	})
	if err != nil {
		return Credential{}, fmt.Errorf("create credential: %w", err)
	}
	return Credential{ID: id, User: user}, nil
}

// UpdateCredential replaces the user of a UI-owned credential and, when
// password is not empty, its password.
func (c *Catalog) UpdateCredential(ctx context.Context, id, user, password string) (Credential, error) {
	var out Credential
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getCredential(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		check := config.Credential{ID: id, User: user, Password: nameOr(password, keptSecret)}
		if errs := config.ValidateCredential(check); len(errs) > 0 {
			return invalid(errs...)
		}
		var sealed []byte
		if password != "" {
			if sealed, err = c.seal(password, aadCredential(id)); err != nil {
				return err
			}
		}
		out = Credential{ID: id, User: user}
		return updateCredential(ctx, tx, id, user, sealed, false, millis(c.now()))
	})
	if err != nil {
		return Credential{}, fmt.Errorf("update credential: %w", err)
	}
	return out, nil
}

// DeleteCredential deletes a UI-owned credential; ErrInUse while a present
// job references it.
func (c *Catalog) DeleteCredential(ctx context.Context, id string) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getCredential(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		refs, err := credentialRefs(ctx, tx, id)
		if err != nil {
			return err
		}
		if len(refs) > 0 {
			return ErrInUse{Refs: refs}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM credentials WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete row: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete credential: %w", err)
	}
	return nil
}

func scanCredential(s scanner) (Credential, error) {
	var cr Credential
	if err := s.Scan(&cr.ID, &cr.User, &cr.Managed, &cr.ConfigRemoved); err != nil {
		return Credential{}, fmt.Errorf("scan credential: %w", err)
	}
	return cr, nil
}

func getCredential(ctx context.Context, q querier, id string) (Credential, error) {
	cr, err := scanCredential(q.QueryRowContext(ctx, `SELECT `+credentialColumns+` FROM credentials WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Credential{}, ErrNotFound
	}
	return cr, err
}

func sealedPassword(ctx context.Context, q querier, id string) ([]byte, error) {
	var sealed []byte
	if err := q.QueryRowContext(ctx, `SELECT password_sealed FROM credentials WHERE id = ?`, id).Scan(&sealed); err != nil {
		return nil, fmt.Errorf("read credential password: %w", err)
	}
	return sealed, nil
}

// credentialRefs returns "<agent name>/<job>" for each present job with a
// member that uses the credential.
func credentialRefs(ctx context.Context, q querier, id string) ([]string, error) {
	jobs, err := presentJobs(ctx, q, "")
	if err != nil {
		return nil, err
	}
	var refs []string
	for _, j := range jobs {
		for _, m := range j.inv.GetMembers() {
			if m.GetCredential() == id {
				refs = append(refs, j.agentName+"/"+j.inv.GetName())
			}
		}
	}
	return sortedRefs(refs), nil
}

func (c *Catalog) insertCredential(ctx context.Context, tx *sql.Tx, id, user, password string, managed bool) error {
	sealed, err := c.seal(password, aadCredential(id))
	if err != nil {
		return err
	}
	now := millis(c.now())
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO credentials (id, username, password_sealed, managed, config_removed, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 0, ?, ?)`, id, user, sealed, boolInt(managed), now, now); err != nil {
		return fmt.Errorf("insert credential: %w", err)
	}
	return nil
}

// updateCredential overwrites the row and clears config_removed. A nil sealed
// password keeps the stored one.
func updateCredential(ctx context.Context, tx *sql.Tx, id, user string, sealed []byte, managed bool, now int64) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE credentials SET username = ?, password_sealed = COALESCE(?, password_sealed),
		   managed = ?, config_removed = 0, updated_at = ?
		 WHERE id = ?`, user, nullable(sealed), boolInt(managed), now, id); err != nil {
		return fmt.Errorf("update credential row: %w", err)
	}
	return nil
}
