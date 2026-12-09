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
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
)

// RunStarted records a running run unless the run is already known: a start
// that arrives after its result, or twice, changes nothing. A run id that is
// not a UUID is logged and dropped. Neither is an error, so the stream lives
// on.
func (s *Service) RunStarted(ctx context.Context, agentID uuid.UUID, m *agentpb.RunStarted) error {
	id, ok := s.runID(ctx, agentID, m.GetRunId())
	if !ok {
		return nil
	}
	now := s.now()
	if _, err := s.DB.ExecContext(ctx,
		`INSERT INTO runs (id, agent_id, job, "trigger", status, started_at, received_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO NOTHING`,
		id, agentID.String(), m.GetJob(), s.trigger(ctx, agentID, id, m.GetTrigger()), StatusRunning,
		millis(m.GetStartedAt(), now), now.UnixMilli()); err != nil {
		return fmt.Errorf("insert run start: %w", err)
	}
	return nil
}

// Ingested is what RunResult did with a result. New is true only when the
// call stored the run's final status for the first time; then Run is the
// stored run, Previous the job's newest final run that started before it
// (nil for none), Superseded whether a run of the job that comes after it
// and tells its health is already stored (a result that arrived late; see
// supersededQuery), and Error the error the agent reported. Otherwise
// every other field is zero.
type Ingested struct {
	New        bool
	Run        Run
	Previous   *Run
	Superseded bool
	Error      string
}

// RunResult stores a finished run: it inserts the run, or completes the
// agent's running run, and reports it as New. Every other delivery returns
// a zero Ingested and a nil error without storing anything, so the hub
// still acknowledges it and the agent stops resending:
//
//   - the run is already final (a duplicate delivery from the outbox);
//   - the run id belongs to another agent (logged: only a forged id can
//     collide);
//   - the run id is not a UUID (logged).
//
// An unspecified status is stored as failed and an unspecified trigger as
// schedule, both with a warning.
func (s *Service) RunResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RunResult) (Ingested, error) {
	id, ok := s.runID(ctx, agentID, m.GetRunId())
	if !ok {
		return Ingested{}, nil
	}
	raw, err := proto.Marshal(m)
	if err != nil {
		return Ingested{}, fmt.Errorf("marshal run result %s: %w", id, err)
	}
	now := s.now()
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO runs (id, agent_id, job, "trigger", status, started_at, finished_at, archive_name, size_bytes, result_pb, received_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
			job = excluded.job, "trigger" = excluded."trigger", status = excluded.status,
			started_at = excluded.started_at, finished_at = excluded.finished_at,
			archive_name = excluded.archive_name, size_bytes = excluded.size_bytes,
			result_pb = excluded.result_pb, received_at = excluded.received_at
		 WHERE runs.status = ? AND runs.agent_id = excluded.agent_id`,
		id, agentID.String(), m.GetJob(), s.trigger(ctx, agentID, id, m.GetTrigger()), s.status(ctx, agentID, id, m.GetStatus()),
		millis(m.GetStartedAt(), now), millis(m.GetFinishedAt(), now), m.GetArchiveName(), m.GetSizeBytes(), raw, now.UnixMilli(),
		StatusRunning)
	if err != nil {
		return Ingested{}, fmt.Errorf("upsert run result %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Ingested{}, fmt.Errorf("count stored run result %s: %w", id, err)
	}
	if n == 0 {
		return Ingested{}, s.checkOwner(ctx, agentID, id)
	}
	return s.ingested(ctx, id, m.GetError()), nil
}

// supersededQuery reports whether a run of the job that tells its health
// (ok, partial, failed or missed: not running, and not skipped_busy, which
// only says that another run overlapped) comes after run ?3, which started
// at ?4 and is missed when ?5 is true. At an equal start a real run comes
// after a missed one, so the late result of a slot recorded as missed still
// counts; between two of a kind the lower id comes after, as in List.
const supersededQuery = `SELECT EXISTS (SELECT 1 FROM runs
	WHERE agent_id = ?1 AND job = ?2 AND id <> ?3
	  AND status IN ('ok', 'partial', 'failed', 'missed')
	  AND (started_at > ?4 OR (started_at = ?4 AND (
		(status <> 'missed' AND ?5) OR ((status = 'missed') = ?5 AND id < ?3)))))`

// lookupTimeout bounds the reads after a result is stored. They are
// detached from the stream's cancellation: the result is stored, and an
// ended stream must not cost the run its alert. Drain ends them.
const lookupTimeout = 10 * time.Second

// ingested reports the run id that was just stored. The result is stored
// and the agent gets its ack whatever happens here, so a failed read is
// logged, not returned: without the run itself the result is reported
// as not New; without the previous run or the newer-run check it is New
// with what could be read.
func (s *Service) ingested(ctx context.Context, id, errText string) Ingested {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lookupTimeout)
	defer cancel()
	if s.Drain != nil {
		stop := context.AfterFunc(s.Drain, cancel)
		defer stop()
		if s.Drain.Err() != nil {
			cancel()
		}
	}
	run, err := scanRun(s.DB.QueryRowContext(ctx, selectRun+` FROM runs WHERE id = ?`, id))
	if err != nil {
		s.lookupFailed(ctx, id, "read the stored run", err)
		return Ingested{}
	}
	ing := Ingested{New: true, Run: run, Error: errText}
	// "Before" mirrors List's order: started_at descending, then missed
	// last, then id.
	prev, err := scanRun(s.DB.QueryRowContext(ctx, selectRun+` FROM runs
		WHERE agent_id = ?1 AND job = ?2 AND status <> ?3 AND id <> ?4
		  AND (started_at < ?5 OR (started_at = ?5 AND (
			(status = 'missed') > ?6 OR ((status = 'missed') = ?6 AND id > ?4))))
		ORDER BY started_at DESC, status = 'missed', id LIMIT 1`,
		run.AgentID.String(), run.Job, StatusRunning, id, run.StartedAt.UnixMilli(), run.Status == StatusMissed))
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		s.lookupFailed(ctx, id, "read the previous run", err)
	default:
		ing.Previous = &prev
	}
	err = s.DB.QueryRowContext(ctx, supersededQuery,
		run.AgentID.String(), run.Job, id, run.StartedAt.UnixMilli(), run.Status == StatusMissed).Scan(&ing.Superseded)
	if err != nil {
		s.lookupFailed(ctx, id, "look for a newer run", err)
	}
	return ing
}

func (s *Service) lookupFailed(ctx context.Context, id, what string, err error) {
	s.log().LogAttrs(ctx, slog.LevelWarn, "run result stored, but "+what+" failed",
		slog.String("run_id", id), slog.Any("error", err))
}

// checkOwner warns when a result was not stored because its run belongs to
// another agent. A duplicate of the agent's own final run is not logged.
func (s *Service) checkOwner(ctx context.Context, agentID uuid.UUID, id string) error {
	var owner string
	err := s.DB.QueryRowContext(ctx, `SELECT agent_id FROM runs WHERE id = ?`, id).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look up run owner %s: %w", id, err)
	}
	if owner != agentID.String() {
		s.log().LogAttrs(ctx, slog.LevelWarn, "run result ignored: the run id belongs to another agent",
			slog.String("agent_id", agentID.String()), slog.String("run_id", id))
	}
	return nil
}

// runID returns the canonical form of a reported run id; false means it is
// not a UUID and the message is dropped with a warning.
func (s *Service) runID(ctx context.Context, agentID uuid.UUID, raw string) (string, bool) {
	u, err := uuid.Parse(raw)
	if err != nil {
		s.log().LogAttrs(ctx, slog.LevelWarn, "run report ignored: the run id is not a UUID",
			slog.String("agent_id", agentID.String()), slog.String("run_id", raw))
		return "", false
	}
	return u.String(), true
}

func (s *Service) trigger(ctx context.Context, agentID uuid.UUID, id string, t agentpb.Trigger) Trigger {
	switch t {
	case agentpb.Trigger_TRIGGER_SCHEDULE:
		return TriggerSchedule
	case agentpb.Trigger_TRIGGER_MANUAL:
		return TriggerManual
	}
	s.log().LogAttrs(ctx, slog.LevelWarn, "run trigger unspecified, stored as schedule",
		slog.String("agent_id", agentID.String()), slog.String("run_id", id), slog.String("trigger", t.String()))
	return TriggerSchedule
}

func (s *Service) status(ctx context.Context, agentID uuid.UUID, id string, st agentpb.Status) Status {
	switch st {
	case agentpb.Status_STATUS_OK:
		return StatusOK
	case agentpb.Status_STATUS_PARTIAL:
		return StatusPartial
	case agentpb.Status_STATUS_FAILED:
		return StatusFailed
	case agentpb.Status_STATUS_SKIPPED_BUSY:
		return StatusSkippedBusy
	}
	s.log().LogAttrs(ctx, slog.LevelWarn, "run status unspecified, stored as failed",
		slog.String("agent_id", agentID.String()), slog.String("run_id", id), slog.String("status", st.String()))
	return StatusFailed
}

// millis is ts in unix milliseconds, or fallback's when ts is unset or
// invalid.
func millis(ts *timestamppb.Timestamp, fallback time.Time) int64 {
	if ts.CheckValid() != nil {
		return fallback.UnixMilli()
	}
	return ts.AsTime().UnixMilli()
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}
