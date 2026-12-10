package restores

import (
	"context"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/notify"
)

// TestAgentRevoked: revoking an agent ends its active restores, so the UI
// stops polling them: a running one is interrupted and notified like a
// restore lost on reconnect, a planning one ends plan_failed unnotified.
func TestAgentRevoked(t *testing.T) {
	ctx := context.Background()
	e := newOrchEnv(t)
	running := e.started(t)
	e.cat.jobs[e.agent.String()+"/blog"] = e.cat.jobs[e.agent.String()+"/shop"]
	planning := e.createFor(t, e.agent, "blog")
	e.clock.Set(t0.Add(time.Minute))

	if err := e.o.AgentRevoked(ctx, e.agent); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		got     Restore
		state   State
		wantErr string
	}{
		{"running", e.get(t, running.ID), StateInterrupted, errInterrupted},
		{"planning", e.get(t, planning), StatePlanFailed, errPlanDisconnected},
	}
	for _, tc := range tests {
		if tc.got.State != tc.state || tc.got.Error != tc.wantErr {
			t.Errorf("%s restore = %s %q, want %s %q", tc.name, tc.got.State, tc.got.Error, tc.state, tc.wantErr)
		}
	}
	if len(e.notify.evs) != 1 {
		t.Fatalf("emitted %d events, want 1", len(e.notify.evs))
	}
	ev, key := e.notify.evs[0], e.notify.keys[0]
	if ev.Kind != notify.KindRestoreFailed || ev.Error != errInterrupted || ev.Job != "shop" || key != "restore:"+running.ID.String() {
		t.Errorf("emitted %+v %q", ev, key)
	}
	// Revoking again changes nothing and notifies nothing.
	if err := e.o.AgentRevoked(ctx, e.agent); err != nil {
		t.Fatal(err)
	}
	if len(e.notify.evs) != 1 {
		t.Errorf("a second revoke emitted %d events, want 1", len(e.notify.evs))
	}
}
