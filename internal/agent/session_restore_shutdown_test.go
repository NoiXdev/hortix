package agent

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agentpb"
)

// stagedRestorer reports restoreStages and, at stage block, waits until
// release is closed (the stage finishes) or its context ends (the stage
// fails with the context's error).
type stagedRestorer struct {
	block   string
	release chan struct{}
	reached chan string
	// returned is closed when Run returns.
	returned chan struct{}

	mu       sync.Mutex
	reported []string
}

func newStagedRestorer(block string) *stagedRestorer {
	return &stagedRestorer{block: block, release: make(chan struct{}), reached: make(chan string, 1), returned: make(chan struct{})}
}

func (f *stagedRestorer) Plan(context.Context, *agentpb.RestorePlan) *agentpb.RestorePlanned {
	return &agentpb.RestorePlanned{}
}

func (f *stagedRestorer) Run(ctx context.Context, m *agentpb.RestoreRun, progress func(stage, detail string)) *agentpb.RestoreResult {
	defer close(f.returned)
	res := &agentpb.RestoreResult{RestoreId: m.GetRestoreId()}
	for _, stage := range restoreStages {
		progress(stage, "")
		f.mu.Lock()
		f.reported = append(f.reported, stage)
		f.mu.Unlock()
		if stage != f.block {
			continue
		}
		f.reached <- stage
		select {
		case <-f.release:
		case <-ctx.Done():
			res.Error = fmt.Sprintf("%s: %v", stage, ctx.Err())
			return res
		}
	}
	res.Ok = true
	return res
}

func (f *stagedRestorer) stages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reported)
}

type stagedEnv struct {
	*restoreSessionEnv
	r      *stagedRestorer
	cancel context.CancelFunc
}

func newStagedEnv(t *testing.T, block string) *stagedEnv {
	t.Helper()
	e := newRestoreSessionEnv(t)
	r := newStagedRestorer(block)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.sess.Restores, e.sess.Context = r, ctx
	return &stagedEnv{restoreSessionEnv: e, r: r, cancel: cancel}
}

func (e *stagedEnv) waitReached(t *testing.T, stage string) {
	t.Helper()
	select {
	case got := <-e.r.reached:
		if got != stage {
			t.Fatalf("restore blocked at %s, want %s", got, stage)
		}
	case <-time.After(waitTimeout):
		t.Fatalf("restore never reached %s", stage)
	}
}

func TestSessionRestoreShutdown(t *testing.T) {
	drainEnd := execNow.Add(restoreDrain)
	tests := []struct {
		name  string
		block string
		// during runs after the agent shut down, while the restore is blocked.
		during func(t *testing.T, e *stagedEnv)
		wantOk bool
		// wantError is the buffered error; "" with wantOk.
		wantError  string
		wantStages []string
		noDrain    bool
	}{
		{
			name:       "before the write phase it is cancelled at once",
			block:      "safety_backup",
			during:     func(*testing.T, *stagedEnv) {},
			noDrain:    true,
			wantError:  shutdownPrefix + "safety_backup: context canceled",
			wantStages: []string{"download", "verify", "safety_backup"},
		},
		{
			name:  "a write that ends within the drain finishes",
			block: "restore_entry",
			during: func(t *testing.T, e *stagedEnv) {
				e.clock.waitPending(t, drainEnd, 1)
				close(e.r.release)
			},
			wantOk:     true,
			wantStages: restoreStages,
		},
		{
			name:  "a write that outlasts the drain is cancelled",
			block: "restore_entry",
			during: func(t *testing.T, e *stagedEnv) {
				e.clock.waitPending(t, drainEnd, 1)
				e.clock.Set(drainEnd)
			},
			wantError:  shutdownPrefix + "restore_entry: context canceled",
			wantStages: []string{"download", "verify", "safety_backup", "stop", "restore_entry"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newStagedEnv(t, tc.block)
			e.deliver(t, e.runMsg(restoreA))
			e.waitReached(t, tc.block)
			e.cancel() // the agent shuts down
			tc.during(t, e)
			e.sess.Wait()

			r, ok, err := e.outbox.Get(restoreA)
			if err != nil || !ok {
				t.Fatalf("result not buffered: %v, %v", ok, err)
			}
			if r.GetOk() != tc.wantOk || r.GetError() != tc.wantError {
				t.Errorf("buffered ok=%v error=%q, want ok=%v error=%q", r.GetOk(), r.GetError(), tc.wantOk, tc.wantError)
			}
			if got := e.r.stages(); !slices.Equal(got, tc.wantStages) {
				t.Errorf("stages = %v, want %v", got, tc.wantStages)
			}
			if ids := e.sess.restoresInFlight(); len(ids) != 0 {
				t.Errorf("restores in flight = %v, want none", ids)
			}
			if n := e.clock.pending(drainEnd); tc.noDrain && n != 0 {
				t.Errorf("%d drain timers, want none", n)
			}
		})
	}
}

// TestRestoreProgressDoesNotSlowTheRestore: on a stalled stream the restore
// runs on; progress is coalesced and the latest stage still reaches the hub
// before the result.
func TestRestoreProgressDoesNotSlowTheRestore(t *testing.T) {
	e := newStagedEnv(t, "")
	e.stall = make(chan struct{})
	e.connect(t)
	e.expectInFlight(t)
	e.deliver(t, e.runMsg(restoreA))
	select {
	case <-e.r.returned:
	case <-time.After(time.Second):
		t.Fatal("the restore waited on progress sends")
	}
	close(e.stall)
	e.expectRun(t, restoreA)
	e.quiet(t)
}

// TestRestoreShutdownLogsNoIdentity guards the shutdown log lines.
func TestRestoreShutdownLogsNoIdentity(t *testing.T) {
	e := newStagedEnv(t, "restore_entry")
	logs := &syncBuf{}
	e.sess.Log = slog.New(slog.NewTextHandler(logs, nil))
	e.deliver(t, e.runMsg(restoreA))
	e.waitReached(t, "restore_entry")
	e.cancel()
	e.clock.waitPending(t, execNow.Add(restoreDrain), 1)
	close(e.r.release)
	e.sess.Wait()
	if strings.Contains(logs.String(), e.fx.key.String()) || !strings.Contains(logs.String(), restoreA) {
		t.Errorf("shutdown log = %s", logs.String())
	}
}

var _ restorer = (*stagedRestorer)(nil)
