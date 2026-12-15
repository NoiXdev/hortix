package notify

import (
	"fmt"
	"testing"
)

// Revoking an agent drops its pending notifications, so alerts it queued
// before its revocation do not keep the channels busy; other agents' rows
// and rows already sent stay as they are.
func TestDropAgent(t *testing.T) {
	f := newFixture(t)
	ch := f.emailChannel("mail")
	f.policy("fallback", true, ch.ID)
	noisy := f.agent("noisy", "app")
	other := f.agent("other", "db")
	f.emit(Event{Kind: KindRunFailed, At: t0, AgentID: noisy, Job: "app"}, "sent")
	f.dispatch()
	for i := range 3 {
		f.emit(Event{Kind: KindRunFailed, At: t0, AgentID: noisy, Job: "app"}, fmt.Sprintf("noisy-%d", i))
	}
	f.emit(Event{Kind: KindRunFailed, At: t0, AgentID: other, Job: "db"}, "other")

	n, err := f.svc.DropAgent(f.t.Context(), noisy)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("dropped %d, want 3", n)
	}
	counts := map[string]int{}
	for _, r := range f.rows() {
		counts[r.DedupeKey[:min(len(r.DedupeKey), 5)]+"/"+r.Status]++
	}
	want := map[string]int{"sent/sent": 1, "noisy/failed": 3, "other/pending": 1}
	for k, v := range want {
		if counts[k] != v {
			t.Errorf("rows %s = %d, want %d (all: %v)", k, counts[k], v, counts)
		}
	}
	for _, r := range f.rows() {
		if r.Status == string(StatusFailed) && r.LastError != "agent revoked" {
			t.Errorf("dropped row last_error = %q, want %q", r.LastError, "agent revoked")
		}
	}
}
