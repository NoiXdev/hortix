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

// Target is a storage target of type s3 or sftp. Only the settings block
// that matches Type is stored; the other one is always empty.
type Target struct {
	ID, Name, Type         string
	S3                     S3Settings
	SFTP                   SFTPSettings
	Managed, ConfigRemoved bool
	// HasAccessKey, HasSecretKey and HasPrivateKey tell that a secret is
	// stored; Get and List fill them in place of the write-only values.
	HasAccessKey, HasSecretKey, HasPrivateKey bool
	CreatedAt, UpdatedAt                      time.Time
}

// S3Settings configures an S3 target. AccessKey and SecretKey are write-only:
// Get and List return them empty, and an empty value on update keeps the
// stored secret.
type S3Settings struct {
	Endpoint, Region, Bucket, Prefix string
	PathStyle, Insecure              bool
	AccessKey, SecretKey             string
}

// SFTPSettings configures an SFTP target. Port 0 means 22. HostKey is the
// SHA256 fingerprint of one of the server's host keys. PrivateKey is
// write-only: Get and List return it empty, and an empty value on update
// keeps the stored key.
type SFTPSettings struct {
	Host                string
	Port                int
	User, Path, HostKey string
	PrivateKey          string
}

const (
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

// UpdateTarget replaces the UI-owned target t.ID. An empty type or secret
// keeps the stored one; any other type than the stored one is refused.
func (c *Catalog) UpdateTarget(ctx context.Context, t Target) (Target, error) {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getTarget(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		if t.Type == "" {
			t.Type = cur.Type
		}
		if t.Type != cur.Type {
			return invalid(errors.New("type: cannot change"))
		}
		check := t
		check.S3.AccessKey = nameOr(t.S3.AccessKey, keptSecret)
		check.S3.SecretKey = nameOr(t.S3.SecretKey, keptSecret)
		check.SFTP.PrivateKey = nameOr(t.SFTP.PrivateKey, keptSecret)
		if err := checkTarget(check); err != nil {
			return err
		}
		if err := nameFree(ctx, tx, targetNameTaken, "name", t.Name, t.ID); err != nil {
			return err
		}
		sealed, err := c.sealGiven(t)
		if err != nil {
			return err
		}
		return updateTarget(ctx, tx, t, sealed, false, millis(c.now()))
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
		if t, err = c.withSecrets(ctx, tx, t); err != nil {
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
	errs = append(errs, config.ValidateTarget(configTarget(t))...)
	if len(errs) > 0 {
		return invalid(errs...)
	}
	return nil
}

// configTarget is t in the config's shape, with both settings blocks.
func configTarget(t Target) config.Target {
	return config.Target{ID: t.ID, Name: t.Name, Type: t.Type,
		S3: &config.S3{
			Endpoint: t.S3.Endpoint, Region: t.S3.Region, Bucket: t.S3.Bucket, Prefix: t.S3.Prefix,
			AccessKey: t.S3.AccessKey, SecretKey: t.S3.SecretKey, PathStyle: t.S3.PathStyle, Insecure: t.S3.Insecure,
		},
		SFTP: &config.SFTP{
			Host: t.SFTP.Host, Port: t.SFTP.Port, User: t.SFTP.User, Path: t.SFTP.Path,
			PrivateKey: t.SFTP.PrivateKey, HostKey: t.SFTP.HostKey,
		},
	}
}

// targetFromConfig is a config file target as a catalog target; the settings
// block of the other type is left empty.
func targetFromConfig(ft config.Target) Target {
	t := Target{ID: ft.ID, Name: config.EffectiveName(ft.Name, ft.ID), Type: ft.Type}
	if s := ft.S3; s != nil && ft.Type == config.TypeS3 {
		t.S3 = S3Settings{Endpoint: s.Endpoint, Region: s.Region, Bucket: s.Bucket, Prefix: s.Prefix,
			PathStyle: s.PathStyle, Insecure: s.Insecure, AccessKey: s.AccessKey, SecretKey: s.SecretKey}
	}
	if s := ft.SFTP; s != nil && ft.Type == config.TypeSFTP {
		t.SFTP = SFTPSettings{Host: s.Host, Port: s.Port, User: s.User, Path: s.Path,
			HostKey: s.HostKey, PrivateKey: s.PrivateKey}
	}
	return t
}

// ofType clears the settings block that does not match t's type.
func (t Target) ofType() Target {
	if t.Type != config.TypeS3 {
		t.S3 = S3Settings{}
	}
	if t.Type != config.TypeSFTP {
		t.SFTP = SFTPSettings{}
	}
	return t
}

// public is t without its write-only secrets.
func (t Target) public() Target {
	t.S3.AccessKey, t.S3.SecretKey, t.SFTP.PrivateKey = "", "", ""
	return t
}
