package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/noixdev/hortix/internal/config"
)

// targetColumns are read by scanTarget. A target uses only the columns of its
// type; the others hold their empty defaults.
const targetColumns = `id, name, type, s3_endpoint, s3_region, s3_bucket, s3_prefix,
		s3_path_style, s3_insecure, sftp_host, sftp_port, sftp_user, sftp_path, sftp_host_key,
		managed, config_removed, created_at, updated_at,
		length(access_key_sealed) > 0, length(secret_key_sealed) > 0, length(private_key_sealed) > 0`

func scanTarget(s scanner) (Target, error) {
	var t Target
	var created, updated int64
	if err := s.Scan(&t.ID, &t.Name, &t.Type, &t.S3.Endpoint, &t.S3.Region, &t.S3.Bucket, &t.S3.Prefix,
		&t.S3.PathStyle, &t.S3.Insecure, &t.SFTP.Host, &t.SFTP.Port, &t.SFTP.User, &t.SFTP.Path, &t.SFTP.HostKey,
		&t.Managed, &t.ConfigRemoved, &created, &updated,
		&t.HasAccessKey, &t.HasSecretKey, &t.HasPrivateKey); err != nil {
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

// targetSealed holds a target's sealed secrets. In a write, a nil value keeps
// the stored one and an empty non-nil value clears it.
type targetSealed struct{ access, secret, privateKey []byte }

// unchanged reports that writing s would keep every stored secret.
func (s targetSealed) unchanged() bool {
	return s.access == nil && s.secret == nil && s.privateKey == nil
}

func targetSecrets(ctx context.Context, q querier, id string) (targetSealed, error) {
	var s targetSealed
	if err := q.QueryRowContext(ctx,
		`SELECT access_key_sealed, secret_key_sealed, private_key_sealed FROM targets WHERE id = ?`, id).
		Scan(&s.access, &s.secret, &s.privateKey); err != nil {
		return targetSealed{}, fmt.Errorf("read target secrets: %w", err)
	}
	return s, nil
}

// withSecrets returns t with the stored secrets of its type in plain text.
func (c *Catalog) withSecrets(ctx context.Context, q querier, t Target) (Target, error) {
	stored, err := targetSecrets(ctx, q, t.ID)
	if err != nil {
		return Target{}, err
	}
	switch t.Type {
	case config.TypeS3:
		if t.S3.AccessKey, err = c.open(stored.access, aadTarget(t.ID, "access_key")); err != nil {
			return Target{}, err
		}
		if t.S3.SecretKey, err = c.open(stored.secret, aadTarget(t.ID, "secret_key")); err != nil {
			return Target{}, err
		}
	case config.TypeSFTP:
		if t.SFTP.PrivateKey, err = c.open(stored.privateKey, aadTarget(t.ID, "private_key")); err != nil {
			return Target{}, err
		}
	}
	return t, nil
}

// sealGiven seals every non-empty secret of t's type under t.ID; an empty one
// stays nil, which keeps the stored secret. The secrets of the other type are
// cleared.
func (c *Catalog) sealGiven(t Target) (targetSealed, error) {
	out := targetSealed{access: []byte{}, secret: []byte{}, privateKey: []byte{}}
	seal := func(dst *[]byte, plain, field string) error {
		*dst = nil
		if plain == "" {
			return nil
		}
		sealed, err := c.seal(plain, aadTarget(t.ID, field))
		*dst = sealed
		return err
	}
	var err error
	switch t.Type {
	case config.TypeS3:
		err = errors.Join(seal(&out.access, t.S3.AccessKey, "access_key"), seal(&out.secret, t.S3.SecretKey, "secret_key"))
	case config.TypeSFTP:
		err = seal(&out.privateKey, t.SFTP.PrivateKey, "private_key")
	}
	if err != nil {
		return targetSealed{}, err
	}
	return out, nil
}

// resealChanged returns the write that brings the stored secrets in line with
// t's: a secret of t's type that differs is resealed, a stored secret of the
// other type is cleared, and everything else stays nil (kept).
func (c *Catalog) resealChanged(stored targetSealed, t Target) (targetSealed, error) {
	clearIfSet := func(b []byte) []byte {
		if len(b) > 0 {
			return []byte{}
		}
		return nil
	}
	out := targetSealed{
		access: clearIfSet(stored.access), secret: clearIfSet(stored.secret), privateKey: clearIfSet(stored.privateKey),
	}
	var err error
	switch t.Type {
	case config.TypeS3:
		if out.access, err = c.resealIfChanged(stored.access, t.S3.AccessKey, aadTarget(t.ID, "access_key")); err != nil {
			return targetSealed{}, err
		}
		if out.secret, err = c.resealIfChanged(stored.secret, t.S3.SecretKey, aadTarget(t.ID, "secret_key")); err != nil {
			return targetSealed{}, err
		}
	case config.TypeSFTP:
		if out.privateKey, err = c.resealIfChanged(stored.privateKey, t.SFTP.PrivateKey, aadTarget(t.ID, "private_key")); err != nil {
			return targetSealed{}, err
		}
	}
	return out, nil
}

// insertTarget stores t, sealing the secrets of its type under t.ID; the
// settings and secrets of the other type are stored empty.
func (c *Catalog) insertTarget(ctx context.Context, tx *sql.Tx, t Target, managed bool) error {
	t = t.ofType()
	sealed, err := c.sealGiven(t)
	if err != nil {
		return err
	}
	now := millis(c.now())
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO targets (id, name, type, s3_endpoint, s3_region, s3_bucket, s3_prefix, s3_path_style,
		   s3_insecure, sftp_host, sftp_port, sftp_user, sftp_path, sftp_host_key,
		   access_key_sealed, secret_key_sealed, private_key_sealed, managed, config_removed, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		t.ID, t.Name, t.Type, t.S3.Endpoint, t.S3.Region, t.S3.Bucket, t.S3.Prefix, boolInt(t.S3.PathStyle),
		boolInt(t.S3.Insecure), t.SFTP.Host, t.SFTP.Port, t.SFTP.User, t.SFTP.Path, t.SFTP.HostKey,
		orEmpty(sealed.access), orEmpty(sealed.secret), orEmpty(sealed.privateKey), boolInt(managed), now, now); err != nil {
		return fmt.Errorf("insert target: %w", err)
	}
	return nil
}

// updateTarget overwrites every column of t.ID and clears config_removed. A
// nil sealed secret keeps the stored one.
func updateTarget(ctx context.Context, tx *sql.Tx, t Target, sealed targetSealed, managed bool, now int64) error {
	t = t.ofType()
	if _, err := tx.ExecContext(ctx,
		`UPDATE targets SET name = ?, type = ?, s3_endpoint = ?, s3_region = ?, s3_bucket = ?, s3_prefix = ?,
		   s3_path_style = ?, s3_insecure = ?,
		   sftp_host = ?, sftp_port = ?, sftp_user = ?, sftp_path = ?, sftp_host_key = ?,
		   access_key_sealed = COALESCE(?, access_key_sealed), secret_key_sealed = COALESCE(?, secret_key_sealed),
		   private_key_sealed = COALESCE(?, private_key_sealed),
		   managed = ?, config_removed = 0, updated_at = ?
		 WHERE id = ?`,
		t.Name, t.Type, t.S3.Endpoint, t.S3.Region, t.S3.Bucket, t.S3.Prefix, boolInt(t.S3.PathStyle),
		boolInt(t.S3.Insecure), t.SFTP.Host, t.SFTP.Port, t.SFTP.User, t.SFTP.Path, t.SFTP.HostKey,
		nullable(sealed.access), nullable(sealed.secret), nullable(sealed.privateKey),
		boolInt(managed), now, t.ID); err != nil {
		return fmt.Errorf("update target row: %w", err)
	}
	return nil
}

// orEmpty stores a missing secret as an empty blob.
func orEmpty(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}
