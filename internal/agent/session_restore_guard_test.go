package agent

import (
	"context"
	"testing"
)

// TestRestoreGuardAfterReturn: a shutdown that reaches the guard only after
// the restore returned cancels nothing and does not mark the result as cut
// short by the shutdown, so a failure of its own (a wrong key) keeps its
// error.
func TestRestoreGuardAfterReturn(t *testing.T) {
	tests := []struct {
		name string
		// steps run in order on a guard of a restore at stage.
		stage        string
		steps        func(g *restoreGuard)
		wantShutdown bool
		wantCancel   bool
	}{
		{
			name:         "shutdown before the write phase cancels",
			stage:        "verify",
			steps:        func(g *restoreGuard) { g.cancelUnlessWriting(); g.returned() },
			wantShutdown: true, wantCancel: true,
		},
		{
			name:  "shutdown in the write phase waits for the drain",
			stage: "restore_entry",
			steps: func(g *restoreGuard) { g.cancelUnlessWriting(); g.returned() },
		},
		{
			name:         "the drain ending cancels",
			stage:        "restore_entry",
			steps:        func(g *restoreGuard) { g.cancelNow(); g.returned() },
			wantShutdown: true, wantCancel: true,
		},
		{
			name:  "shutdown after the restore returned",
			stage: "verify",
			steps: func(g *restoreGuard) { g.returned(); g.cancelUnlessWriting() },
		},
		{
			name:  "drain ending after the restore returned",
			stage: "restore_entry",
			steps: func(g *restoreGuard) { g.returned(); g.cancelNow() },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			g := &restoreGuard{cancel: cancel}
			g.reached(tc.stage)
			tc.steps(g)
			if got := g.cancelledByShutdown(); got != tc.wantShutdown {
				t.Errorf("cancelledByShutdown = %v, want %v", got, tc.wantShutdown)
			}
			if got := ctx.Err() != nil; got != tc.wantCancel {
				t.Errorf("cancelled = %v, want %v", got, tc.wantCancel)
			}
		})
	}
}
