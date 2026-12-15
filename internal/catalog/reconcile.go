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

// Reconcile applies the config file's targets, notification channels,
// policies and credentials as managed items, in one transaction:
//
//   - each item is upserted by id; a rename keeps the id and every reference;
//     an empty name defaults to the id; a UI item with a file id is adopted
//   - names never collide: managed names are parked during the upserts (see
//     reconcile_names.go), and a UI item or a kept removed item whose name the
//     file now uses is renamed "<name> (<id>)" with a warning
//   - a row whose values (secrets included) equal the file is not touched, so
//     its updated_at stays stable; only a differing secret is resealed
//   - the file's default policy becomes the default and the claim is stored
//     (SetDefaultPolicy is blocked while it stands); without one the current
//     default stays and the UI may change it
//   - a managed item missing from the file is deleted when unreferenced,
//     otherwise flagged config_removed with a warning
//   - the file's encryption.agents replace the config-managed agent keys as
//     a whole; an entry whose name more than one active agent has applies to
//     none of them and adds a warning
//
// The file is validated first (config.Validate and, the catalog being the
// hub's, config.ValidateHub); a failure is ErrInvalid and changes nothing. Users and the rest of encryption are not part of the
// catalog.
func (c *Catalog) Reconcile(ctx context.Context, f config.File) ([]string, error) {
	if errs := append(config.Validate(f), config.ValidateHub(f)...); len(errs) > 0 {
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
	// targets, policies and channels are the rows as they were before
	// parking.
	targets  map[string]Target
	policies map[string]Policy
	channels map[string]Channel
}

func (r *reconciler) warnf(format string, a ...any) {
	r.warnings = append(r.warnings, fmt.Sprintf(format, a...))
}

func (r *reconciler) run(ctx context.Context, f config.File) error {
	keepT, keepP, keepC, keepN := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, t := range f.Targets {
		keepT[t.ID] = true
	}
	for _, n := range f.Notifications {
		keepN[n.ID] = true
	}
	for _, p := range f.Policies {
		keepP[p.ID] = true
	}
	for _, cr := range f.Credentials {
		keepC[cr.ID] = true
	}
	if err := r.snapshotAndPark(ctx, keepT, keepP, keepN); err != nil {
		return err
	}
	for _, t := range f.Targets {
		if err := r.target(ctx, t); err != nil {
			return err
		}
	}
	// Channels go before policies, which reference them.
	for _, n := range f.Notifications {
		if err := r.channel(ctx, n); err != nil {
			return err
		}
	}
	for _, p := range f.Policies {
		if err := r.policy(ctx, p); err != nil {
			return err
		}
	}
	claimed := ""
	for _, p := range f.Policies {
		if p.Default {
			claimed = p.ID
			if err := setDefault(ctx, r.tx, p.ID); err != nil {
				return err
			}
		}
	}
	if err := setFileDefault(ctx, r.tx, claimed); err != nil {
		return err
	}
	warns, err := replaceConfigAgentKeys(ctx, r.tx, f.Encryption.Agents)
	if err != nil {
		return err
	}
	r.warnings = append(r.warnings, warns...)
	for _, cr := range f.Credentials {
		if err := r.credential(ctx, cr); err != nil {
			return err
		}
	}
	tn, pn, nn := targetNames(), policyNames(), channelNames()
	// Policies go first: removing one can free the targets and channels it
	// used.
	for _, rm := range []removal{
		{"policy", `SELECT id FROM policies WHERE managed = 1 ORDER BY id`,
			`UPDATE policies SET config_removed = 1, updated_at = ? WHERE id = ? AND config_removed = 0`,
			releaseRevokedAssignments, `DELETE FROM policies WHERE id = ?`, policyRefs, keepP, &pn, r.policyName},
		{"target", `SELECT id FROM targets WHERE managed = 1 ORDER BY id`,
			`UPDATE targets SET config_removed = 1, updated_at = ? WHERE id = ? AND config_removed = 0`,
			"", `DELETE FROM targets WHERE id = ?`, targetRefs, keepT, &tn, r.targetName},
		{"channel", `SELECT id FROM notification_channels WHERE managed = 1 ORDER BY id`,
			`UPDATE notification_channels SET config_removed = 1, updated_at = ? WHERE id = ? AND config_removed = 0`,
			"", `DELETE FROM notification_channels WHERE id = ?`, channelRefs, keepN, &nn, r.channelName},
		{"credential", `SELECT id FROM credentials WHERE managed = 1 ORDER BY id`,
			`UPDATE credentials SET config_removed = 1, updated_at = ? WHERE id = ? AND config_removed = 0`,
			"", `DELETE FROM credentials WHERE id = ?`, credentialRefs, keepC, nil, nil},
	} {
		if err := r.remove(ctx, rm); err != nil {
			return err
		}
	}
	return nil
}

func (r *reconciler) targetName(id string) string  { return r.targets[id].Name }
func (r *reconciler) policyName(id string) string  { return r.policies[id].Name }
func (r *reconciler) channelName(id string) string { return r.channels[id].Name }

func (r *reconciler) target(ctx context.Context, ft config.Target) error {
	want := targetFromConfig(ft)
	names := targetNames()
	if err := r.claim(ctx, names, want.Name, want.ID); err != nil {
		return err
	}
	cur, ok := r.targets[ft.ID]
	if !ok {
		return r.c.insertTarget(ctx, r.tx, want, true)
	}
	if !cur.Managed {
		r.warnf("target %s is now managed by the configuration file", ft.ID)
	}
	if cur.Type != want.Type {
		r.warnf("target %s changed type from %s to %s; archives on the old storage are no longer managed",
			ft.ID, cur.Type, want.Type)
	}
	stored, err := targetSecrets(ctx, r.tx, ft.ID)
	if err != nil {
		return err
	}
	// The file is authoritative, so it may change a target's type; the
	// secrets of the old type are then cleared.
	sealed, err := r.c.resealChanged(stored, want)
	if err != nil {
		return err
	}
	public := want.public()
	same := cur.Name == public.Name && cur.Type == public.Type && cur.S3 == public.S3 && cur.SFTP == public.SFTP
	if same && sealed.unchanged() && cur.Managed && !cur.ConfigRemoved {
		return r.unpark(ctx, names, ft.ID, want.Name)
	}
	return updateTarget(ctx, r.tx, want, sealed, true, r.now)
}

func (r *reconciler) channel(ctx context.Context, fc config.Channel) error {
	want := channelFromConfig(fc)
	names := channelNames()
	if err := r.claim(ctx, names, want.Name, want.ID); err != nil {
		return err
	}
	cur, ok := r.channels[fc.ID]
	if !ok {
		return r.c.insertChannel(ctx, r.tx, want, true)
	}
	if !cur.Managed {
		r.warnf("channel %s is now managed by the configuration file", fc.ID)
	}
	stored, err := channelSecrets(ctx, r.tx, fc.ID)
	if err != nil {
		return err
	}
	sealed, err := r.c.resealChannel(stored, want)
	if err != nil {
		return err
	}
	public := want.public()
	same := cur.Name == public.Name && cur.Type == public.Type && cur.Language == public.Language &&
		slices.Equal(cur.Events, public.Events) && cur.Webhook == public.Webhook && sameEmail(cur.Email, public.Email)
	if same && sealed.unchanged() && cur.Managed && !cur.ConfigRemoved {
		return r.unpark(ctx, names, fc.ID, want.Name)
	}
	return updateChannel(ctx, r.tx, want, sealed, true, r.now)
}

// sameEmail compares two e-mail settings, recipients in order.
func sameEmail(a, b EmailSettings) bool {
	return slices.Equal(a.To, b.To) && a.Host == b.Host && a.Port == b.Port && a.Security == b.Security &&
		a.Username == b.Username && a.Password == b.Password && a.From == b.From
}

func (r *reconciler) policy(ctx context.Context, fp config.Policy) error {
	want := Policy{ID: fp.ID, Name: config.EffectiveName(fp.Name, fp.ID), Schedule: fp.Schedule, TargetIDs: fp.Targets,
		ChannelIDs: uniqueSorted(fp.Notifications),
		Retention: retention.Policy{KeepLast: fp.Retention.KeepLast, KeepDaily: fp.Retention.KeepDaily,
			KeepWeekly: fp.Retention.KeepWeekly, KeepMonthly: fp.Retention.KeepMonthly}}
	names := policyNames()
	if err := r.claim(ctx, names, want.Name, want.ID); err != nil {
		return err
	}
	cur, ok := r.policies[fp.ID]
	if !ok {
		return r.c.insertPolicy(ctx, r.tx, want, true)
	}
	if !cur.Managed {
		r.warnf("policy %s is now managed by the configuration file", fp.ID)
	}
	same := cur.Name == want.Name && cur.Schedule == want.Schedule && cur.Retention == want.Retention &&
		slices.Equal(cur.TargetIDs, want.TargetIDs) && slices.Equal(cur.ChannelIDs, want.ChannelIDs)
	if same && cur.Managed && !cur.ConfigRemoved {
		return r.unpark(ctx, names, fp.ID, want.Name)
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

// removal describes how managed items of one kind leave the catalog. names
// and oldName are nil for kinds without names.
type removal struct {
	kind              string
	listManaged, flag string
	release           string // optional: run before del, drops rows that are no reference
	del               string
	refs              func(context.Context, querier, string) ([]string, error)
	keep              map[string]bool
	names             *nameSQL
	oldName           func(id string) string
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
			if rm.release != "" {
				if _, err := r.tx.ExecContext(ctx, rm.release, id); err != nil {
					return fmt.Errorf("release removed %s: %w", rm.kind, err)
				}
			}
			if _, err := r.tx.ExecContext(ctx, rm.del, id); err != nil {
				return fmt.Errorf("delete removed %s: %w", rm.kind, err)
			}
			continue
		}
		if _, err := r.tx.ExecContext(ctx, rm.flag, r.now, id); err != nil {
			return fmt.Errorf("flag removed %s: %w", rm.kind, err)
		}
		r.warnf("%s %s removed from config but still used by %s", rm.kind, id, strings.Join(refs, ", "))
		if rm.names != nil {
			if err := r.restore(ctx, *rm.names, id, rm.oldName(id)); err != nil {
				return err
			}
		}
	}
	return nil
}
