package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/noixdev/hortix/internal/runs"
)

// failureReminder is how long a job that keeps failing stays quiet after an
// alert before it is alerted again.
const failureReminder = 24 * time.Hour

// jobAlert is a job's row in job_alerts; a zero value is a job that is not
// failing.
type jobAlert struct {
	failingSince, lastAlertAt time.Time
}

func (a jobAlert) failing() bool { return !a.failingSince.IsZero() }

// RunFinished alerts on a newly stored final run (see JobOutcome). A result
// that is not New, the agent resending it, does nothing. A failure is logged
// and not returned: alerting must never fail run ingestion.
func (s *Service) RunFinished(ctx context.Context, ing runs.Ingested) {
	if !ing.New {
		return
	}
	r := ing.Run
	ev := Event{RunID: r.ID.String(), Error: ing.Error}
	if r.FinishedAt != nil {
		ev.At = *r.FinishedAt
	}
	if err := s.JobOutcome(ctx, runs.JobKey{AgentID: r.AgentID, Job: r.Job}, r.Status, ev); err != nil {
		s.log().LogAttrs(ctx, slog.LevelWarn, "alert on a finished run",
			slog.String("agent_id", r.AgentID.String()), slog.String("job", r.Job),
			slog.String("run_id", ev.RunID), slog.String("error", err.Error()))
	}
}

// JobOutcome updates the job's alert state with the final status of one of
// its runs and emits what the change calls for, with the dedupe key
// "run:<ev.RunID>":
//
//   - failed, partial or missed: run_failed (run_missed for missed) when the
//     job is not failing yet, or as a reminder when its last alert is at
//     least 24 h old; else nothing;
//   - ok: run_recovered when the job is failing; it is then not failing;
//   - any other status changes nothing.
//
// ev carries the run: RunID (required to alert), Error, At (zero: now) and,
// for a missed run, ExpectedAt. JobOutcome sets Kind, AgentID, Job and
// Status; Since is when the job started failing, on reminders and on
// recovery. The agent name and the channels come from the job's catalog
// entry. The state changes only after the event is queued, so an event that
// cannot be queued is retried on the job's next run.
func (s *Service) JobOutcome(ctx context.Context, key runs.JobKey, status runs.Status, ev Event) error {
	failing := failingStatus(status)
	if !failing && status != runs.StatusOK {
		return nil
	}
	s.alertMu.Lock()
	defer s.alertMu.Unlock()
	state, err := s.jobAlert(ctx, key)
	if err != nil {
		return err
	}
	now := s.Now()
	if failing && state.failing() && now.Sub(state.lastAlertAt) < failureReminder {
		return nil
	}
	if !failing && !state.failing() {
		return nil
	}
	if ev.RunID == "" {
		return fmt.Errorf("job outcome of %s/%s: empty run id", key.AgentID, key.Job)
	}
	ev.Kind = KindRunFailed
	switch {
	case status == runs.StatusMissed:
		ev.Kind = KindRunMissed
	case !failing:
		ev.Kind = KindRunRecovered
	}
	ev.AgentID, ev.Job, ev.Status = key.AgentID, key.Job, string(status)
	ev.Error = cleanError(ev.Error, Secrets{})
	if ev.At.IsZero() {
		ev.At = now
	}
	ev.Since = nil
	if state.failing() {
		since := state.failingSince
		ev.Since = &since
	}
	if err := s.Emit(ctx, ev, "run:"+ev.RunID); err != nil {
		return err
	}
	next := jobAlert{}
	if failing {
		next = jobAlert{failingSince: now, lastAlertAt: now}
		if state.failing() {
			next.failingSince = state.failingSince
		}
	}
	return s.setJobAlert(ctx, key, next)
}

// failingStatus reports whether a run with status st means the job fails.
func failingStatus(st runs.Status) bool {
	return st == runs.StatusFailed || st == runs.StatusPartial || st == runs.StatusMissed
}

func (s *Service) jobAlert(ctx context.Context, key runs.JobKey) (jobAlert, error) {
	var since, last sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT failing_since, last_alert_at FROM job_alerts WHERE agent_id = ? AND job = ?`,
		key.AgentID.String(), key.Job).Scan(&since, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return jobAlert{}, nil
	}
	if err != nil {
		return jobAlert{}, fmt.Errorf("read alert state of %s/%s: %w", key.AgentID, key.Job, err)
	}
	var a jobAlert
	if since.Valid {
		a.failingSince = time.UnixMilli(since.Int64).UTC()
	}
	if last.Valid {
		a.lastAlertAt = time.UnixMilli(last.Int64).UTC()
	}
	return a, nil
}

func (s *Service) setJobAlert(ctx context.Context, key runs.JobKey, a jobAlert) error {
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO job_alerts (agent_id, job, failing_since, last_alert_at)
		VALUES (?, ?, ?, ?) ON CONFLICT (agent_id, job) DO UPDATE SET
			failing_since = excluded.failing_since, last_alert_at = excluded.last_alert_at`,
		key.AgentID.String(), key.Job, nullMillis(a.failingSince), nullMillis(a.lastAlertAt)); err != nil {
		return fmt.Errorf("store alert state of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return nil
}

// nullMillis is t in Unix milliseconds, or NULL when t is zero.
func nullMillis(t time.Time) sql.NullInt64 {
	if t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.UnixMilli(), Valid: true}
}
