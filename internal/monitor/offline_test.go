package monitor

import (
	"fmt"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/notify"
)

func TestOfflineThenOnline(t *testing.T) {
	f := newFixture(t, at(10, 0))
	agent := f.agent("web")
	f.online.connect(agent, at(10, 0))
	f.seen(agent, at(10, 0))
	f.checkAt(at(10, 0))
	f.online.disconnect(agent)
	f.seen(agent, at(10, 2)) // the last heartbeat before the stream died

	steps := []struct {
		at     time.Time
		do     func()
		kind   notify.Kind // "": nothing is emitted
		dedupe string
		since  time.Time
	}{
		{at: at(10, 5)},
		{at: at(10, 7)}, // exactly five minutes
		{at: at(10, 7).Add(time.Second), kind: notify.KindAgentOffline,
			dedupe: fmt.Sprintf("offline:%s:%d", agent, at(10, 2).Unix()), since: at(10, 2)},
		{at: at(10, 8)},
		{at: at(11, 0)},
		{at: at(11, 30), do: func() { f.online.connect(agent, at(11, 29)) }, kind: notify.KindAgentOnline,
			dedupe: fmt.Sprintf("online:%s:%d", agent, at(11, 29).Unix()), since: at(10, 2)},
		{at: at(11, 31)},
		{at: at(12, 0)},
	}
	for _, st := range steps {
		if st.do != nil {
			st.do()
		}
		f.checkAt(st.at)
		notes := f.rec.take()
		if st.kind == "" {
			if len(notes) != 0 {
				t.Errorf("at %s: notifications = %+v, want none", st.at.Format("15:04:05"), notes)
			}
			continue
		}
		if len(notes) != 1 {
			t.Fatalf("at %s: notifications = %+v, want one %s", st.at.Format("15:04:05"), notes, st.kind)
		}
		ev := notes[0].Event
		if ev.Kind != st.kind || notes[0].Dedupe != st.dedupe || ev.AgentID != agent || ev.AgentName != "web" ||
			!ev.At.Equal(st.at) || ev.Since == nil || !ev.Since.Equal(st.since) || ev.Job != "" {
			t.Errorf("at %s: notification = %+v (dedupe %q), want %s since %s with dedupe %q",
				st.at.Format("15:04:05"), ev, notes[0].Dedupe, st.kind, st.since.Format("15:04"), st.dedupe)
		}
	}
}

// TestNeverConnectedAgent: an agent that never connected is offline from
// its enrollment, or from the hub start when that is later.
func TestNeverConnectedAgent(t *testing.T) {
	f := newFixture(t, at(9, 0))
	f.clk.set(at(10, 0))
	agent := f.agent("web") // enrolled at 10:00, after the hub start
	f.checkAt(at(10, 5))
	f.checkAt(at(10, 5).Add(time.Second))
	notes := f.rec.take()
	if len(notes) != 1 || notes[0].Event.Kind != notify.KindAgentOffline || notes[0].Event.AgentID != agent ||
		!notes[0].Event.Since.Equal(at(10, 0)) {
		t.Errorf("notifications = %+v, want one agent_offline since 10:00", notes)
	}
}

func TestRevokedAgentIgnored(t *testing.T) {
	f, agent := nightly(t)
	f.seen(agent, at(1, 0))
	f.online.disconnect(agent)
	f.checkAt(at(1, 10)) // offline and alerted
	if notes := f.rec.take(); len(notes) != 1 || notes[0].Event.Kind != notify.KindAgentOffline {
		t.Fatalf("notifications = %+v, want one agent_offline", notes)
	}
	if err := f.enr.Revoke(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{at(1, 20), at(3, 30), at(4, 0)} {
		f.checkAt(now)
	}
	// A revoked agent's lingering stream does not bring it back online.
	f.online.connect(agent, at(4, 0))
	f.checkAt(at(4, 10))
	wantQuiet(t, f, agent)
	if n := f.count("job_watch"); n != 0 {
		t.Errorf("%d job_watch rows, want none", n)
	}
	if n := f.count("agent_watch"); n != 0 {
		t.Errorf("%d agent_watch rows, want none", n)
	}
}

// TestOfflineAlertRetried: an offline alert that cannot be queued is
// retried on the next check with the same dedupe key.
func TestOfflineAlertRetried(t *testing.T) {
	f := newFixture(t, at(10, 0))
	agent := f.agent("web")
	f.rec.setFail(fmt.Errorf("disk full"))
	f.clk.set(at(10, 6))
	if err := f.m.Check(t.Context()); err == nil {
		t.Fatal("Check = nil, want the alert's error")
	}
	f.rec.setFail(nil)
	f.checkAt(at(10, 7))
	notes := f.rec.take()
	want := fmt.Sprintf("offline:%s:%d", agent, at(10, 0).Unix())
	if len(notes) != 1 || notes[0].Dedupe != want {
		t.Errorf("notifications = %+v, want one with dedupe %q", notes, want)
	}
	f.checkAt(at(10, 8))
	if notes := f.rec.take(); len(notes) != 0 {
		t.Errorf("notifications = %+v, want none", notes)
	}
}
