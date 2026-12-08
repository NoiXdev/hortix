package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/retention"
)

// Reconcile applies the config file's targets, policies and credentials as
// managed items, in one transaction:
//
//   - each item is upserted by id; a rename keeps the id and every reference;
//     an empty name defaults to the id; a UI item with a file id is adopted
//   - a row whose values (secrets included) equal the file is not touched, so
//     its updated_at stays stable; only a differing secret is resealed
//   - the file's default policy becomes the default; without one the current
//     default stays
//   - a managed item missing from the file is deleted when unreferenced,
//     otherwise flagged config_removed with a warning
//
// The file is validated first (config.Validate); a failure is ErrInvalid and
// changes nothing. Users and encryption are not part of the catalog.
func (c *Catalog) Reconcile(ctx context.Context, f config.File) ([]string, error) {
	if errs := config.Validate(f); len(errs) > 0 {
		return nil, fmt.Errorf("reconcile config: %w", invalid(errs...))
	}
	r := &reconciler{c: c, now: millis(c.now())}
	if err := c.tx(ctx, func(tx *sql.Tx) error {
		r.tx = tx
		return r.run(ctx, f)
	}); err != nil {
		return nil, fmt.Errorf("reconcile config: %w", err)
	}
	c.setPath(f.Path)
	return r.warnings, nil
}

type reconciler struct {
	c        *Catalog
	tx       *sql.Tx
	now      int64
	warnings []string
}

func (r *reconciler) warnf(format string, a ...any) {
	r.warnings = append(r.warnings, fmt.Sprintf(format, a...))
}

func (r *reconciler) run(ctx context.Context, f config.File) error {
	keepT, keepP, keepC := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i, t := range f.Targets {
		keepT[t.ID] = true
		if err := r.target(ctx, fmt.Sprintf("targets[%d]", i), t); err != nil {
			return err
		}
	}
	for i, p := range f.Policies {
		keepP[p.ID] = true
		if err := r.policy(ctx, fmt.Sprintf("policies[%d]", i), p); err != nil {
			return err
		}
	}
	for _, p := range f.Policies {
		if p.Default {
			if err := setDefault(ctx, r.tx, p.ID); err != nil {
				return err
			}
		}
	}
	for _, cr := range f.Credentials {
		keepC[cr.ID] = true
		if err := r.credential(ctx, cr); err != nil {
			return err
		}
	}
	// Policies go first: removing one can free the targets it used.
	for _, rm := range []removal{
		{"policy", `SELECT id FROM policies WHERE managed = 1 ORDER BY id`,
			`UPDATE policies SET config_removed = 1, updated_at = ? WHERE id = ? AND config_removed = 0`,
			`DELETE FROM policies WHERE id = ?`, policyRefs, keepP},
		{"target", `SELECT id FROM targets WHERE managed = 1 ORDER BY id`,
			`UPDATE targets SET config_removed = 1, updated_at = ? WHERE id = ? AND config_removed = 0`,
			`DELETE FROM targets WHERE id = ?`, targetRefs, keepT},
		{"credential", `SELECT id FROM credentials WHERE managed = 1 ORDER BY id`,
			`UPDATE credentials SET config_removed = 1, updated_at = ? WHERE id = ? AND config_removed = 0`,
			`DELETE FROM credentials WHERE id = ?`, credentialRefs, keepC},
	} {
		if err := r.remove(ctx, rm); err != nil {
			return err
		}
	}
	return nil
}

func (r *reconciler) target(ctx context.Context, path string, ft config.Target) error {
	want := Target{ID: ft.ID, Name: config.EffectiveName(ft.Name, ft.ID), Type: ft.Type, S3: S3Settings{
		Endpoint: ft.S3.Endpoint, Region: ft.S3.Region, Bucket: ft.S3.Bucket, Prefix: ft.S3.Prefix,
		PathStyle: ft.S3.PathStyle, Insecure: ft.S3.Insecure, AccessKey: ft.S3.AccessKey, SecretKey: ft.S3.SecretKey,
	}}
	cur, err := getTarget(ctx, r.tx, ft.ID)
	if errors.Is(err, ErrNotFound) {
		if err := nameFree(ctx, r.tx, targetNameTaken, path+".name", want.Name, want.ID); err != nil {
			return err
		}
		return r.c.insertTarget(ctx, r.tx, want, true)
	}
	if err != nil {
		return err
	}
	if !cur.Managed {
		r.warnf("target %s is now managed by the configuration file", ft.ID)
	}
	storedA, storedS, err := targetSecrets(ctx, r.tx, ft.ID)
	if err != nil {
		return err
	}
	ak, err := r.c.resealIfChanged(storedA, want.S3.AccessKey, aadTarget(ft.ID, "access_key"))
	if err != nil {
		return err
	}
	sk, err := r.c.resealIfChanged(storedS, want.S3.SecretKey, aadTarget(ft.ID, "secret_key"))
	if err != nil {
		return err
	}
	public := want
	public.S3.AccessKey, public.S3.SecretKey = "", ""
	same := cur.Name == public.Name && cur.Type == public.Type && cur.S3 == public.S3
	if same && ak == nil && sk == nil && cur.Managed && !cur.ConfigRemoved {
		return nil
	}
	if err := nameFree(ctx, r.tx, targetNameTaken, path+".name", want.Name, want.ID); err != nil {
		return err
	}
	return updateTarget(ctx, r.tx, want, ak, sk, true, r.now)
}

func (r *reconciler) policy(ctx context.Context, path string, fp config.Policy) error {
	want := Policy{ID: fp.ID, Name: config.EffectiveName(fp.Name, fp.ID), Schedule: fp.Schedule, TargetIDs: fp.Targets,
		Retention: retention.Policy{KeepLast: fp.Retention.KeepLast, KeepDaily: fp.Retention.KeepDaily,
			KeepWeekly: fp.Retention.KeepWeekly, KeepMonthly: fp.Retention.KeepMonthly}}
	cur, err := getPolicy(ctx, r.tx, fp.ID)
	if errors.Is(err, ErrNotFound) {
		if err := nameFree(ctx, r.tx, policyNameTaken, path+".name", want.Name, want.ID); err != nil {
			return err
		}
		return r.c.insertPolicy(ctx, r.tx, want, true)
	}
	if err != nil {
		return err
	}
	if !cur.Managed {
		r.warnf("policy %s is now managed by the configuration file", fp.ID)
	}
	same := cur.Name == want.Name && cur.Schedule == want.Schedule && cur.Retention == want.Retention &&
		slices.Equal(cur.TargetIDs, want.TargetIDs)
	if same && cur.Managed && !cur.ConfigRemoved {
		return nil
	}
	if err := nameFree(ctx, r.tx, policyNameTaken, path+".name", want.Name, want.ID); err != nil {
		return err
	}
	return updatePolicy(ctx, r.tx, want, true, r.now)
}

func (r *reconciler) credential(ctx context.Context, fc config.Credential) error {
	cur, err := getCredential(ctx, r.tx, fc.ID)
	if errors.Is(err, ErrNotFound) {
		return r.c.insertCredential(ctx, r.tx, fc.ID, fc.User, fc.Password, true)
	}
	if err != nil {
		return err
	}
	if !cur.Managed {
		r.warnf("credential %s is now managed by the configuration file", fc.ID)
	}
	stored, err := sealedPassword(ctx, r.tx, fc.ID)
	if err != nil {
		return err
	}
	sealed, err := r.c.resealIfChanged(stored, fc.Password, aadCredential(fc.ID))
	if err != nil {
		return err
	}
	if cur.User == fc.User && sealed == nil && cur.Managed && !cur.ConfigRemoved {
		return nil
	}
	return updateCredential(ctx, r.tx, fc.ID, fc.User, sealed, true, r.now)
}

// removal describes how managed items of one kind leave the catalog.
type removal struct {
	kind              string
	listManaged, flag string
	del               string
	refs              func(context.Context, querier, string) ([]string, error)
	keep              map[string]bool
}

func (r *reconciler) remove(ctx context.Context, rm removal) error {
	ids, err := queryStrings(ctx, r.tx, rm.listManaged)
	if err != nil {
		return fmt.Errorf("list managed %s ids: %w", rm.kind, err)
	}
	for _, id := range ids {
		if rm.keep[id] {
			continue
		}
		refs, err := rm.refs(ctx, r.tx, id)
		if err != nil {
			return err
		}
		if len(refs) == 0 {
			if _, err := r.tx.ExecContext(ctx, rm.del, id); err != nil {
				return fmt.Errorf("delete removed %s: %w", rm.kind, err)
			}
			continue
		}
		if _, err := r.tx.ExecContext(ctx, rm.flag, r.now, id); err != nil {
			return fmt.Errorf("flag removed %s: %w", rm.kind, err)
		}
		r.warnf("%s %s removed from config but still used by %s", rm.kind, id, strings.Join(refs, ", "))
	}
	return nil
}
