package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/noixdev/hortix/internal/agentpb"
)

// Job is a discovered job with its policy assignment. Inventory is the job as
// the agent last reported it, problems included. PolicyID is nil when
// the job uses the default policy. Jobs that left their agent's inventory are
// listed too, with LastSeen frozen and Present false; Present is true for the
// jobs of the agent's latest inventory (see hub.Inventory). AgentTimezone is
// the zone the agent last reported for its schedules ("" while unknown) and
// AgentRevoked tells whether the agent is revoked.
type Job struct {
	AgentID         uuid.UUID
	AgentName, Name string
	AgentTimezone   string
	AgentRevoked    bool
	PolicyID        *string
	Inventory       *agentpb.InventoryJob
	FirstSeen       time.Time
	LastSeen        time.Time
	Present         bool
}

// EffectivePolicy returns the policy that applies to the job, as Effective
// resolves it for the agent: its assigned policy, else the default policy.
// ps is the full policy list (ListPolicies). viaDefault is true when the job
// has no assignment and the default applies; ok is false when no policy
// applies.
func (j Job) EffectivePolicy(ps []Policy) (p Policy, viaDefault, ok bool) {
	for _, cand := range ps {
		if j.PolicyID != nil && cand.ID == *j.PolicyID {
			return cand, false, true
		}
		if j.PolicyID == nil && cand.Default {
			return cand, true, true
		}
	}
	return Policy{}, false, false
}

// PolicyApplies reports whether a policy applies to the job: its
// assignment (the foreign key keeps the assigned policy in existence) or
// the default. Without one the agent refuses to run or restore the job.
func (c *Catalog) PolicyApplies(ctx context.Context, j Job) (bool, error) {
	ps, err := c.ListPolicies(ctx)
	if err != nil {
		return false, fmt.Errorf("list policies: %w", err)
	}
	_, _, ok := j.EffectivePolicy(ps)
	return ok, nil
}

// jobSelect applies the present rule of hub.Inventory: a job is present when
// its last_seen equals its agent's orphans.updated_at.
const jobSelect = `SELECT j.agent_id, a.name, a.timezone, a.revoked_at IS NOT NULL, j.name, jp.policy_id,
	j.inventory_json, j.problems_json, j.first_seen, j.last_seen,
	COALESCE(o.updated_at = j.last_seen, 0)
	FROM jobs j
	JOIN agents a ON a.id = j.agent_id
	LEFT JOIN orphans o ON o.agent_id = j.agent_id
	LEFT JOIN job_policies jp ON jp.agent_id = j.agent_id AND jp.job = j.name`

// ListJobs returns every job ordered by agent name and job name.
func (c *Catalog) ListJobs(ctx context.Context) ([]Job, error) {
	rows, err := c.db.QueryContext(ctx, jobSelect+` ORDER BY a.name, j.agent_id, j.name`)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("list jobs: %w", err)
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	return out, nil
}

// GetJob returns one job; ErrNotFound if the agent has no such job.
func (c *Catalog) GetJob(ctx context.Context, agentID uuid.UUID, name string) (Job, error) {
	j, err := scanJob(c.db.QueryRowContext(ctx, jobSelect+` WHERE j.agent_id = ? AND j.name = ?`, agentID.String(), name))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("get job: %w", err)
	}
	return j, nil
}

// AssignPolicy assigns policyID to the job; nil returns the job to the
// default policy. An unknown job or policy is ErrNotFound.
func (c *Catalog) AssignPolicy(ctx context.Context, agentID uuid.UUID, job string, policyID *string) error {
	agent := agentID.String()
	err := c.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE agent_id = ? AND name = ?`, agent, job).
			Scan(&n); err != nil {
			return fmt.Errorf("find job: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		if policyID == nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM job_policies WHERE agent_id = ? AND job = ?`, agent, job); err != nil {
				return fmt.Errorf("delete assignment: %w", err)
			}
			return nil
		}
		if _, err := getPolicy(ctx, tx, *policyID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO job_policies (agent_id, job, policy_id) VALUES (?, ?, ?)
			 ON CONFLICT (agent_id, job) DO UPDATE SET policy_id = excluded.policy_id`, agent, job, *policyID); err != nil {
			return fmt.Errorf("store assignment: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("assign policy: %w", err)
	}
	return nil
}

func scanJob(s scanner) (Job, error) {
	var (
		j                   Job
		agentID, invJSON    string
		problemsJSON        string
		policy              sql.NullString
		firstSeen, lastSeen int64
	)
	if err := s.Scan(&agentID, &j.AgentName, &j.AgentTimezone, &j.AgentRevoked, &j.Name, &policy, &invJSON, &problemsJSON, &firstSeen, &lastSeen, &j.Present); err != nil {
		return Job{}, fmt.Errorf("scan job: %w", err)
	}
	id, err := uuid.Parse(agentID)
	if err != nil {
		return Job{}, fmt.Errorf("parse agent id: %w", err)
	}
	j.AgentID = id
	if policy.Valid {
		j.PolicyID = &policy.String
	}
	j.Inventory = &agentpb.InventoryJob{}
	if err := protojson.Unmarshal([]byte(invJSON), j.Inventory); err != nil {
		return Job{}, fmt.Errorf("decode stored job: %w", err)
	}
	if j.Inventory.Problems, err = decodeProblems(problemsJSON); err != nil {
		return Job{}, err
	}
	j.FirstSeen, j.LastSeen = fromMillis(firstSeen), fromMillis(lastSeen)
	return j, nil
}

// decodeProblems reads a JSON array of protojson problems, as hub.Inventory
// stores them.
func decodeProblems(raw string) ([]*agentpb.Problem, error) {
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, fmt.Errorf("decode stored problems: %w", err)
	}
	var out []*agentpb.Problem
	for _, item := range items {
		p := &agentpb.Problem{}
		if err := protojson.Unmarshal(item, p); err != nil {
			return nil, fmt.Errorf("decode stored problem: %w", err)
		}
		out = append(out, p)
	}
	return out, nil
}

// presentJob is a job of its agent's latest inventory.
type presentJob struct {
	agentID, agentName string
	inv                *agentpb.InventoryJob
}

// presentJobs returns the present jobs (see hub.Inventory: jobs.last_seen
// equals the agent's orphans.updated_at) of one agent, or of every agent when
// agentID is "". A revoked agent has no present jobs: it never runs one
// again, and its last inventory must not pin the credentials it used.
func presentJobs(ctx context.Context, q querier, agentID string) ([]presentJob, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT a.id, a.name, j.inventory_json FROM jobs j
		 JOIN orphans o ON o.agent_id = j.agent_id AND o.updated_at = j.last_seen
		 JOIN agents a ON a.id = j.agent_id AND a.revoked_at IS NULL
		 WHERE ? = '' OR j.agent_id = ?`, agentID, agentID)
	if err != nil {
		return nil, fmt.Errorf("read present jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []presentJob
	for rows.Next() {
		var pj presentJob
		var raw string
		if err := rows.Scan(&pj.agentID, &pj.agentName, &raw); err != nil {
			return nil, fmt.Errorf("scan present job: %w", err)
		}
		pj.inv = &agentpb.InventoryJob{}
		if err := protojson.Unmarshal([]byte(raw), pj.inv); err != nil {
			return nil, fmt.Errorf("decode stored job: %w", err)
		}
		out = append(out, pj)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read present jobs: %w", err)
	}
	return out, nil
}

// Orphans returns the label problems of the agent's latest inventory that
// belong to no job. An agent without an inventory has none.
func (c *Catalog) Orphans(ctx context.Context, agentID uuid.UUID) ([]*agentpb.Problem, error) {
	var raw string
	err := c.db.QueryRowContext(ctx, `SELECT problems_json FROM orphans WHERE agent_id = ?`, agentID.String()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get orphans: %w", err)
	}
	ps, err := decodeProblems(raw)
	if err != nil {
		return nil, fmt.Errorf("get orphans: %w", err)
	}
	return ps, nil
}
