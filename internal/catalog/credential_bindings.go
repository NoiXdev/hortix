package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/google/uuid"
)

// CredentialUse is one (agent, job) pair of a credential: a present job that
// names it, an admin's release of it, or both.
type CredentialUse struct {
	AgentID uuid.UUID
	Agent   string // the agent's name
	Job     string
	// Allowed tells that an admin released the credential to this job;
	// only then does the hub send it to the agent.
	Allowed bool
	// Present tells that the job is in the agent's latest inventory and one
	// of its members names the credential.
	Present bool
}

// AllowCredential releases credential id to job of agentID: the hub then
// sends it to that agent for that job while the job names it. Allowing an
// existing release does nothing. ErrNotFound for an unknown credential or an
// unknown or revoked agent; ErrInvalid for an empty job.
func (c *Catalog) AllowCredential(ctx context.Context, id string, agentID uuid.UUID, job string) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if job == "" {
			return invalid(errors.New("job: must not be empty"))
		}
		if _, err := getCredential(ctx, tx, id); err != nil {
			return err
		}
		if err := activeAgent(ctx, tx, agentID.String()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO credential_bindings (credential_id, agent_id, job, created_at) VALUES (?, ?, ?, ?)`,
			id, agentID.String(), job, millis(c.now())); err != nil {
			return fmt.Errorf("insert binding: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("allow credential: %w", err)
	}
	return nil
}

// DisallowCredential withdraws the release of credential id to job of
// agentID; ErrNotFound if there is none.
func (c *Catalog) DisallowCredential(ctx context.Context, id string, agentID uuid.UUID, job string) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`DELETE FROM credential_bindings WHERE credential_id = ? AND agent_id = ? AND job = ?`,
			id, agentID.String(), job)
		if err != nil {
			return fmt.Errorf("delete binding: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("delete binding: %w", err)
		} else if n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("disallow credential: %w", err)
	}
	return nil
}

// CredentialUses returns, per credential id, its uses by active agents: the
// present jobs that name it and the releases an admin made, sorted by agent
// name, agent id and job. Revoked agents are left out.
func (c *Catalog) CredentialUses(ctx context.Context) (map[string][]CredentialUse, error) {
	type key struct {
		id, agent, job string
	}
	uses := map[key]*CredentialUse{}
	get := func(k key, name string) (*CredentialUse, error) {
		if u, ok := uses[k]; ok {
			return u, nil
		}
		aid, err := uuid.Parse(k.agent)
		if err != nil {
			return nil, fmt.Errorf("parse agent id: %w", err)
		}
		u := &CredentialUse{AgentID: aid, Agent: name, Job: k.job}
		uses[k] = u
		return u, nil
	}
	err := c.tx(ctx, func(tx *sql.Tx) error {
		jobs, err := presentJobs(ctx, tx, "")
		if err != nil {
			return err
		}
		for _, j := range jobs {
			for _, m := range j.inv.GetMembers() {
				if m.GetCredential() == "" {
					continue
				}
				u, err := get(key{m.GetCredential(), j.agentID, j.inv.GetName()}, j.agentName)
				if err != nil {
					return err
				}
				u.Present = true
			}
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT b.credential_id, b.agent_id, a.name, b.job FROM credential_bindings b
			 JOIN agents a ON a.id = b.agent_id AND a.revoked_at IS NULL`)
		if err != nil {
			return fmt.Errorf("read bindings: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var k key
			var name string
			if err := rows.Scan(&k.id, &k.agent, &name, &k.job); err != nil {
				return fmt.Errorf("scan binding: %w", err)
			}
			u, err := get(k, name)
			if err != nil {
				return err
			}
			u.Allowed = true
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("list credential uses: %w", err)
	}
	out := map[string][]CredentialUse{}
	for k, u := range uses {
		out[k.id] = append(out[k.id], *u)
	}
	for _, us := range out {
		sort.Slice(us, func(i, j int) bool {
			a, b := us[i], us[j]
			if a.Agent != b.Agent {
				return a.Agent < b.Agent
			}
			if a.AgentID != b.AgentID {
				return a.AgentID.String() < b.AgentID.String()
			}
			return a.Job < b.Job
		})
	}
	return out, nil
}

// allowedJobs returns, per credential id, the jobs of agentID it is released
// to.
func allowedJobs(ctx context.Context, q querier, agentID string) (map[string]map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT credential_id, job FROM credential_bindings WHERE agent_id = ?`, agentID)
	if err != nil {
		return nil, fmt.Errorf("read bindings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var id, job string
		if err := rows.Scan(&id, &job); err != nil {
			return nil, fmt.Errorf("scan binding: %w", err)
		}
		if out[id] == nil {
			out[id] = map[string]bool{}
		}
		out[id][job] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read bindings: %w", err)
	}
	return out, nil
}

// activeAgent fails with ErrNotFound unless agentID is an enrolled agent that
// is not revoked.
func activeAgent(ctx context.Context, q querier, agentID string) error {
	var n int
	if err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM agents WHERE id = ? AND revoked_at IS NULL`, agentID).Scan(&n); err != nil {
		return fmt.Errorf("read agent: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
