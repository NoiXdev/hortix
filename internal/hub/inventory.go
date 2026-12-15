// Package hub holds the hub's domain services.
package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/labels"
)

// Limits of an inventory. An honest agent stays far below them; they keep a
// compromised agent from growing the hub's job set, and with it the hub-wide
// job reads and alerts, without bound.
const (
	// MaxInventoryJobs is the most jobs one inventory may list.
	MaxInventoryJobs = 500
	// MaxAgentJobs is the most job rows the hub keeps for one agent,
	// present and absent ones together; an inventory that would add rows
	// past it is refused.
	MaxAgentJobs = 4 * MaxInventoryJobs
)

// ErrInventoryRejected means an inventory broke a limit or named an invalid
// job; nothing of it was stored.
var ErrInventoryRejected = errors.New("inventory rejected")

// Inventory stores agent heartbeats and job inventories. Instants are unix
// milliseconds UTC.
//
// A job is "present" when jobs.last_seen equals its agent's orphans.updated_at:
// every inventory writes both with the same instant inside one transaction, so
// the present jobs are exactly those of the agent's latest inventory. Jobs that
// dropped out keep an older last_seen and are absent; they are never deleted.
// An agent without an orphans row has no present jobs. Readers that need the
// agent's current job set must apply this rule.
type Inventory struct {
	DB  *sql.DB
	Now func() time.Time
	// OnChange, if set, runs after an inventory commits that changed the
	// agent's job set or any job's credential references.
	OnChange func(ctx context.Context, agentID uuid.UUID)
}

// Seen records a heartbeat: last_seen_at, and the agent version when given.
func (i *Inventory) Seen(ctx context.Context, agentID uuid.UUID, version string, at time.Time) error {
	if _, err := i.DB.ExecContext(ctx,
		`UPDATE agents SET last_seen_at = ?, version = COALESCE(NULLIF(?, ''), version) WHERE id = ?`,
		at.UTC().UnixMilli(), version, agentID.String()); err != nil {
		return fmt.Errorf("update agent last seen: %w", err)
	}
	return nil
}

// Inventory upserts the agent's jobs and orphans and stores the time zone it
// reported (agents.timezone). A job missing from inv keeps its row with
// last_seen frozen. OnChange fires after commit when the job set
// or a credential reference differs from the previous inventory.
func (i *Inventory) Inventory(ctx context.Context, agentID uuid.UUID, inv *agentpb.Inventory) error {
	changed, err := i.store(ctx, agentID, inv)
	if err != nil {
		return err
	}
	if changed && i.OnChange != nil {
		i.OnChange(ctx, agentID)
	}
	return nil
}

func (i *Inventory) store(ctx context.Context, agentID uuid.UUID, inv *agentpb.Inventory) (bool, error) {
	tx, err := i.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin inventory: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	id, now := agentID.String(), i.Now().UTC().UnixMilli()

	if err := checkInventory(ctx, tx, id, inv); err != nil {
		return false, err
	}
	old, err := presentSignature(ctx, tx, id)
	if err != nil {
		return false, err
	}
	for _, j := range inv.GetJobs() {
		invJSON, probJSON, err := marshalJob(j)
		if err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO jobs (agent_id, name, inventory_json, problems_json, first_seen, last_seen)
			 VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT (agent_id, name) DO UPDATE SET
			   inventory_json = excluded.inventory_json,
			   problems_json  = excluded.problems_json,
			   last_seen      = excluded.last_seen`,
			id, j.GetName(), invJSON, probJSON, now, now); err != nil {
			return false, fmt.Errorf("upsert job: %w", err)
		}
	}
	orphans, err := marshalProblems(inv.GetOrphans())
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agents SET timezone = ? WHERE id = ?`, inv.GetTimezone(), id); err != nil {
		return false, fmt.Errorf("update agent time zone: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO orphans (agent_id, problems_json, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT (agent_id) DO UPDATE SET problems_json = excluded.problems_json, updated_at = excluded.updated_at`,
		id, orphans, now); err != nil {
		return false, fmt.Errorf("upsert orphans: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit inventory: %w", err)
	}
	return old != signature(inv.GetJobs()), nil
}

// checkInventory refuses inv with ErrInventoryRejected when it lists more
// than MaxInventoryJobs jobs, names an invalid job, or would bring the
// agent's job rows past MaxAgentJobs.
func checkInventory(ctx context.Context, tx *sql.Tx, agentID string, inv *agentpb.Inventory) error {
	if n := len(inv.GetJobs()); n > MaxInventoryJobs {
		return fmt.Errorf("%w: %d jobs, at most %d", ErrInventoryRejected, n, MaxInventoryJobs)
	}
	names := map[string]bool{}
	for _, j := range inv.GetJobs() {
		if !labels.ValidJobName(j.GetName()) {
			return fmt.Errorf("%w: invalid job name %q", ErrInventoryRejected, j.GetName())
		}
		names[j.GetName()] = true
	}
	rs, err := tx.QueryContext(ctx, `SELECT name FROM jobs WHERE agent_id = ?`, agentID)
	if err != nil {
		return fmt.Errorf("read job names: %w", err)
	}
	defer func() { _ = rs.Close() }()
	total := 0
	for rs.Next() {
		var n string
		if err := rs.Scan(&n); err != nil {
			return fmt.Errorf("scan job name: %w", err)
		}
		total++
		delete(names, n)
	}
	if err := rs.Err(); err != nil {
		return fmt.Errorf("read job names: %w", err)
	}
	if total+len(names) > MaxAgentJobs {
		return fmt.Errorf("%w: %d stored and %d new jobs, at most %d", ErrInventoryRejected, total, len(names), MaxAgentJobs)
	}
	return nil
}

// presentSignature is the signature of the agent's present jobs (see
// Inventory).
func presentSignature(ctx context.Context, tx *sql.Tx, agentID string) (string, error) {
	rs, err := tx.QueryContext(ctx,
		`SELECT j.inventory_json FROM jobs j
		 JOIN orphans o ON o.agent_id = j.agent_id AND o.updated_at = j.last_seen
		 WHERE j.agent_id = ?`,
		agentID)
	if err != nil {
		return "", fmt.Errorf("read jobs: %w", err)
	}
	defer func() { _ = rs.Close() }()
	var jobs []*agentpb.InventoryJob
	for rs.Next() {
		var raw string
		if err := rs.Scan(&raw); err != nil {
			return "", fmt.Errorf("scan job: %w", err)
		}
		j := &agentpb.InventoryJob{}
		if err := protojson.Unmarshal([]byte(raw), j); err != nil {
			return "", fmt.Errorf("decode stored job: %w", err)
		}
		jobs = append(jobs, j)
	}
	if err := rs.Err(); err != nil {
		return "", fmt.Errorf("read jobs: %w", err)
	}
	return signature(jobs), nil
}

// signature is a canonical form of a job set: sorted job names, each with its
// sorted (service, container, credential) member tuples. It is computed from
// decoded data because protojson output is not byte-stable. A later duplicate
// of a job name wins, as it does in the table.
func signature(jobs []*agentpb.InventoryJob) string {
	byName := map[string][]string{}
	for _, j := range jobs {
		tuples := make([]string, 0, len(j.GetMembers()))
		for _, m := range j.GetMembers() {
			tuples = append(tuples, strings.Join([]string{m.GetService(), m.GetContainer(), m.GetCredential()}, "\x00"))
		}
		sort.Strings(tuples)
		byName[j.GetName()] = tuples
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(n)
		b.WriteString("\x01")
		b.WriteString(strings.Join(byName[n], "\x02"))
		b.WriteString("\x03")
	}
	return b.String()
}

func marshalJob(j *agentpb.InventoryJob) (inventory, problems string, err error) {
	cp := proto.Clone(j).(*agentpb.InventoryJob)
	cp.Problems = nil
	b, err := protojson.Marshal(cp)
	if err != nil {
		return "", "", fmt.Errorf("marshal job: %w", err)
	}
	problems, err = marshalProblems(j.GetProblems())
	if err != nil {
		return "", "", err
	}
	return string(b), problems, nil
}

// marshalProblems encodes ps as a JSON array of protojson objects; an empty
// list is "[]".
func marshalProblems(ps []*agentpb.Problem) (string, error) {
	raw := make([]json.RawMessage, 0, len(ps))
	for _, p := range ps {
		b, err := protojson.Marshal(p)
		if err != nil {
			return "", fmt.Errorf("marshal problem: %w", err)
		}
		raw = append(raw, b)
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return "", fmt.Errorf("marshal problems: %w", err)
	}
	return string(b), nil
}
