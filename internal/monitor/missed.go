package monitor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/schedule"
)

// watch is a job's job_watch row: the slot it waits for and the schedule
// key that slot was computed under.
type watch struct {
	key      string
	expected time.Time
}

// checkJobs applies the missed rule to every job. Jobs that cannot be
// judged (absent, of a revoked agent, without a policy, or without a usable
// zone or schedule) lose their watch row.
func (m *Monitor) checkJobs(ctx context.Context, now time.Time) error {
	jobs, err := m.Catalog.ListJobs(ctx)
	if err != nil {
		return fmt.Errorf("check missed runs: %w", err)
	}
	ps, err := m.Catalog.ListPolicies(ctx)
	if err != nil {
		return fmt.Errorf("check missed runs: %w", err)
	}
	watches, err := m.watches(ctx)
	if err != nil {
		return err
	}
	var errs []error
	watched := map[runs.JobKey]bool{}
	for _, j := range jobs {
		key := runs.JobKey{AgentID: j.AgentID, Job: j.Name}
		p, sched, ok := judged(j, ps)
		if !ok {
			continue
		}
		watched[key] = true
		w, has := watches[key]
		if err := m.checkJob(ctx, now, key, p.ID+"|"+p.Schedule+"|"+j.AgentTimezone, sched, w, has); err != nil {
			errs = append(errs, fmt.Errorf("check missed runs of %s/%s: %w", key.AgentID, key.Job, err))
		}
	}
	for key := range watches {
		if !watched[key] {
			errs = append(errs, m.unwatch(ctx, key))
		}
	}
	return errors.Join(errs...)
}

// judged returns the policy and the parsed schedule of a job the missed
// rule applies to: a present job of a non-revoked agent with an effective
// policy, whose schedule parses in the agent's known zone.
func judged(j catalog.Job, ps []catalog.Policy) (catalog.Policy, schedule.Schedule, bool) {
	if !j.Present || j.AgentRevoked || j.AgentTimezone == "" {
		return catalog.Policy{}, schedule.Schedule{}, false
	}
	p, _, ok := j.EffectivePolicy(ps)
	if !ok {
		return catalog.Policy{}, schedule.Schedule{}, false
	}
	sched, err := schedule.Parse(p.Schedule, j.AgentTimezone)
	if err != nil {
		return catalog.Policy{}, schedule.Schedule{}, false
	}
	return p, sched, true
}

// checkJob applies the missed rule to one job whose schedule key is skey;
// w is its watch row when has is set.
//
//  1. Without a row, or with another key, the job waits for its next slot.
//  2. A slot within its grace is not judged yet.
//  3. Nor is any slot of an agent that is offline or connected for less
//     than onlineGate; the offline alert covers the gap.
//  4. After a gap only the newest overdue slot is judged.
//  5. A slot without a run that started from earlyStart before it to the
//     end of its grace is recorded as missed and alerted.
//  6. The job then waits for the slot after it.
func (m *Monitor) checkJob(ctx context.Context, now time.Time, key runs.JobKey, skey string, sched schedule.Schedule, w watch, has bool) error {
	grace := m.grace()
	if !has || w.key != skey {
		return m.waitAfter(ctx, key, skey, sched, now)
	}
	expected := w.expected
	if now.Before(expected.Add(grace)) {
		return nil
	}
	since, online := m.Online.OnlineSince(key.AgentID)
	if !online || now.Sub(since) < onlineGate {
		return nil
	}
	for {
		next, err := sched.Next(expected)
		if err != nil || next.Add(grace).After(now) {
			break
		}
		expected = next
	}
	started, err := m.Runs.StartedBetween(ctx, key, expected.Add(-earlyStart), expected.Add(grace))
	if err != nil {
		return err
	}
	if !started {
		if err := m.missed(ctx, key, expected); err != nil {
			return err
		}
	}
	return m.waitAfter(ctx, key, skey, sched, expected)
}

// missed records the slot at expected as missed and alerts on it. Both are
// idempotent per slot, so a retry after a failure records and alerts once.
func (m *Monitor) missed(ctx context.Context, key runs.JobKey, expected time.Time) error {
	r, err := m.Runs.RecordMissed(ctx, key, expected)
	if err != nil {
		return err
	}
	if err := m.Notify.JobOutcome(ctx, key, runs.StatusMissed, notify.Event{RunID: r.ID.String(), ExpectedAt: &expected}); err != nil {
		return fmt.Errorf("alert on missed run %s: %w", r.ID, err)
	}
	m.log().LogAttrs(ctx, slog.LevelWarn, "scheduled run missed",
		slog.String("agent_id", key.AgentID.String()), slog.String("job", key.Job),
		slog.Time("expected_at", expected), slog.String("run_id", r.ID.String()))
	return nil
}

// waitAfter makes the job wait for its first slot after t; a schedule that
// never fires again unwatches it.
func (m *Monitor) waitAfter(ctx context.Context, key runs.JobKey, skey string, sched schedule.Schedule, t time.Time) error {
	next, err := sched.Next(t)
	if err != nil {
		return m.unwatch(ctx, key)
	}
	if _, err := m.DB.ExecContext(ctx, `INSERT INTO job_watch (agent_id, job, schedule_key, expected_at)
		VALUES (?, ?, ?, ?) ON CONFLICT (agent_id, job) DO UPDATE SET
			schedule_key = excluded.schedule_key, expected_at = excluded.expected_at`,
		key.AgentID.String(), key.Job, skey, millis(next)); err != nil {
		return fmt.Errorf("store watch of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return nil
}

func (m *Monitor) unwatch(ctx context.Context, key runs.JobKey) error {
	if _, err := m.DB.ExecContext(ctx, `DELETE FROM job_watch WHERE agent_id = ? AND job = ?`,
		key.AgentID.String(), key.Job); err != nil {
		return fmt.Errorf("drop watch of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return nil
}

// watches reads every job_watch row.
func (m *Monitor) watches(ctx context.Context) (map[runs.JobKey]watch, error) {
	rows, err := m.DB.QueryContext(ctx, `SELECT agent_id, job, schedule_key, expected_at FROM job_watch`)
	if err != nil {
		return nil, fmt.Errorf("read job watches: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[runs.JobKey]watch{}
	for rows.Next() {
		var agent, job, skey string
		var expected int64
		if err := rows.Scan(&agent, &job, &skey, &expected); err != nil {
			return nil, fmt.Errorf("read job watches: %w", err)
		}
		id, err := parseAgent(agent)
		if err != nil {
			return nil, fmt.Errorf("read job watches: %w", err)
		}
		out[runs.JobKey{AgentID: id, Job: job}] = watch{key: skey, expected: fromMillis(expected)}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read job watches: %w", err)
	}
	return out, nil
}
