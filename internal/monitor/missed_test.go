package monitor

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
)

// nightly sets up an online agent "web" with the job "blog" under a daily
// 03:00 policy, watched from 01:00.
func nightly(t *testing.T) (*fixture, uuid.UUID) {
	f := newFixture(t, at(0, 0))
	agent := f.agent("web", "blog")
	f.online.connect(agent, at(0, 0))
	f.policy("nightly", "0 3 * * *", agent, "blog")
	f.checkAt(at(1, 0))
	if got, ok := f.watched(agent, "blog"); !ok || !got.Equal(at(3, 0)) {
		t.Fatalf("watch = %s, %v; want 03:00", got, ok)
	}
	return f, agent
}

// wantMissed checks that the recorder got exactly one JobOutcome(missed) for
// the one missed run of blog, at slot.
func wantMissed(t *testing.T, f *fixture, agent uuid.UUID, slot time.Time) {
	t.Helper()
	missed := f.missedRuns(agent, "blog")
	if len(missed) != 1 || !missed[0].StartedAt.Equal(slot) {
		t.Fatalf("missed runs = %+v, want one at %s", missed, slot.Format("15:04"))
	}
	r := missed[0]
	if r.Trigger != runs.TriggerSchedule || r.FinishedAt == nil || !r.FinishedAt.Equal(slot) {
		t.Errorf("missed run = %+v, want trigger schedule and finished at the slot", r)
	}
	notes := f.rec.take()
	if len(notes) != 1 {
		t.Fatalf("notifications = %+v, want one JobOutcome", notes)
	}
	n := notes[0]
	if n.Key != (runs.JobKey{AgentID: agent, Job: "blog"}) || n.Status != runs.StatusMissed || n.Dedupe != "" ||
		n.Event.RunID != r.ID.String() || n.Event.ExpectedAt == nil || !n.Event.ExpectedAt.Equal(slot) {
		t.Errorf("notification = %+v, want JobOutcome(missed) of run %s expected at %s", n, r.ID, slot)
	}
}

func wantQuiet(t *testing.T, f *fixture, agent uuid.UUID) {
	t.Helper()
	if missed := f.missedRuns(agent, "blog"); len(missed) != 0 {
		t.Errorf("missed runs = %+v, want none", missed)
	}
	if notes := f.rec.take(); len(notes) != 0 {
		t.Errorf("notifications = %+v, want none", notes)
	}
}

func TestMissedDetected(t *testing.T) {
	f, agent := nightly(t)
	f.checkAt(at(3, 29))
	wantQuiet(t, f, agent)
	f.checkAt(at(3, 30))
	wantMissed(t, f, agent, at(3, 0))
	if got, _ := f.watched(agent, "blog"); !got.Equal(at(3, 0).Add(24 * time.Hour)) {
		t.Errorf("watch after the missed slot = %s, want the next day's slot", got)
	}
	f.checkAt(at(3, 31))
	f.checkAt(at(12, 0))
	if notes := f.rec.take(); len(notes) != 0 {
		t.Errorf("notifications after the missed slot = %+v, want none", notes)
	}
	if n := len(f.missedRuns(agent, "blog")); n != 1 {
		t.Errorf("%d missed runs, want 1", n)
	}
}

func TestRunInWindowIsNotMissed(t *testing.T) {
	tests := []struct {
		name    string
		started time.Time
		status  agentpb.Status
		running bool // the run only started
		missed  bool
	}{
		{name: "early start within the tolerance", started: at(2, 55), status: agentpb.Status_STATUS_OK},
		{name: "on time", started: at(3, 0), status: agentpb.Status_STATUS_FAILED},
		{name: "late but within the grace", started: at(3, 20), status: agentpb.Status_STATUS_OK},
		{name: "at the end of the grace", started: at(3, 30), status: agentpb.Status_STATUS_OK},
		{name: "skipped_busy", started: at(3, 0), status: agentpb.Status_STATUS_SKIPPED_BUSY},
		{name: "still running", started: at(3, 0), running: true},
		{name: "too early", started: at(2, 54), status: agentpb.Status_STATUS_OK, missed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, agent := nightly(t)
			if tt.running {
				if err := f.runs.RunStarted(t.Context(), agent, &agentpb.RunStarted{
					RunId: uuid.NewString(), Job: "blog", Trigger: agentpb.Trigger_TRIGGER_SCHEDULE,
					StartedAt: timestamppb.New(tt.started),
				}); err != nil {
					t.Fatal(err)
				}
			} else {
				f.result(agent, "blog", tt.status, tt.started)
			}
			f.checkAt(at(3, 30))
			f.checkAt(at(3, 31))
			if tt.missed {
				wantMissed(t, f, agent, at(3, 0))
				return
			}
			wantQuiet(t, f, agent)
			if got, _ := f.watched(agent, "blog"); !got.Equal(at(3, 0).Add(24 * time.Hour)) {
				t.Errorf("watch = %s, want the next day's slot", got)
			}
		})
	}
}

func TestScheduleChangeResets(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *fixture, agent uuid.UUID, p catalog.Policy)
		next   time.Time // the slot watched after the change
	}{
		{"schedule", func(f *fixture, _ uuid.UUID, p catalog.Policy) {
			p.Schedule = "0 5 * * *"
			if _, err := f.cat.UpdatePolicy(f.t.Context(), p); err != nil {
				f.t.Fatal(err)
			}
		}, at(5, 0)},
		{"assigned policy", func(f *fixture, agent uuid.UUID, _ catalog.Policy) {
			f.policy("early", "0 5 * * *", agent, "blog")
		}, at(5, 0)},
		{"time zone", func(f *fixture, agent uuid.UUID, _ catalog.Policy) {
			f.report(agent, "Asia/Tokyo", "blog") // UTC+9: 03:00 there is 18:00 UTC
		}, at(18, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, at(0, 0))
			agent := f.agent("web", "blog")
			f.online.connect(agent, at(0, 0))
			p := f.policy("nightly", "0 3 * * *", agent, "blog")
			f.checkAt(at(1, 0))
			tt.change(f, agent, p)
			f.checkAt(at(2, 0))
			if got, ok := f.watched(agent, "blog"); !ok || !got.Equal(tt.next) {
				t.Fatalf("watch after the change = %s, %v; want %s", got, ok, tt.next)
			}
			f.checkAt(at(3, 30)) // the old slot is not judged
			wantQuiet(t, f, agent)
			f.checkAt(tt.next.Add(30 * time.Minute))
			wantMissed(t, f, agent, tt.next)
		})
	}
}

// TestUnwatchedJobs: jobs that cannot be judged lose their watch row and
// are never recorded as missed.
func TestUnwatchedJobs(t *testing.T) {
	tests := []struct {
		name   string
		change func(f *fixture, agent uuid.UUID)
	}{
		{"absent job", func(f *fixture, agent uuid.UUID) { f.report(agent, "UTC") }},
		{"unknown time zone", func(f *fixture, agent uuid.UUID) { f.report(agent, "", "blog") }},
		{"invalid time zone", func(f *fixture, agent uuid.UUID) { f.report(agent, "Mars/Base", "blog") }},
		{"no policy applies", func(f *fixture, agent uuid.UUID) {
			// The first policy became the default; there is none now.
			if _, err := f.db.Exec(`UPDATE policies SET is_default = 0`); err != nil {
				f.t.Fatal(err)
			}
			if err := f.cat.AssignPolicy(f.t.Context(), agent, "blog", nil); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"revoked agent", func(f *fixture, agent uuid.UUID) {
			if err := f.enr.Revoke(f.t.Context(), agent); err != nil {
				f.t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, agent := nightly(t)
			tt.change(f, agent)
			f.checkAt(at(2, 0))
			if _, ok := f.watched(agent, "blog"); ok {
				t.Error("the job keeps its watch row")
			}
			f.checkAt(at(3, 30))
			f.checkAt(at(4, 0))
			wantQuiet(t, f, agent)
		})
	}
}

func TestMonitorJudgesOnlyNewestSlot(t *testing.T) {
	f := newFixture(t, at(0, 0))
	agent := f.agent("web", "blog")
	f.online.connect(agent, at(0, 0))
	f.policy("hourly", "0 * * * *", agent, "blog")
	f.checkAt(at(0, 10))
	if got, _ := f.watched(agent, "blog"); !got.Equal(at(1, 0)) {
		t.Fatalf("watch = %s, want 01:00", got)
	}
	// Ten hours without a check or a run: only 10:00 is judged; 11:00 is
	// still within its grace.
	f.checkAt(at(11, 5))
	wantMissed(t, f, agent, at(10, 0))
	if got, _ := f.watched(agent, "blog"); !got.Equal(at(11, 0)) {
		t.Errorf("watch = %s, want 11:00", got)
	}
}

// TestMissedWaitsForOnlineGate: an offline agent, or one connected for less
// than two minutes, is not judged; its slot is judged once it has been
// connected for two minutes.
func TestMissedWaitsForOnlineGate(t *testing.T) {
	f, agent := nightly(t)
	f.online.disconnect(agent)
	f.checkAt(at(3, 30))
	f.checkAt(at(3, 35))
	f.online.connect(agent, at(3, 35))
	f.checkAt(at(3, 36))
	f.checkAt(at(3, 36).Add(59 * time.Second))
	if missed := f.missedRuns(agent, "blog"); len(missed) != 0 {
		t.Fatalf("missed runs = %+v before the gate", missed)
	}
	f.rec.take() // the offline rule's events are not under test here
	f.checkAt(at(3, 37))
	wantMissed(t, f, agent, at(3, 0))
}

func TestMonitorNoFalseAlarmsAfterHubRestart(t *testing.T) {
	f, agent := nightly(t)
	quiet := f.agent("db", "dump") // stays offline, never connects again
	f.online.connect(quiet, at(0, 0))
	f.seen(agent, at(1, 40))
	f.seen(quiet, at(1, 40))
	f.checkAt(at(1, 40))

	// The hub goes down with every stream at 01:40 and starts at 03:40;
	// the agents ran their 03:00 backups on their own meanwhile.
	f.online.disconnect(agent)
	f.online.disconnect(quiet)
	f.clk.set(at(3, 40))
	f.restart()
	steps := []struct {
		at    time.Time
		do    func()
		alert bool // quiet's agent_offline is due
	}{
		{at: at(3, 40)},
		{at: at(3, 41), do: func() { f.online.connect(agent, at(3, 41)) }},
		{at: at(3, 41).Add(30 * time.Second), do: func() {
			f.result(agent, "blog", agentpb.Status_STATUS_OK, at(3, 0)) // the outbox flushes
		}},
		{at: at(3, 42)},
		{at: at(3, 43)},
		{at: at(3, 44)},
		{at: at(3, 45)},
		{at: at(3, 45).Add(time.Second), alert: true},
		{at: at(3, 50)},
	}
	for _, st := range steps {
		if st.do != nil {
			st.do()
		}
		f.checkAt(st.at)
		notes := f.rec.take()
		if !st.alert {
			if len(notes) != 0 {
				t.Errorf("at %s: notifications = %+v, want none", st.at.Format("15:04:05"), notes)
			}
			continue
		}
		since := at(3, 40) // the hub start, not the last heartbeat
		if len(notes) != 1 || notes[0].Event.Kind != notify.KindAgentOffline || notes[0].Event.AgentID != quiet ||
			notes[0].Event.Since == nil || !notes[0].Event.Since.Equal(since) {
			t.Errorf("at %s: notifications = %+v, want one agent_offline of db since 03:40", st.at.Format("15:04:05"), notes)
		}
	}
	wantQuiet(t, f, agent)
}

// TestMissedAlertRetried: when the alert cannot be queued, the slot stays
// watched and the next check alerts on the same missed run.
func TestMissedAlertRetried(t *testing.T) {
	f, agent := nightly(t)
	f.rec.setFail(errors.New("database is locked"))
	f.clk.set(at(3, 30))
	if err := f.m.Check(t.Context()); err == nil {
		t.Fatal("Check = nil, want the alert's error")
	}
	if got, _ := f.watched(agent, "blog"); !got.Equal(at(3, 0)) {
		t.Errorf("watch after a failed alert = %s, want 03:00 still", got)
	}
	f.rec.setFail(nil)
	f.checkAt(at(3, 31))
	wantMissed(t, f, agent, at(3, 0))
}

func TestReloadedGraceAppliesOnNextCheck(t *testing.T) {
	f, agent := nightly(t)
	grace := 30 * time.Minute
	f.m.GraceFunc = func() time.Duration { return grace }
	f.checkAt(at(3, 20))
	wantQuiet(t, f, agent)
	grace = 10 * time.Minute
	f.checkAt(at(3, 21))
	wantMissed(t, f, agent, at(3, 0))
}
