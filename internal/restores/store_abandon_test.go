package restores

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestAbandon: a revoked agent's active restores end at once, also those
// planned or started this very instant: planning ones plan_failed (a plan
// changes nothing), running ones interrupted. Planned and final restores
// and other agents' restores are left alone.
func TestAbandon(t *testing.T) {
	ctx := context.Background()
	e := newStoreEnv(t)
	other := uuid.New()
	planning, running, planned, done, foreign := e.create(t), e.create(t), e.create(t), e.create(t), e.createFor(t, other, "shop")
	e.run(t, done)
	if _, err := e.st.Finish(ctx, e.agent, result(done, true, "")); err != nil {
		t.Fatal(err)
	}
	e.plan(t, planned)
	e.clock.Set(t0.Add(time.Minute))
	e.run(t, running) // started at the instant of the revoke
	now := e.create(t)

	got, err := e.st.Abandon(ctx, e.agent)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	slices.SortFunc(ids, compareUUID)
	want := []uuid.UUID{planning, running, now}
	slices.SortFunc(want, compareUUID)
	if !slices.Equal(ids, want) {
		t.Errorf("abandoned %v, want %v", ids, want)
	}
	tests := []struct {
		name    string
		id      uuid.UUID
		state   State
		wantErr string
	}{
		{"planning", planning, StatePlanFailed, errPlanDisconnected},
		{"planning now", now, StatePlanFailed, errPlanDisconnected},
		{"running", running, StateInterrupted, errInterrupted},
		{"planned", planned, StatePlanned, ""},
		{"finished", done, StateFinished, ""},
		{"another agent's", foreign, StatePlanning, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := e.get(t, tc.id)
			if r.State != tc.state || r.Error != tc.wantErr {
				t.Errorf("restore = %s %q, want %s %q", r.State, r.Error, tc.state, tc.wantErr)
			}
		})
	}
	if again, err := e.st.Abandon(ctx, e.agent); err != nil || len(again) != 0 {
		t.Errorf("second Abandon = %v, %v; want nothing new", again, err)
	}
}
