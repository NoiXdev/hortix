package restores

import (
	"context"
	"testing"
	"time"
)

// TestFinishHealsInterrupted: the agent's result is the truth, so a result
// for a restore the hub marked interrupted (it gave it up on a reconnect)
// still ends it finished or failed, once, flagged FromInterrupted. Other
// final states never change.
func TestFinishHealsInterrupted(t *testing.T) {
	tests := []struct {
		name      string
		ok        bool
		wantState State
		wantErr   string
	}{
		{"finished", true, StateFinished, ""},
		{"failed", false, StateFailed, "disk full"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e := newStoreEnv(t)
			id := e.create(t)
			e.run(t, id)
			e.clock.Set(t0.Add(2 * time.Minute))
			if _, err := e.st.Interrupt(ctx, e.agent, nil, t0.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			res := result(id, tc.ok, tc.wantErr)
			res.SafetyArchiveKey = e.safetyKey()
			f, err := e.st.Finish(ctx, e.agent, res)
			if err != nil || !f.New || !f.FromInterrupted || f.Restore.State != tc.wantState || f.Restore.Error != tc.wantErr {
				t.Fatalf("Finish = %+v, %v; want New from interrupted, %s %q", f, err, tc.wantState, tc.wantErr)
			}
			if !f.Restore.FinishedAt.Equal(t0.Add(3*time.Minute)) || f.Restore.SafetyArchiveKey == "" {
				t.Errorf("row = %+v, want the agent's result", f.Restore)
			}
			again, err := e.st.Finish(ctx, e.agent, result(id, !tc.ok, "other"))
			if err != nil || again.New || again.FromInterrupted || again.Restore.State != tc.wantState {
				t.Errorf("duplicate Finish = %+v, %v; want the stored row, not New", again, err)
			}
		})
	}
}
