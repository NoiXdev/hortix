package notify

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/runs"
)

// queued is one outbox row with its decoded event.
type queued struct {
	Key   string
	Event Event
}

// queued returns the outbox rows in insertion order.
func (f *fixture) queued() []queued {
	f.t.Helper()
	rs, err := f.db.Query(`SELECT dedupe_key, event_json FROM notify_outbox ORDER BY rowid`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = rs.Close() }()
	var out []queued
	for rs.Next() {
		var q queued
		var raw string
		if err := rs.Scan(&q.Key, &raw); err != nil {
			f.t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(raw), &q.Event); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, q)
	}
	if err := rs.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// alertFixture is a fixture with one channel that takes every event, routed
// by the default policy, and an agent "web-1" with the jobs app and db.
func alertFixture(t *testing.T) (*fixture, uuid.UUID) {
	t.Helper()
	f := newFixture(t)
	ch := f.emailChannel("mail")
	f.policy("p", true, ch.ID)
	return f, f.agent("web-1", "app", "db")
}

func TestFailureAlertsAreDeduplicated(t *testing.T) {
	type step struct {
		after  time.Duration // the clock advances by it before the step
		job    string        // "" is app
		status runs.Status
		want   Kind // "" means no notification
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"a job that keeps failing alerts once, reminds after 24 h and recovers once", []step{
			{status: runs.StatusOK},
			{status: runs.StatusFailed, want: KindRunFailed},
			{after: time.Hour, status: runs.StatusFailed},
			{after: 25 * time.Hour, status: runs.StatusFailed, want: KindRunFailed},
			{after: time.Hour, status: runs.StatusOK, want: KindRunRecovered},
		}},
		{"the reminder is due 23 h (24 h less the slack) after the last alert, not before", []step{
			{status: runs.StatusFailed, want: KindRunFailed},
			{after: 22*time.Hour + 59*time.Minute, status: runs.StatusFailed},
			{after: time.Minute, status: runs.StatusFailed, want: KindRunFailed},
			{after: 22 * time.Hour, status: runs.StatusFailed},
			{after: time.Hour, status: runs.StatusFailed, want: KindRunFailed},
		}},
		{"a daily failure that lands a little early still reminds", []step{
			{status: runs.StatusFailed, want: KindRunFailed},
			{after: 23*time.Hour + 59*time.Minute + 30*time.Second, status: runs.StatusFailed, want: KindRunFailed},
			{after: 23*time.Hour + 59*time.Minute + 30*time.Second, status: runs.StatusFailed, want: KindRunFailed},
		}},
		{"partial counts as failing", []step{
			{status: runs.StatusOK},
			{status: runs.StatusPartial, want: KindRunFailed},
			{after: time.Hour, status: runs.StatusFailed},
			{after: time.Hour, status: runs.StatusPartial},
			{after: time.Hour, status: runs.StatusOK, want: KindRunRecovered},
		}},
		{"missed then failed gives one run_missed only", []step{
			{status: runs.StatusMissed, want: KindRunMissed},
			{after: time.Hour, status: runs.StatusFailed},
			{after: time.Hour, status: runs.StatusMissed},
			{after: time.Hour, status: runs.StatusOK, want: KindRunRecovered},
		}},
		{"a job that keeps missing is reminded after 24 h", []step{
			{status: runs.StatusMissed, want: KindRunMissed},
			{after: time.Hour, status: runs.StatusMissed},
			{after: 23 * time.Hour, status: runs.StatusMissed, want: KindRunMissed},
			{after: time.Hour, status: runs.StatusMissed},
		}},
		{"skipped_busy changes nothing", []step{
			{status: runs.StatusSkippedBusy},
			{status: runs.StatusFailed, want: KindRunFailed},
			{after: 25 * time.Hour, status: runs.StatusSkippedBusy},
			{after: time.Hour, status: runs.StatusOK, want: KindRunRecovered},
			{after: time.Hour, status: runs.StatusSkippedBusy},
		}},
		{"a healthy job is quiet", []step{
			{status: runs.StatusOK},
			{after: time.Hour, status: runs.StatusOK},
		}},
		{"a recovered job alerts on its next failure", []step{
			{status: runs.StatusFailed, want: KindRunFailed},
			{after: time.Minute, status: runs.StatusOK, want: KindRunRecovered},
			{after: time.Minute, status: runs.StatusFailed, want: KindRunFailed},
		}},
		{"jobs are judged apart", []step{
			{status: runs.StatusFailed, want: KindRunFailed},
			{job: "db", status: runs.StatusFailed, want: KindRunFailed},
			{status: runs.StatusOK, want: KindRunRecovered},
			{after: time.Hour, job: "db", status: runs.StatusFailed},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, agent := alertFixture(t)
			failingSince := map[string]time.Time{}
			for i, st := range tt.steps {
				f.clk.advance(st.after)
				job := st.job
				if job == "" {
					job = "app"
				}
				before := len(f.queued())
				runID := uuid.NewString()
				ev := Event{RunID: runID, Error: "boom"}
				if err := f.svc.JobOutcome(t.Context(), runs.JobKey{AgentID: agent, Job: job}, st.status, ev); err != nil {
					t.Fatalf("step %d: JobOutcome = %v", i, err)
				}
				got := f.queued()[before:]
				if st.want == "" {
					if len(got) != 0 {
						t.Fatalf("step %d (%s %s): notified %+v, want nothing", i, job, st.status, got)
					}
					continue
				}
				if len(got) != 1 {
					t.Fatalf("step %d (%s %s): %d notifications, want one %s", i, job, st.status, len(got), st.want)
				}
				q := got[0]
				e := q.Event
				if e.Kind != st.want || q.Key != "run:"+runID || e.RunID != runID || e.Status != string(st.status) ||
					e.AgentID != agent || e.AgentName != "web-1" || e.Job != job || !e.At.Equal(f.clk.Now()) {
					t.Fatalf("step %d: queued %s %+v, want %s for run %s (%s/%s %s)", i, q.Key, e, st.want, runID, agent, job, st.status)
				}
				// A reminder and a recovery say since when the job fails.
				since, failing := failingSince[job]
				switch {
				case failing && (e.Since == nil || !e.Since.Equal(since)):
					t.Errorf("step %d: Since = %v, want %v", i, e.Since, since)
				case !failing && e.Since != nil:
					t.Errorf("step %d: Since = %v on the first alert", i, e.Since)
				}
				if st.want == KindRunRecovered {
					delete(failingSince, job)
				} else if !failing {
					failingSince[job] = f.clk.Now()
				}
			}
		})
	}
}

func TestRunFinished(t *testing.T) {
	f, agent := alertFixture(t)
	finished := t0.Add(-time.Minute)
	long := strings.Repeat("x", 400) + "\xff"
	ing := runs.Ingested{
		New:   true,
		Run:   runs.Run{ID: uuid.New(), AgentID: agent, Job: "app", Status: runs.StatusFailed, StartedAt: t0.Add(-time.Hour), FinishedAt: &finished},
		Error: long,
	}

	// A result that is not new is the agent resending it: nothing happens.
	old := ing
	old.New = false
	f.svc.RunFinished(t.Context(), old)
	if got := f.queued(); len(got) != 0 {
		t.Fatalf("queued %+v for a result that is not new", got)
	}

	f.svc.RunFinished(t.Context(), ing)
	got := f.queued()
	if len(got) != 1 {
		t.Fatalf("queued %+v, want one run_failed", got)
	}
	e := got[0].Event
	if e.Kind != KindRunFailed || got[0].Key != "run:"+ing.Run.ID.String() || e.RunID != ing.Run.ID.String() ||
		e.Status != "failed" || e.AgentID != agent || e.AgentName != "web-1" || e.Job != "app" || !e.At.Equal(finished) {
		t.Fatalf("queued %s %+v", got[0].Key, e)
	}
	if !utf8.ValidString(e.Error) || utf8.RuneCountInString(e.Error) != maxErrorLen || !strings.HasPrefix(e.Error, "xxx") {
		t.Errorf("error = %q, want the run's error cut to %d characters", e.Error, maxErrorLen)
	}
	if logged := f.logs.String(); logged != "" {
		t.Errorf("unexpected log:\n%s", logged)
	}
}

// flakyCatalog fails GetJob while fail is set.
type flakyCatalog struct {
	Catalog
	fail bool
}

func (c *flakyCatalog) GetJob(ctx context.Context, agentID uuid.UUID, name string) (catalog.Job, error) {
	if c.fail {
		return catalog.Job{}, errBoom
	}
	return c.Catalog.GetJob(ctx, agentID, name)
}

func TestFailedAlertIsRetriedOnTheNextRun(t *testing.T) {
	f, agent := alertFixture(t)
	flaky := &flakyCatalog{Catalog: f.cat, fail: true}
	f.svc.Catalog = flaky
	run := func(st runs.Status) runs.Ingested {
		return runs.Ingested{New: true, Run: runs.Run{ID: uuid.New(), AgentID: agent, Job: "app", Status: st}}
	}

	// The alert cannot be queued: it is logged, never returned, and the job
	// is not marked as alerted.
	first := run(runs.StatusFailed)
	f.svc.RunFinished(t.Context(), first)
	if got := f.queued(); len(got) != 0 {
		t.Fatalf("queued %+v while the catalog fails", got)
	}
	logged := f.logs.String()
	if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, first.Run.ID.String()) || !strings.Contains(logged, "boom") {
		t.Errorf("no warning naming the run and the error:\n%s", logged)
	}

	flaky.fail = false
	f.clk.advance(time.Hour)
	next := run(runs.StatusFailed)
	f.svc.RunFinished(t.Context(), next)
	got := f.queued()
	if len(got) != 1 || got[0].Event.Kind != KindRunFailed || got[0].Key != "run:"+next.Run.ID.String() {
		t.Fatalf("queued %+v, want run_failed for the next run", got)
	}
}

func TestJobOutcomeNeedsARunID(t *testing.T) {
	f, agent := alertFixture(t)
	key := runs.JobKey{AgentID: agent, Job: "app"}
	if err := f.svc.JobOutcome(t.Context(), key, runs.StatusFailed, Event{}); err == nil {
		t.Fatal("JobOutcome(failed) without a run id: want an error")
	}
	if got := f.queued(); len(got) != 0 {
		t.Fatalf("queued %+v", got)
	}
	// The job was not marked as alerted: its next failure alerts.
	if err := f.svc.JobOutcome(t.Context(), key, runs.StatusFailed, Event{RunID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if got := f.queued(); len(got) != 1 || got[0].Key != "run:r1" {
		t.Fatalf("queued %+v, want run:r1", got)
	}
}

// TestLateResultsDoNotAlert ingests results through the runs service: a
// result that arrives after a newer one of its job changes nothing.
func TestLateResultsDoNotAlert(t *testing.T) {
	type report struct {
		started time.Duration // after t0
		status  agentpb.Status
		missed  bool // record a missed run at started instead, without alerting
		want    Kind
	}
	tests := []struct {
		name    string
		reports []report
	}{
		{"an older failure after a newer ok", []report{
			{started: 2 * time.Hour, status: agentpb.Status_STATUS_OK},
			{started: time.Hour, status: agentpb.Status_STATUS_FAILED},
		}},
		{"an older ok after a newer failure", []report{
			{started: 2 * time.Hour, status: agentpb.Status_STATUS_FAILED, want: KindRunFailed},
			{started: time.Hour, status: agentpb.Status_STATUS_OK},
			{started: 3 * time.Hour, status: agentpb.Status_STATUS_OK, want: KindRunRecovered},
		}},
		{"a newer skipped_busy run does not hide the failure it overlapped", []report{
			{started: 2 * time.Hour, status: agentpb.Status_STATUS_SKIPPED_BUSY},
			{started: time.Hour, status: agentpb.Status_STATUS_FAILED, want: KindRunFailed},
		}},
		{"a newer skipped_busy run does not hide the recovery it overlapped", []report{
			{started: 0, status: agentpb.Status_STATUS_FAILED, want: KindRunFailed},
			{started: 3 * time.Hour, status: agentpb.Status_STATUS_SKIPPED_BUSY},
			{started: 2 * time.Hour, status: agentpb.Status_STATUS_OK, want: KindRunRecovered},
		}},
		{"a late result of a slot recorded as missed still alerts", []report{
			{started: time.Hour, missed: true},
			{started: time.Hour, status: agentpb.Status_STATUS_FAILED, want: KindRunFailed},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, agent := alertFixture(t)
			rs := &runs.Service{DB: f.db, Now: f.clk.Now}
			for i, r := range tt.reports {
				before := len(f.queued())
				at := t0.Add(r.started)
				if r.missed {
					// The id sorts first: an id tie-break would rank it newest.
					if _, err := f.db.Exec(`INSERT INTO runs (id, agent_id, job, "trigger", status, started_at, finished_at, received_at)
						VALUES ('00000000-0000-0000-0000-000000000000', ?, 'app', 'schedule', 'missed', ?, ?, ?)`,
						agent.String(), at.UnixMilli(), at.UnixMilli(), at.UnixMilli()); err != nil {
						t.Fatal(err)
					}
					continue
				}
				ing, err := rs.RunResult(t.Context(), agent, &agentpb.RunResult{RunId: uuid.NewString(), Job: "app",
					Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, Status: r.status,
					StartedAt: timestamppb.New(at), FinishedAt: timestamppb.New(at.Add(time.Minute))})
				if err != nil {
					t.Fatal(err)
				}
				f.svc.RunFinished(t.Context(), ing)
				got := f.queued()[before:]
				switch {
				case r.want == "" && len(got) != 0:
					t.Fatalf("report %d: queued %+v, want nothing", i, got)
				case r.want != "" && (len(got) != 1 || got[0].Event.Kind != r.want):
					t.Fatalf("report %d: queued %+v, want one %s", i, got, r.want)
				}
			}
		})
	}
}

// TestAlertAndStateAreOneWrite: when the job's state cannot be stored, the
// alert is not queued either, so the next run alerts exactly once.
func TestAlertAndStateAreOneWrite(t *testing.T) {
	f, agent := alertFixture(t)
	key := runs.JobKey{AgentID: agent, Job: "app"}
	if _, err := f.db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON job_alerts BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.JobOutcome(t.Context(), key, runs.StatusFailed, Event{RunID: "r1"}); err == nil {
		t.Fatal("JobOutcome = nil, want the state write's error")
	}
	if got := f.queued(); len(got) != 0 {
		t.Fatalf("queued %+v although the state was not stored", got)
	}
	if _, err := f.db.Exec(`DROP TRIGGER refuse`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"r2", "r3"} {
		if err := f.svc.JobOutcome(t.Context(), key, runs.StatusFailed, Event{RunID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.queued(); len(got) != 1 || got[0].Key != "run:r2" {
		t.Fatalf("queued %+v, want run:r2 only", got)
	}
}
