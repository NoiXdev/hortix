package restores

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/runs"
)

// List page sizes.
const (
	defaultLimit = 20
	maxLimit     = 100
)

// Store keeps the restores in the hub database. Instants are unix
// milliseconds UTC. Now (nil is the system clock) decides the planning
// expiry and stamps the changes.
type Store struct {
	DB  *sql.DB
	Now func() time.Time
}

// selectRestore lists the columns scanRestore reads, in its order.
const selectRestore = `SELECT id, source_agent_id, job, target_id, archive_key, target_agent_id, selection_json,
	state, plan_json, manifest_json, steps_json, error, safety_archive_key, safety_manifest_json, left_stopped,
	created_by, created_at, updated_at, started_at, finished_at FROM restores`

// livePlanning matches a restore that is planning and not expired; ?
// is the expiry cutoff (see cutoff).
const livePlanning = `(state = 'planning' AND created_at > ?)`

// Create stores r. A zero State is planning; zero CreatedAt and UpdatedAt
// are now.
func (s *Store) Create(ctx context.Context, r Restore) error {
	if r.State == "" {
		r.State = StatePlanning
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = s.now()
	}
	if r.UpdatedAt.IsZero() {
		r.UpdatedAt = r.CreatedAt
	}
	sel, err := json.Marshal(r.Selection)
	if err != nil {
		return fmt.Errorf("encode restore selection: %w", err)
	}
	plan, err := encodePlan(r.Plan)
	if err != nil {
		return err
	}
	steps, err := encodeSteps(r.Steps)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO restores (id, source_agent_id, job, target_id, archive_key,
		target_agent_id, selection_json, state, plan_json, manifest_json, steps_json, error, safety_archive_key,
		safety_manifest_json, left_stopped, created_by, created_at, updated_at, started_at, finished_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID.String(), r.SourceAgentID.String(), r.Job, r.TargetID, r.ArchiveKey, r.TargetAgentID.String(), string(sel),
		string(r.State), plan, blob(r.ManifestJSON), steps, r.Error, r.SafetyArchiveKey, blob(r.SafetyManifestJSON),
		r.LeftStopped, r.CreatedBy, r.CreatedAt.UnixMilli(), r.UpdatedAt.UnixMilli(), optMillis(r.StartedAt), optMillis(r.FinishedAt))
	if err != nil {
		return fmt.Errorf("insert restore %s: %w", r.ID, err)
	}
	return nil
}

// Get returns the restore with id; an unknown id is ErrNotFound.
func (s *Store) Get(ctx context.Context, id uuid.UUID) (Restore, error) {
	r, err := s.scan(s.DB.QueryRowContext(ctx, selectRestore+` WHERE id = ?`, id.String()))
	if errors.Is(err, sql.ErrNoRows) {
		return Restore{}, ErrNotFound
	}
	if err != nil {
		return Restore{}, fmt.Errorf("get restore %s: %w", id, err)
	}
	return r, nil
}

// getOwned returns the restore with id that agentID restores; another
// agent's restore is ErrNotFound.
func (s *Store) getOwned(ctx context.Context, id uuid.UUID, agentID uuid.UUID) (Restore, error) {
	r, err := s.scan(s.DB.QueryRowContext(ctx, selectRestore+` WHERE id = ? AND target_agent_id = ?`, id.String(), agentID.String()))
	if errors.Is(err, sql.ErrNoRows) {
		return Restore{}, ErrNotFound
	}
	if err != nil {
		return Restore{}, fmt.Errorf("get restore %s: %w", id, err)
	}
	return r, nil
}

// List returns the restores that started (running, finished, failed or
// interrupted) matching f, newest first.
func (s *Store) List(ctx context.Context, f ListFilter) ([]Restore, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	var agent any
	if f.AgentID != nil {
		agent = f.AgentID.String()
	}
	rows, err := s.DB.QueryContext(ctx, selectRestore+`
		WHERE state IN ('running', 'finished', 'failed', 'interrupted')
		  AND (?1 IS NULL OR target_agent_id = ?1) AND (?2 = '' OR job = ?2)
		ORDER BY created_at DESC, id LIMIT ?3`, agent, f.Job, limit)
	if err != nil {
		return nil, fmt.Errorf("list restores: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Restore
	for rows.Next() {
		r, err := s.scan(rows)
		if err != nil {
			return nil, fmt.Errorf("list restores: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list restores: %w", err)
	}
	return out, nil
}

// Active reports whether a restore of job on agentID is planning (within
// its expiry) or running.
func (s *Store) Active(ctx context.Context, agentID uuid.UUID, job string) (bool, error) {
	var active bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM restores
		WHERE target_agent_id = ? AND job = ? AND (state = 'running' OR `+livePlanning+`))`,
		agentID.String(), job, s.cutoff()).Scan(&active)
	if err != nil {
		return false, fmt.Errorf("look for an active restore of %s/%s: %w", agentID, job, err)
	}
	return active, nil
}

// SafetyManifest returns the manifest of the safety backup stored under
// archiveKey by a restore of key's job on key's agent, the newest if
// several name it. A restore of another agent or job never counts.
func (s *Store) SafetyManifest(ctx context.Context, key runs.JobKey, archiveKey string) ([]byte, bool, error) {
	if archiveKey == "" {
		return nil, false, nil
	}
	var m []byte
	err := s.DB.QueryRowContext(ctx, `SELECT safety_manifest_json FROM restores
		WHERE safety_archive_key = ? AND target_agent_id = ? AND job = ? AND length(safety_manifest_json) > 0
		ORDER BY finished_at DESC, id LIMIT 1`, archiveKey, key.AgentID.String(), key.Job).Scan(&m)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get safety manifest of %s: %w", archiveKey, err)
	}
	return m, true, nil
}

// safetyRecords returns, for the restores of key's job on key's agent, the
// safety archive keys that agent reported with a manifest, each with the
// digest it reported ("" before agents sent digests): the pre-restore
// archives below "<agent-id>/<job>/pre-restore/" the hub has a record of.
func (s *Store) safetyRecords(ctx context.Context, key runs.JobKey) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT safety_archive_key, safety_archive_sha256 FROM restores
		WHERE target_agent_id = ? AND job = ? AND safety_archive_key <> '' AND length(safety_manifest_json) > 0
		ORDER BY finished_at, id`,
		key.AgentID.String(), key.Job)
	if err != nil {
		return nil, fmt.Errorf("list safety archives of %s/%s: %w", key.AgentID, key.Job, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var k, digest string
		if err := rows.Scan(&k, &digest); err != nil {
			return nil, fmt.Errorf("scan safety archive of %s/%s: %w", key.AgentID, key.Job, err)
		}
		out[k] = digest // the newest restore wins
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list safety archives of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return out, nil
}

func (s *Store) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

// cutoff is the created_at (unix ms) a restore planning now must exceed to
// be within its expiry.
func (s *Store) cutoff() int64 {
	return s.now().Add(-planningExpiry).UnixMilli()
}

// expire applies the planning expiry to r as read.
func (s *Store) expire(r *Restore) {
	deadline := r.CreatedAt.Add(planningExpiry)
	if r.State == StatePlanning && !s.now().Before(deadline) {
		r.State, r.Error, r.UpdatedAt = StatePlanFailed, errNoAnswer, deadline
	}
}

type scanner interface {
	Scan(dest ...any) error
}

// scan reads one row of selectRestore and applies the planning expiry.
func (s *Store) scan(sc scanner) (Restore, error) {
	var (
		r                       Restore
		id, source, target, st  string
		sel, steps              string
		plan                    sql.NullString
		created, updated        int64
		started, finished       sql.NullInt64
		manifest, safetyManifst []byte
	)
	err := sc.Scan(&id, &source, &r.Job, &r.TargetID, &r.ArchiveKey, &target, &sel, &st, &plan, &manifest, &steps,
		&r.Error, &r.SafetyArchiveKey, &safetyManifst, &r.LeftStopped, &r.CreatedBy, &created, &updated, &started, &finished)
	if err != nil {
		return Restore{}, err
	}
	for _, p := range []struct {
		dst        *uuid.UUID
		field, raw string
	}{{&r.ID, "restore id", id}, {&r.SourceAgentID, "source agent", source}, {&r.TargetAgentID, "target agent", target}} {
		if *p.dst, err = uuid.Parse(p.raw); err != nil {
			return Restore{}, fmt.Errorf("parse %s %q of restore %s: %w", p.field, p.raw, id, err)
		}
	}
	if err := json.Unmarshal([]byte(sel), &r.Selection); err != nil {
		return Restore{}, fmt.Errorf("decode selection of restore %s: %w", id, err)
	}
	if plan.Valid {
		r.Plan = &Plan{}
		if err := json.Unmarshal([]byte(plan.String), r.Plan); err != nil {
			return Restore{}, fmt.Errorf("decode plan of restore %s: %w", id, err)
		}
	}
	if r.Steps, err = decodeSteps(steps); err != nil {
		return Restore{}, fmt.Errorf("decode steps of restore %s: %w", id, err)
	}
	r.State, r.ManifestJSON, r.SafetyManifestJSON = State(st), manifest, safetyManifst
	r.CreatedAt, r.UpdatedAt = fromMillis(created), fromMillis(updated)
	r.StartedAt, r.FinishedAt = optTime(started), optTime(finished)
	s.expire(&r)
	return r, nil
}

// Bounds of a time that renders as JSON (RFC 3339 needs years 0..9999):
// 0001-01-01T00:00:00Z and 9999-12-31T23:59:59.999Z in unix milliseconds.
const (
	minMillis = -62135596800000
	maxMillis = 253402300799999
)

// fromMillis is ms as a UTC time, clamped to years 1..9999 so a row
// stored before agent times were checked still renders.
func fromMillis(ms int64) time.Time { return time.UnixMilli(min(max(ms, minMillis), maxMillis)).UTC() }

func optTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := fromMillis(v.Int64)
	return &t
}

func optMillis(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

// blob stores an empty byte slice as NULL.
func blob(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
