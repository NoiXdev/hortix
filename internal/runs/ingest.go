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

// RunResult stores a finished run: it inserts the run, or completes the
// agent's running run. Every other delivery returns nil without storing
// anything, so the hub still acknowledges it and the agent stops resending:
//
//   - the run is already final (a duplicate delivery from the outbox);
//   - the run id belongs to another agent (logged: only a forged id can
//     collide);
//   - the run id is not a UUID (logged).
//
// An unspecified status is stored as failed and an unspecified trigger as
// schedule, both with a warning.
func (s *Service) RunResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RunResult) error {
	id, ok := s.runID(ctx, agentID, m.GetRunId())
	if !ok {
		return nil
	}
	raw, err := proto.Marshal(m)
	if err != nil {
		return fmt.Errorf("marshal run result %s: %w", id, err)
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
		return fmt.Errorf("upsert run result %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count stored run result %s: %w", id, err)
	}
	if n == 0 {
		return s.checkOwner(ctx, agentID, id)
	}
	return nil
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
