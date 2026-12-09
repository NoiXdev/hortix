package catalog

import (
	"context"
	"fmt"
)

// Names are UNIQUE per kind, and a reload may swap names or give a name to a
// new id while the old id stays (flagged) or goes. Reconcile therefore parks
// the names of every managed row and of every row the file takes over at a
// unique placeholder (NUL + id) before the upserts, and gives each parked row
// its final name afterwards. Parking and restoring a name never touches
// updated_at; only a real rename does.

// nameSQL holds one kind's statements for the name handling.
type nameSQL struct {
	kind   string
	park   string // name := NUL || id
	set    string // name := ?, updated_at untouched
	rename string // name := ?, updated_at := ?
	holder string // ids of other rows holding a name
}

func targetNames() nameSQL {
	return nameSQL{
		kind:   "target",
		park:   `UPDATE targets SET name = char(0) || id WHERE id = ?`,
		set:    `UPDATE targets SET name = ? WHERE id = ?`,
		rename: `UPDATE targets SET name = ?, updated_at = ? WHERE id = ?`,
		holder: `SELECT id FROM targets WHERE name = ? AND id <> ?`,
	}
}

func policyNames() nameSQL {
	return nameSQL{
		kind:   "policy",
		park:   `UPDATE policies SET name = char(0) || id WHERE id = ?`,
		set:    `UPDATE policies SET name = ? WHERE id = ?`,
		rename: `UPDATE policies SET name = ?, updated_at = ? WHERE id = ?`,
		holder: `SELECT id FROM policies WHERE name = ? AND id <> ?`,
	}
}

func channelNames() nameSQL {
	return nameSQL{
		kind:   "channel",
		park:   `UPDATE notification_channels SET name = char(0) || id WHERE id = ?`,
		set:    `UPDATE notification_channels SET name = ? WHERE id = ?`,
		rename: `UPDATE notification_channels SET name = ?, updated_at = ? WHERE id = ?`,
		holder: `SELECT id FROM notification_channels WHERE name = ? AND id <> ?`,
	}
}

// snapshotAndPark reads the current targets, policies and channels, then
// parks the names of the managed ones and of those whose id is in the file.
func (r *reconciler) snapshotAndPark(ctx context.Context, fileTargets, filePolicies, fileChannels map[string]bool) error {
	ts, err := listTargets(ctx, r.tx)
	if err != nil {
		return err
	}
	ps, err := listPolicies(ctx, r.tx)
	if err != nil {
		return err
	}
	r.targets, r.policies = make(map[string]Target, len(ts)), make(map[string]Policy, len(ps))
	tn, pn := targetNames(), policyNames()
	for _, t := range ts {
		r.targets[t.ID] = t
		if t.Managed || fileTargets[t.ID] {
			if err := r.exec(ctx, "park target name", tn.park, t.ID); err != nil {
				return err
			}
		}
	}
	for _, p := range ps {
		r.policies[p.ID] = p
		if p.Managed || filePolicies[p.ID] {
			if err := r.exec(ctx, "park policy name", pn.park, p.ID); err != nil {
				return err
			}
		}
	}
	return r.snapshotAndParkChannels(ctx, fileChannels)
}

func (r *reconciler) snapshotAndParkChannels(ctx context.Context, fileChannels map[string]bool) error {
	cs, err := listChannels(ctx, r.tx)
	if err != nil {
		return err
	}
	r.channels = make(map[string]Channel, len(cs))
	nn := channelNames()
	for _, ch := range cs {
		r.channels[ch.ID] = ch
		if ch.Managed || fileChannels[ch.ID] {
			if err := r.exec(ctx, "park channel name", nn.park, ch.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// claim frees name for the file item id. Every managed row is parked, so a
// holder is a UI row; it is renamed away with a warning.
func (r *reconciler) claim(ctx context.Context, ns nameSQL, name, id string) error {
	holders, err := queryStrings(ctx, r.tx, ns.holder, name, id)
	if err != nil {
		return fmt.Errorf("find %s name holder: %w", ns.kind, err)
	}
	for _, h := range holders {
		if err := r.renameAway(ctx, ns, h, name); err != nil {
			return err
		}
	}
	return nil
}

// unpark gives an unchanged parked row its name back without touching
// updated_at.
func (r *reconciler) unpark(ctx context.Context, ns nameSQL, id, name string) error {
	return r.exec(ctx, "restore "+ns.kind+" name", ns.set, name, id)
}

// restore gives a kept removed row its old name back, or renames it away
// when a file item now uses that name.
func (r *reconciler) restore(ctx context.Context, ns nameSQL, id, name string) error {
	holders, err := queryStrings(ctx, r.tx, ns.holder, name, id)
	if err != nil {
		return fmt.Errorf("find %s name holder: %w", ns.kind, err)
	}
	if len(holders) > 0 {
		return r.renameAway(ctx, ns, id, name)
	}
	return r.unpark(ctx, ns, id, name)
}

// renameAway renames row id to "<name> (<id>)" because the file uses name.
func (r *reconciler) renameAway(ctx context.Context, ns nameSQL, id, name string) error {
	renamed := fmt.Sprintf("%s (%s)", name, id)
	if err := r.exec(ctx, "rename "+ns.kind, ns.rename, renamed, r.now, id); err != nil {
		return err
	}
	r.warnf("%s %s renamed to %q because the configuration file uses %q", ns.kind, id, renamed, name)
	return nil
}

func (r *reconciler) exec(ctx context.Context, what, query string, args ...any) error {
	if _, err := r.tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}
