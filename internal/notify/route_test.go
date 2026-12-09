package notify

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRoute(t *testing.T) {
	f := newFixture(t)
	mailAll := f.emailChannel("mail-all")
	mailFailed := f.emailChannel("mail-failed", "run_failed")
	hookOffline := f.webhookChannel("hook-offline", "en", "agent_offline")
	unrouted := f.webhookChannel("unrouted", "en")
	routed := f.policy("routed", false, mailAll.ID, mailFailed.ID, hookOffline.ID)
	f.policy("fallback", true)

	agent := f.agent("web-1", "app", "db", "plain")
	f.assign(agent, "app", routed.ID)
	f.assign(agent, "db", routed.ID)
	// "plain" has no assignment: the default policy "fallback" applies, and
	// it routes nowhere.

	tests := []struct {
		name string
		ev   Event
		want []string // channel ids, sorted
	}{
		{"job event to the policy's subscribed channels",
			Event{Kind: KindRunFailed, AgentID: agent, Job: "app"}, sorted(mailAll.ID, mailFailed.ID)},
		{"events filter the policy's channels",
			Event{Kind: KindRunRecovered, AgentID: agent, Job: "db"}, []string{mailAll.ID}},
		{"a job on a policy without channels",
			Event{Kind: KindRunFailed, AgentID: agent, Job: "plain"}, nil},
		{"an unknown job",
			Event{Kind: KindRunFailed, AgentID: agent, Job: "ghost"}, nil},
		{"an agent event to every subscribed channel",
			Event{Kind: KindAgentOffline, AgentID: agent, AgentName: "web-1"}, sorted(mailAll.ID, hookOffline.ID, unrouted.ID)},
		{"an agent event no filter lists",
			Event{Kind: KindAgentOnline, AgentID: agent, AgentName: "web-1"}, sorted(mailAll.ID, unrouted.ID)},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(f.rows())
			tt.ev.At = t0
			f.emit(tt.ev, fmt.Sprintf("key-%d", i))
			var got []string
			for _, r := range f.rows()[before:] {
				got = append(got, r.ChannelID)
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("channels = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRouteWithoutEffectivePolicy(t *testing.T) {
	f := newFixture(t)
	ch := f.emailChannel("mail")
	agent := f.agent("web-1", "app")
	// No policy at all, so no default: the job has no effective policy.
	f.emit(Event{Kind: KindRunFailed, At: t0, AgentID: agent, Job: "app"}, "k")
	if rows := f.rows(); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none", rows)
	}
	// The default policy applies to a job without an assignment.
	f.policy("fallback", true, ch.ID)
	f.emit(Event{Kind: KindRunFailed, At: t0, AgentID: agent, Job: "app"}, "k2")
	if rows := f.rows(); len(rows) != 1 || rows[0].ChannelID != ch.ID {
		t.Fatalf("rows = %+v, want one to %s", rows, ch.ID)
	}
}

func TestEmitStoresEvent(t *testing.T) {
	f := newFixture(t)
	ch := f.emailChannel("mail")
	f.policy("p", true, ch.ID)
	agent := f.agent("web-1", "app")
	expected := t0.Add(-time.Hour)
	ev := Event{Kind: KindRunMissed, At: t0, AgentID: agent, Job: "app", RunID: "r1", Status: "missed",
		ExpectedAt: &expected}
	f.emit(ev, "run:r1")
	rows := f.rows()
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	r := rows[0]
	if r.Status != "pending" || r.Attempts != 0 || !r.NextAttemptAt.Equal(t0) || r.SentAt != nil || r.DedupeKey != "run:r1" {
		t.Fatalf("row = %+v", r)
	}
	var raw string
	if err := f.db.QueryRow(`SELECT event_json FROM notify_outbox`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got Event
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	// The job's agent name is filled in from the catalog.
	ev.AgentName = "web-1"
	if got.Kind != ev.Kind || !got.At.Equal(ev.At) || got.AgentID != ev.AgentID || got.AgentName != ev.AgentName ||
		got.Job != ev.Job || got.RunID != ev.RunID || got.Status != ev.Status || got.ExpectedAt == nil ||
		!got.ExpectedAt.Equal(expected) || got.Since != nil {
		t.Fatalf("stored event = %+v, want %+v", got, ev)
	}
}

func TestEmitDedupes(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("a")
	f.webhookChannel("b", "de")
	agent := f.agent("web-1")
	ev := Event{Kind: KindAgentOffline, At: t0, AgentID: agent, AgentName: "web-1"}
	f.emit(ev, "offline:x:1")
	f.emit(ev, "offline:x:1")
	f.clk.advance(time.Minute)
	f.emit(ev, "offline:x:1")
	rows := f.rows()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want one per channel", rows)
	}
	// A repeat after delivery is still a no-op.
	f.dispatch()
	f.emit(ev, "offline:x:1")
	if got := len(f.rows()); got != 2 {
		t.Fatalf("rows after a repeat = %d, want 2", got)
	}
	if n := len(f.email.sends()) + len(f.hook.sends()); n != 2 {
		t.Fatalf("sends = %d, want 2", n)
	}
	// Another key is another notification.
	f.emit(ev, "offline:x:2")
	if got := len(f.rows()); got != 4 {
		t.Fatalf("rows after a new key = %d, want 4", got)
	}
}

func TestEmitRefusesTestKind(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("a")
	if err := f.svc.Emit(t.Context(), Event{Kind: KindTest, At: t0, AgentID: uuid.New()}, "k"); err == nil {
		t.Fatal("emit test: want an error")
	}
	if err := f.svc.Emit(t.Context(), Event{Kind: "bogus", At: t0}, "k"); err == nil {
		t.Fatal("emit bogus: want an error")
	}
	if err := f.svc.Emit(t.Context(), Event{Kind: KindAgentOffline, At: t0}, ""); err == nil {
		t.Fatal("emit without a dedupe key: want an error")
	}
}

func sorted(ids ...string) []string {
	slices.Sort(ids)
	return ids
}
