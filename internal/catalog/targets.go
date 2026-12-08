package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

// Target is a storage target.
type Target struct {
	ID, Name, Type         string
	S3                     S3Settings
	Managed, ConfigRemoved bool
	// HasAccessKey and HasSecretKey tell that a secret is stored; Get and
	// List fill them in place of the write-only values.
	HasAccessKey, HasSecretKey bool
	CreatedAt, UpdatedAt       time.Time
}

// S3Settings configures an S3 target. AccessKey and SecretKey are write-only:
// Get and List return them empty, and an empty value on update keeps the
// stored secret.
type S3Settings struct {
	Endpoint, Region, Bucket, Prefix string
	PathStyle, Insecure              bool
	AccessKey, SecretKey             string
}

const (
	targetColumns = `id, name, type, s3_endpoint, s3_region, s3_bucket, s3_prefix,
		s3_path_style, s3_insecure, managed, config_removed, created_at, updated_at,
		length(access_key_sealed) > 0, length(secret_key_sealed) > 0`
	targetNameTaken = `SELECT COUNT(*) FROM targets WHERE name = ? AND id <> ?`
	// keptSecret stands in for an unchanged write-only secret during
	// validation.
	keptSecret = "(kept)"
)

func aadTarget(id, field string) string { return "target:" + id + ":" + field }

// ListTargets returns all targets ordered by name.
func (c *Catalog) ListTargets(ctx context.Context) ([]Target, error) {
	ts, err := listTargets(ctx, c.db)
	if err != nil {
		return nil, fmt.Errorf("list targets: %w", err)
	}
	return ts, nil
}

func listTargets(ctx context.Context, q querier) ([]Target, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+targetColumns+` FROM targets ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("query targets: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Target
	for rows.Next() {
		t, err := scanTarget(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query targets: %w", err)
	}
	return out, nil
}

// GetTarget returns one target; ErrNotFound if it does not exist.
func (c *Catalog) GetTarget(ctx context.Context, id string) (Target, error) {
	t, err := getTarget(ctx, c.db, id)
	if err != nil {
		return Target{}, fmt.Errorf("get target: %w", err)
	}
	return t, nil
}

// CreateTarget stores a new UI-owned target under a new UUID; t.ID is
// ignored.
func (c *Catalog) CreateTarget(ctx context.Context, t Target) (Target, error) {
	t.ID = uuid.NewString()
	if err := checkTarget(t); err != nil {
		return Target{}, fmt.Errorf("create target: %w", err)
	}
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if err := nameFree(ctx, tx, targetNameTaken, "name", t.Name, t.ID); err != nil {
			return err
		}
		return c.insertTarget(ctx, tx, t, false)
	})
	if err != nil {
		return Target{}, fmt.Errorf("create target: %w", err)
	}
	return c.GetTarget(ctx, t.ID)
}

// UpdateTarget replaces the UI-owned target t.ID. An empty secret keeps the
// stored one.
func (c *Catalog) UpdateTarget(ctx context.Context, t Target) (Target, error) {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getTarget(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		check := t
		check.S3.AccessKey = nameOr(t.S3.AccessKey, keptSecret)
		check.S3.SecretKey = nameOr(t.S3.SecretKey, keptSecret)
		if err := checkTarget(check); err != nil {
			return err
		}
		if err := nameFree(ctx, tx, targetNameTaken, "name", t.Name, t.ID); err != nil {
			return err
		}
		var ak, sk []byte
		if t.S3.AccessKey != "" {
			if ak, err = c.seal(t.S3.AccessKey, aadTarget(t.ID, "access_key")); err != nil {
				return err
			}
		}
		if t.S3.SecretKey != "" {
			if sk, err = c.seal(t.S3.SecretKey, aadTarget(t.ID, "secret_key")); err != nil {
				return err
			}
		}
		return updateTarget(ctx, tx, t, ak, sk, false, millis(c.now()))
	})
	if err != nil {
		return Target{}, fmt.Errorf("update target: %w", err)
	}
	return c.GetTarget(ctx, t.ID)
}

// DeleteTarget deletes a UI-owned target; ErrInUse while a policy uses it.
func (c *Catalog) DeleteTarget(ctx context.Context, id string) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getTarget(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		refs, err := targetRefs(ctx, tx, id)
		if err != nil {
			return err
		}
		if len(refs) > 0 {
			return ErrInUse{Refs: refs}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM targets WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete row: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete target: %w", err)
	}
	return nil
}

// DuplicateTarget copies a target, managed or not, into a new UI-owned one
// named newName. The secrets are resealed under the new id.
func (c *Catalog) DuplicateTarget(ctx context.Context, id, newName string) (Target, error) {
	newID := uuid.NewString()
	err := c.tx(ctx, func(tx *sql.Tx) error {
		t, err := getTarget(ctx, tx, id)
		if err != nil {
			return err
		}
		if newName == "" {
			return invalid(errors.New("name: required"))
		}
		if err := nameFree(ctx, tx, targetNameTaken, "name", newName, newID); err != nil {
			return err
		}
		ak, sk, err := targetSecrets(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.S3.AccessKey, err = c.open(ak, aadTarget(id, "access_key")); err != nil {
			return err
		}
		if t.S3.SecretKey, err = c.open(sk, aadTarget(id, "secret_key")); err != nil {
			return err
		}
		t.ID, t.Name = newID, newName
		return c.insertTarget(ctx, tx, t, false)
	})
	if err != nil {
		return Target{}, fmt.Errorf("duplicate target: %w", err)
	}
	return c.GetTarget(ctx, newID)
}

// checkTarget applies the config rules plus a required name.
func checkTarget(t Target) error {
	var errs []error
	if t.Name == "" {
		errs = append(errs, errors.New("name: required"))
	}
	errs = append(errs, config.ValidateTarget(config.Target{ID: t.ID, Name: t.Name, Type: t.Type, S3: &config.S3{
		Endpoint: t.S3.Endpoint, Region: t.S3.Region, Bucket: t.S3.Bucket, Prefix: t.S3.Prefix,
		AccessKey: t.S3.AccessKey, SecretKey: t.S3.SecretKey, PathStyle: t.S3.PathStyle, Insecure: t.S3.Insecure,
	}})...)
	if len(errs) > 0 {
		return invalid(errs...)
	}
	return nil
}

func scanTarget(s scanner) (Target, error) {
	var t Target
	var created, updated int64
	if err := s.Scan(&t.ID, &t.Name, &t.Type, &t.S3.Endpoint, &t.S3.Region, &t.S3.Bucket, &t.S3.Prefix,
		&t.S3.PathStyle, &t.S3.Insecure, &t.Managed, &t.ConfigRemoved, &created, &updated,
		&t.HasAccessKey, &t.HasSecretKey); err != nil {
		return Target{}, fmt.Errorf("scan target: %w", err)
	}
	t.CreatedAt, t.UpdatedAt = fromMillis(created), fromMillis(updated)
	return t, nil
}

func getTarget(ctx context.Context, q querier, id string) (Target, error) {
	t, err := scanTarget(q.QueryRowContext(ctx, `SELECT `+targetColumns+` FROM targets WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, ErrNotFound
	}
	return t, err
}

func targetSecrets(ctx context.Context, q querier, id string) (access, secret []byte, err error) {
	if err := q.QueryRowContext(ctx, `SELECT access_key_sealed, secret_key_sealed FROM targets WHERE id = ?`, id).
		Scan(&access, &secret); err != nil {
		return nil, nil, fmt.Errorf("read target secrets: %w", err)
	}
	return access, secret, nil
}

// targetRefs returns the names of the policies that use the target.
func targetRefs(ctx context.Context, q querier, id string) ([]string, error) {
	refs, err := queryStrings(ctx, q,
		`SELECT p.name FROM policy_targets pt JOIN policies p ON p.id = pt.policy_id WHERE pt.target_id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("find target references: %w", err)
	}
	return sortedRefs(refs), nil
}

// insertTarget stores t, sealing its secrets under t.ID.
func (c *Catalog) insertTarget(ctx context.Context, tx *sql.Tx, t Target, managed bool) error {
	ak, err := c.seal(t.S3.AccessKey, aadTarget(t.ID, "access_key"))
	if err != nil {
		return err
	}
	sk, err := c.seal(t.S3.SecretKey, aadTarget(t.ID, "secret_key"))
	if err != nil {
		return err
	}
	now := millis(c.now())
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO targets (id, name, type, s3_endpoint, s3_region, s3_bucket, s3_prefix, s3_path_style,
		   s3_insecure, access_key_sealed, secret_key_sealed, managed, config_removed, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		t.ID, t.Name, t.Type, t.S3.Endpoint, t.S3.Region, t.S3.Bucket, t.S3.Prefix, boolInt(t.S3.PathStyle),
		boolInt(t.S3.Insecure), ak, sk, boolInt(managed), now, now); err != nil {
		return fmt.Errorf("insert target: %w", err)
	}
	return nil
}

// updateTarget overwrites every column of t.ID and clears config_removed. A
// nil sealed secret keeps the stored one.
func updateTarget(ctx context.Context, tx *sql.Tx, t Target, ak, sk []byte, managed bool, now int64) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE targets SET name = ?, type = ?, s3_endpoint = ?, s3_region = ?, s3_bucket = ?, s3_prefix = ?,
		   s3_path_style = ?, s3_insecure = ?,
		   access_key_sealed = COALESCE(?, access_key_sealed), secret_key_sealed = COALESCE(?, secret_key_sealed),
		   managed = ?, config_removed = 0, updated_at = ?
		 WHERE id = ?`,
		t.Name, t.Type, t.S3.Endpoint, t.S3.Region, t.S3.Bucket, t.S3.Prefix, boolInt(t.S3.PathStyle),
		boolInt(t.S3.Insecure), nullable(ak), nullable(sk), boolInt(managed), now, t.ID); err != nil {
		return fmt.Errorf("update target row: %w", err)
	}
	return nil
}
