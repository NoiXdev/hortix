// Package runs stores the runs agents report over their streams and asks
// agents to run a job now.
package runs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

// Status is the stored state of a run.
type Status string

// Run states. Every state but StatusRunning is final. StatusMissed is a
// scheduled run that never started; the hub records it, never an agent.
const (
	StatusRunning     Status = "running"
	StatusOK          Status = "ok"
	StatusPartial     Status = "partial"
	StatusFailed      Status = "failed"
	StatusSkippedBusy Status = "skipped_busy"
	StatusMissed      Status = "missed"
)

// Trigger is what started a run.
type Trigger string

// Run triggers.
const (
	TriggerSchedule Trigger = "schedule"
	TriggerManual   Trigger = "manual"
)

// ErrNotFound means there is no run with the id.
var ErrNotFound = errors.New("run not found")

// List page sizes.
const (
	defaultLimit = 50
	maxLimit     = 500
)

// Service stores runs. Instants are unix milliseconds UTC. Log (nil
// discards) receives the warnings about results that are acknowledged but
// not stored as sent.
type Service struct {
	DB  *sql.DB
	Now func() time.Time
	Log *slog.Logger
	// Drain, when set, ends the reads after a stored result, which outlive
	// the stream: the hub cancels it when its shutdown budget runs out.
	Drain context.Context
}

// Run is one stored run. FinishedAt is nil while the run is running.
type Run struct {
	ID          uuid.UUID
	AgentID     uuid.UUID
	Job         string
	Trigger     Trigger
	Status      Status
	StartedAt   time.Time
	FinishedAt  *time.Time
	ArchiveName string
	SizeBytes   int64
	ReceivedAt  time.Time
}

// JobKey names a job of an agent.
type JobKey struct {
	AgentID uuid.UUID
	Job     string
}

// Filter selects runs for List. Zero fields do not filter. Limit defaults to
// 50 and is capped at 500; Before is exclusive.
//
// BeforeID makes Before a keyset cursor: with both set, List returns the runs
// after the run (Before, BeforeID) in List's order, so runs sharing a
// millisecond are neither skipped nor repeated across pages. BeforeID is
// ignored without Before.
type Filter struct {
	AgentID  *uuid.UUID
	Job      string
	Limit    int
	Before   time.Time
	BeforeID uuid.UUID
}

// selectRun lists the columns scanRun reads, in its order.
const selectRun = `SELECT id, agent_id, job, "trigger", status, started_at, finished_at, archive_name, size_bytes, received_at`

// List returns the runs matching f, newest first: started_at descending;
// at an equal start a reported run before the hub's missed run of that
// slot, then by id.
func (s *Service) List(ctx context.Context, f Filter) ([]Run, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	var agent, before, beforeID any
	if f.AgentID != nil {
		agent = f.AgentID.String()
	}
	if !f.Before.IsZero() {
		before = f.Before.UTC().UnixMilli()
		if f.BeforeID != uuid.Nil {
			beforeID = f.BeforeID.String()
		}
	}
	// The cursor condition mirrors the order: started_at DESC, then missed
	// last, then id. The cursor run's own status places it in a tie; an
	// unknown cursor run counts as not missed.
	rows, err := s.DB.QueryContext(ctx, selectRun+` FROM runs
		WHERE (?1 IS NULL OR agent_id = ?1) AND (?2 = '' OR job = ?2)
		  AND (?3 IS NULL OR started_at < ?3 OR (?5 IS NOT NULL AND started_at = ?3 AND (
			(status = 'missed') > COALESCE((SELECT status = 'missed' FROM runs WHERE id = ?5), 0)
			OR ((status = 'missed') = COALESCE((SELECT status = 'missed' FROM runs WHERE id = ?5), 0) AND id > ?5))))
		ORDER BY started_at DESC, status = 'missed', id LIMIT ?4`, agent, f.Job, before, limit, beforeID)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	return out, nil
}

// Get returns the run and, once it finished, its full result (nil while it
// is running). An unknown id is ErrNotFound.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Run, *agentpb.RunResult, error) {
	var raw []byte
	r, err := scanRun(s.DB.QueryRowContext(ctx, selectRun+`, result_pb FROM runs WHERE id = ?`, id.String()), &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, nil, ErrNotFound
	}
	if err != nil {
		return Run{}, nil, err
	}
	if raw == nil {
		return r, nil, nil
	}
	res := &agentpb.RunResult{}
	if err := proto.Unmarshal(raw, res); err != nil {
		return Run{}, nil, fmt.Errorf("decode run result %s: %w", id, err)
	}
	return r, res, nil
}

// lastPerJobQuery picks the newest final run of every job, else its running
// run, in List's order.
const lastPerJobQuery = selectRun + ` FROM (
	SELECT *, ROW_NUMBER() OVER (
		PARTITION BY agent_id, job ORDER BY status = 'running', started_at DESC, status = 'missed', id
	) AS pick FROM runs
) WHERE pick = 1`

// lastSuccessQuery picks, per job, the finish of its newest run (by start)
// that uploaded an archive: status ok or partial. SQLite takes the bare
// finished_at column from the row that holds the MAX.
const lastSuccessQuery = `SELECT agent_id, job, finished_at, MAX(started_at) FROM runs
	WHERE status IN ('ok', 'partial') GROUP BY agent_id, job`

// LastSuccessPerJob returns, keyed by agent and job, when the newest
// successful run (status ok or partial) of every job finished. Jobs without
// one have no entry.
func (s *Service) LastSuccessPerJob(ctx context.Context) (map[JobKey]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, lastSuccessQuery)
	if err != nil {
		return nil, fmt.Errorf("list last successes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[JobKey]time.Time{}
	for rows.Next() {
		var agent, job string
		var finished sql.NullInt64
		var started int64
		if err := rows.Scan(&agent, &job, &finished, &started); err != nil {
			return nil, fmt.Errorf("scan last success: %w", err)
		}
		id, err := uuid.Parse(agent)
		if err != nil {
			return nil, fmt.Errorf("scan last success agent id: %w", err)
		}
		at := started // a final run always has finished_at; be safe
		if finished.Valid {
			at = finished.Int64
		}
		out[JobKey{AgentID: id, Job: job}] = fromMillis(at)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list last successes: %w", err)
	}
	return out, nil
}

// LastPerJob returns the newest final run of every job, keyed by agent and
// job. A running run stands in only for a job without a final run.
func (s *Service) LastPerJob(ctx context.Context) (map[JobKey]Run, error) {
	rows, err := s.DB.QueryContext(ctx, lastPerJobQuery)
	if err != nil {
		return nil, fmt.Errorf("list last runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[JobKey]Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out[JobKey{AgentID: r.AgentID, Job: r.Job}] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list last runs: %w", err)
	}
	return out, nil
}

type scanner interface {
	Scan(dest ...any) error
}

// scanRun reads the columns of selectRun, then extra.
func scanRun(sc scanner, extra ...any) (Run, error) {
	var (
		r                   Run
		id, agent           string
		trigger, status     string
		startedAt, received int64
		finishedAt          sql.NullInt64
	)
	dest := append([]any{&id, &agent, &r.Job, &trigger, &status, &startedAt, &finishedAt, &r.ArchiveName, &r.SizeBytes, &received}, extra...)
	if err := sc.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Run{}, err
		}
		return Run{}, fmt.Errorf("scan run: %w", err)
	}
	var err error
	if r.ID, err = uuid.Parse(id); err != nil {
		return Run{}, fmt.Errorf("scan run id: %w", err)
	}
	if r.AgentID, err = uuid.Parse(agent); err != nil {
		return Run{}, fmt.Errorf("scan run %s agent id: %w", id, err)
	}
	r.Trigger, r.Status = Trigger(trigger), Status(status)
	r.StartedAt, r.ReceivedAt = fromMillis(startedAt), fromMillis(received)
	if finishedAt.Valid {
		t := fromMillis(finishedAt.Int64)
		r.FinishedAt = &t
	}
	return r, nil
}

func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

type pusher interface {
	Push(agentID uuid.UUID, m *agentpb.HubMessage) error
}

// RunNow asks the agent to run job now and returns the request id it sent.
// The caller checks that the job exists. The push errors come back
// unchanged: hubrpc.ErrAgentOffline means the request was not sent,
// hubrpc.ErrPushTimeout that its delivery is unknown.
func RunNow(reg pusher, agentID uuid.UUID, job string) (string, error) {
	id := uuid.NewString()
	err := reg.Push(agentID, &agentpb.HubMessage{Body: &agentpb.HubMessage_RunJob{RunJob: &agentpb.RunJob{Job: job, RequestId: id}}})
	if err != nil {
		return "", err
	}
	return id, nil
}
