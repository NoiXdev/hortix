package hubserver

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/restores"
)

// TestHubRevokeEndsRestores: revoking an agent ends its active restores
// (running interrupted, planning plan_failed), so none stays active
// forever; another agent's restore is left alone.
func TestHubRevokeEndsRestores(t *testing.T) {
	ctx := context.Background()
	f := testConfig(t)
	st, box, err := OpenStore(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	h := newHub(f, withDefaults(Deps{Now: func() time.Time { return now }}), st, box)
	agent, err := h.enroll.RegisterLocal(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	add := func(agentID uuid.UUID, state restores.State) uuid.UUID {
		t.Helper()
		r := restores.Restore{
			ID: uuid.New(), SourceAgentID: agentID, Job: "app", TargetID: "main", ArchiveKey: agentID.String() + "/app/x",
			TargetAgentID: agentID, State: state, CreatedBy: "admin",
		}
		if state == restores.StateRunning {
			r.StartedAt = &now
		}
		if err := h.restoreStore.Create(ctx, r); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	running, planning, foreign := add(agent, restores.StateRunning), add(agent, restores.StatePlanning), add(uuid.New(), restores.StateRunning)
	if err := h.enroll.Revoke(ctx, agent); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		id   uuid.UUID
		want restores.State
	}{
		{"running", running, restores.StateInterrupted},
		{"planning", planning, restores.StatePlanFailed},
		{"another agent's", foreign, restores.StateRunning},
	}
	for _, tc := range tests {
		r, err := h.restoreStore.Get(ctx, tc.id)
		if err != nil || r.State != tc.want {
			t.Errorf("%s restore = %s, %v; want %s", tc.name, r.State, err, tc.want)
		}
	}
}
