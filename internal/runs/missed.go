package runs

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// missedNamespace is the UUIDv5 namespace of missed run ids.
var missedNamespace = uuid.MustParse("6f0c1f3e-2b8a-5d4e-9a7c-3e1d0b5f8a21")

// missedID is the id of the missed run of key's slot at expected: a UUIDv5
// of "<agent-id>/<job>/<expected unix>", so a slot has one id however often
// it is recorded.
func missedID(key JobKey, expected time.Time) uuid.UUID {
	return uuid.NewSHA1(missedNamespace, fmt.Appendf(nil, "%s/%s/%d", key.AgentID, key.Job, expected.Unix()))
}

// RecordMissed stores the scheduled run of key at expected that never
// started: status missed, trigger schedule, started and finished at
// expected, no result. Recording a slot again stores nothing and returns
// the run recorded first.
func (s *Service) RecordMissed(ctx context.Context, key JobKey, expected time.Time) (Run, error) {
	id := missedID(key, expected).String()
	at := expected.UTC().UnixMilli()
	if _, err := s.DB.ExecContext(ctx,
		`INSERT OR IGNORE INTO runs (id, agent_id, job, "trigger", status, started_at, finished_at, received_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, key.AgentID.String(), key.Job, TriggerSchedule, StatusMissed, at, at, s.now().UnixMilli()); err != nil {
		return Run{}, fmt.Errorf("record missed run of %s/%s: %w", key.AgentID, key.Job, err)
	}
	r, err := scanRun(s.DB.QueryRowContext(ctx, selectRun+` FROM runs WHERE id = ?`, id))
	if err != nil {
		return Run{}, fmt.Errorf("read missed run of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return r, nil
}

// StartedBetween reports whether a run of key that the agent reported, of
// any status (running and skipped_busy included, missed runs not), started
// in [from, to].
func (s *Service) StartedBetween(ctx context.Context, key JobKey, from, to time.Time) (bool, error) {
	var found bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM runs
		WHERE agent_id = ? AND job = ? AND status <> ? AND started_at BETWEEN ? AND ?)`,
		key.AgentID.String(), key.Job, StatusMissed, from.UTC().UnixMilli(), to.UTC().UnixMilli()).Scan(&found); err != nil {
		return false, fmt.Errorf("look for runs of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return found, nil
}
