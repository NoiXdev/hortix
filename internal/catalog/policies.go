package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/retention"
)

// Policy is a backup policy. TargetIDs are in upload order. At most one
// policy is the Default; it changes only through SetDefaultPolicy (or the
// config file), never through Create or Update.
type Policy struct {
	ID, Name, Schedule              string
	TargetIDs                       []string
	Retention                       retention.Policy
	Default, Managed, ConfigRemoved bool
}

const (
	policyColumns = `id, name, schedule, keep_last, keep_daily, keep_weekly, keep_monthly,
		is_default, managed, config_removed`
	policyNameTaken = `SELECT COUNT(*) FROM policies WHERE name = ? AND id <> ?`
)

// ListPolicies returns all policies ordered by name.
func (c *Catalog) ListPolicies(ctx context.Context) ([]Policy, error) {
	ps, err := listPolicies(ctx, c.db)
	if err != nil {
		return nil, fmt.Errorf("list policies: %w", err)
	}
	return ps, nil
}

// GetPolicy returns one policy; ErrNotFound if it does not exist.
func (c *Catalog) GetPolicy(ctx context.Context, id string) (Policy, error) {
	p, err := getPolicy(ctx, c.db, id)
	if err != nil {
		return Policy{}, fmt.Errorf("get policy: %w", err)
	}
	return p, nil
}

// CreatePolicy stores a new UI-owned policy under a new UUID; p.ID and
// p.Default are ignored. It becomes the default when there is none.
func (c *Catalog) CreatePolicy(ctx context.Context, p Policy) (Policy, error) {
	p.ID = uuid.NewString()
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if err := checkPolicy(ctx, tx, p); err != nil {
			return err
		}
		return c.insertPolicy(ctx, tx, p, false)
	})
	if err != nil {
		return Policy{}, fmt.Errorf("create policy: %w", err)
	}
	return c.GetPolicy(ctx, p.ID)
}

// UpdatePolicy replaces the UI-owned policy p.ID; p.Default is ignored.
func (c *Catalog) UpdatePolicy(ctx context.Context, p Policy) (Policy, error) {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getPolicy(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		if err := checkPolicy(ctx, tx, p); err != nil {
			return err
		}
		return updatePolicy(ctx, tx, p, false, millis(c.now()))
	})
	if err != nil {
		return Policy{}, fmt.Errorf("update policy: %w", err)
	}
	return c.GetPolicy(ctx, p.ID)
}

// DeletePolicy deletes a UI-owned policy; ErrInUse while it is the default
// or assigned to a job.
func (c *Catalog) DeletePolicy(ctx context.Context, id string) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		cur, err := getPolicy(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur.Managed {
			return c.managed()
		}
		refs, err := policyRefs(ctx, tx, id)
		if err != nil {
			return err
		}
		if len(refs) > 0 {
			return ErrInUse{Refs: refs}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM policies WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete row: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete policy: %w", err)
	}
	return nil
}

// DuplicatePolicy copies a policy, managed or not, into a new UI-owned one
// named newName. The copy becomes the default only when there is none.
func (c *Catalog) DuplicatePolicy(ctx context.Context, id, newName string) (Policy, error) {
	newID := uuid.NewString()
	err := c.tx(ctx, func(tx *sql.Tx) error {
		p, err := getPolicy(ctx, tx, id)
		if err != nil {
			return err
		}
		if newName == "" {
			return invalid(errors.New("name: required"))
		}
		if err := nameFree(ctx, tx, policyNameTaken, "name", newName, newID); err != nil {
			return err
		}
		p.ID, p.Name = newID, newName
		return c.insertPolicy(ctx, tx, p, false)
	})
	if err != nil {
		return Policy{}, fmt.Errorf("duplicate policy: %w", err)
	}
	return c.GetPolicy(ctx, newID)
}

// SetDefaultPolicy makes the policy, managed or not, the default. It returns
// ErrManaged while the last reconciled config file claims a default (setting
// fileDefaultKey); once the file claims none, the UI chooses.
func (c *Catalog) SetDefaultPolicy(ctx context.Context, id string) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		p, err := getPolicy(ctx, tx, id)
		if err != nil {
			return err
		}
		claimed, err := fileDefault(ctx, tx)
		if err != nil {
			return err
		}
		if claimed != "" {
			return c.managed()
		}
		if p.Default {
			return nil
		}
		return setDefault(ctx, tx, id)
	})
	if err != nil {
		return fmt.Errorf("set default policy: %w", err)
	}
	return nil
}

// fileDefaultKey is the settings key holding the default policy id claimed by
// the last reconciled config file, "" when it claims none.
const fileDefaultKey = "catalog.file_default"

func fileDefault(ctx context.Context, tx *sql.Tx) (string, error) {
	var v []byte
	err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, fileDefaultKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read file default: %w", err)
	}
	return string(v), nil
}

func setFileDefault(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`, fileDefaultKey, []byte(id)); err != nil {
		return fmt.Errorf("store file default: %w", err)
	}
	return nil
}

// checkPolicy applies the config rules against the stored targets, plus a
// required, unused name.
func checkPolicy(ctx context.Context, tx *sql.Tx, p Policy) error {
	ids, err := queryStrings(ctx, tx, `SELECT id FROM targets`)
	if err != nil {
		return fmt.Errorf("read target ids: %w", err)
	}
	known := make(map[string]bool, len(ids))
	for _, id := range ids {
		known[id] = true
	}
	var errs []error
	if p.Name == "" {
		errs = append(errs, errors.New("name: required"))
	}
	errs = append(errs, config.ValidatePolicy(configPolicy(p), known)...)
	if len(errs) > 0 {
		return invalid(errs...)
	}
	return nameFree(ctx, tx, policyNameTaken, "name", p.Name, p.ID)
}

func configPolicy(p Policy) config.Policy {
	return config.Policy{ID: p.ID, Name: p.Name, Schedule: p.Schedule, Targets: p.TargetIDs,
		Retention: config.Retention{KeepLast: p.Retention.KeepLast, KeepDaily: p.Retention.KeepDaily,
			KeepWeekly: p.Retention.KeepWeekly, KeepMonthly: p.Retention.KeepMonthly}}
}

func scanPolicy(s scanner) (Policy, error) {
	var p Policy
	r := &p.Retention
	if err := s.Scan(&p.ID, &p.Name, &p.Schedule, &r.KeepLast, &r.KeepDaily, &r.KeepWeekly, &r.KeepMonthly,
		&p.Default, &p.Managed, &p.ConfigRemoved); err != nil {
		return Policy{}, fmt.Errorf("scan policy: %w", err)
	}
	return p, nil
}

func getPolicy(ctx context.Context, q querier, id string) (Policy, error) {
	p, err := scanPolicy(q.QueryRowContext(ctx, `SELECT `+policyColumns+` FROM policies WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Policy{}, ErrNotFound
	}
	if err != nil {
		return Policy{}, err
	}
	if p.TargetIDs, err = queryStrings(ctx, q,
		`SELECT target_id FROM policy_targets WHERE policy_id = ? ORDER BY position`, id); err != nil {
		return Policy{}, fmt.Errorf("read policy targets: %w", err)
	}
	return p, nil
}

func listPolicies(ctx context.Context, q querier) ([]Policy, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+policyColumns+` FROM policies ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("query policies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Policy
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query policies: %w", err)
	}
	for i := range out {
		if out[i].TargetIDs, err = queryStrings(ctx, q,
			`SELECT target_id FROM policy_targets WHERE policy_id = ? ORDER BY position`, out[i].ID); err != nil {
			return nil, fmt.Errorf("read policy targets: %w", err)
		}
	}
	return out, nil
}

// policyRefs returns "default" when the policy is the default plus
// "<agent name>/<job>" for each job assigned to it.
func policyRefs(ctx context.Context, q querier, id string) ([]string, error) {
	refs, err := queryStrings(ctx, q,
		`SELECT a.name || '/' || jp.job FROM job_policies jp JOIN agents a ON a.id = jp.agent_id
		 WHERE jp.policy_id = ?
		 UNION ALL
		 SELECT 'default' FROM policies WHERE id = ? AND is_default = 1`, id, id)
	if err != nil {
		return nil, fmt.Errorf("find policy references: %w", err)
	}
	return sortedRefs(refs), nil
}

// insertPolicy stores p (never as the default) and makes it the default when
// there is none.
func (c *Catalog) insertPolicy(ctx context.Context, tx *sql.Tx, p Policy, managed bool) error {
	now := millis(c.now())
	r := p.Retention
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO policies (id, name, schedule, keep_last, keep_daily, keep_weekly, keep_monthly,
		   is_default, managed, config_removed, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, 0, ?, ?)`,
		p.ID, p.Name, p.Schedule, r.KeepLast, r.KeepDaily, r.KeepWeekly, r.KeepMonthly, boolInt(managed), now, now); err != nil {
		return fmt.Errorf("insert policy: %w", err)
	}
	if err := writePolicyTargets(ctx, tx, p); err != nil {
		return err
	}
	if managed {
		return nil // Reconcile applies the file's default itself.
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE policies SET is_default = 1
		 WHERE id = ? AND NOT EXISTS (SELECT 1 FROM policies WHERE is_default = 1)`, p.ID); err != nil {
		return fmt.Errorf("set first default: %w", err)
	}
	return nil
}

// updatePolicy overwrites p.ID except its default flag, clears
// config_removed and replaces its targets.
func updatePolicy(ctx context.Context, tx *sql.Tx, p Policy, managed bool, now int64) error {
	r := p.Retention
	if _, err := tx.ExecContext(ctx,
		`UPDATE policies SET name = ?, schedule = ?, keep_last = ?, keep_daily = ?, keep_weekly = ?,
		   keep_monthly = ?, managed = ?, config_removed = 0, updated_at = ?
		 WHERE id = ?`,
		p.Name, p.Schedule, r.KeepLast, r.KeepDaily, r.KeepWeekly, r.KeepMonthly, boolInt(managed), now, p.ID); err != nil {
		return fmt.Errorf("update policy row: %w", err)
	}
	return writePolicyTargets(ctx, tx, p)
}

func writePolicyTargets(ctx context.Context, tx *sql.Tx, p Policy) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM policy_targets WHERE policy_id = ?`, p.ID); err != nil {
		return fmt.Errorf("clear policy targets: %w", err)
	}
	for i, t := range p.TargetIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO policy_targets (policy_id, target_id, position) VALUES (?, ?, ?)`, p.ID, t, i); err != nil {
			return fmt.Errorf("insert policy target: %w", err)
		}
	}
	return nil
}

// setDefault moves the default flag to id. The old default is cleared first
// so the single-default index never sees two.
func setDefault(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE policies SET is_default = 0 WHERE is_default = 1 AND id <> ?`, id); err != nil {
		return fmt.Errorf("clear default: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE policies SET is_default = 1 WHERE id = ? AND is_default = 0`, id); err != nil {
		return fmt.Errorf("set default: %w", err)
	}
	return nil
}
