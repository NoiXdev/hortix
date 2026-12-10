package restores

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/delivery"
	"github.com/noixdev/hortix/internal/runs"
)

func TestStartChecks(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, e *orchEnv, r Restore) uuid.UUID
		wantErr error
	}{
		{"offline", func(_ *testing.T, e *orchEnv, r Restore) uuid.UUID { e.online = false; return r.ID }, ErrAgentOffline},
		{"busy", func(t *testing.T, e *orchEnv, r Restore) uuid.UUID { e.create(t); return r.ID }, ErrBusy},
		{"job running", func(_ *testing.T, e *orchEnv, r Restore) uuid.UUID { e.running = true; return r.ID }, ErrJobRunning},
		{"no policy", func(_ *testing.T, e *orchEnv, r Restore) uuid.UUID { e.cat.noPolicy = true; return r.ID }, ErrNoPolicy},
		{"key required", func(_ *testing.T, e *orchEnv, r Restore) uuid.UUID { e.hubKey = nil; return r.ID }, ErrKeyRequired},
		{"not planned", func(t *testing.T, e *orchEnv, _ Restore) uuid.UUID { return e.create(t) }, ErrNotReady},
		{"unknown", func(*testing.T, *orchEnv, Restore) uuid.UUID { return uuid.New() }, ErrNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			e.hubKey = newIdentity(t)
			r := e.planned(t)
			id := tc.setup(t, e, r)
			if _, err := e.o.Start(context.Background(), id, ""); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Start = %v, want %v", err, tc.wantErr)
			}
			if got := e.get(t, r.ID); got.State != StatePlanned {
				t.Errorf("state = %s, want planned", got.State)
			}
			if len(e.runs()) != 0 {
				t.Error("pushed a RestoreRun for a refused start")
			}
		})
	}
}

func TestStartPushesRestoreRun(t *testing.T) {
	e := newOrchEnv(t)
	e.hubKey = newIdentity(t)
	r := e.planned(t)
	got, err := e.o.Start(context.Background(), r.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateRunning || got.StartedAt == nil {
		t.Errorf("row = %+v, want running", got)
	}
	runs := e.runs()
	if len(runs) != 1 {
		t.Fatalf("pushed %d RestoreRun, want 1", len(runs))
	}
	m := runs[0]
	if m.GetRestoreId() != r.ID.String() || m.GetJob() != "shop" || m.GetSource().GetArchiveKey() != e.known ||
		m.GetSource().GetTarget().GetId() != "s3-main" || string(m.GetSource().GetManifestJson()) != `{"job":"shop"}` ||
		string(m.GetIdentity()) != e.hubKey.String() || !m.GetSelection().GetAll() {
		t.Errorf("RestoreRun = %v", m)
	}
}

// TestStartOfflineReverts: a RestoreRun that never reached the agent puts
// the restore back to planned; one whose delivery is unknown keeps it
// running (the agent's in-flight report settles it).
func TestStartOfflineReverts(t *testing.T) {
	tests := []struct {
		name      string
		pushErr   error
		wantErr   error
		wantState State
	}{
		{"offline", delivery.ErrAgentOffline, ErrAgentOffline, StatePlanned},
		{"timeout", delivery.ErrPushTimeout, nil, StateRunning},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			e.hubKey = newIdentity(t)
			r := e.planned(t)
			e.push.err = tc.pushErr
			if _, err := e.o.Start(context.Background(), r.ID, ""); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Start = %v, want %v", err, tc.wantErr)
			}
			got := e.get(t, r.ID)
			if got.State != tc.wantState || (tc.wantState == StatePlanned && got.StartedAt != nil) {
				t.Errorf("row = %s started %v, want %s", got.State, got.StartedAt, tc.wantState)
			}
		})
	}
}

// TestStartOnce: concurrent starts of one planned restore send one
// RestoreRun.
func TestStartOnce(t *testing.T) {
	e := newOrchEnv(t)
	e.hubKey = newIdentity(t)
	r := e.planned(t)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { _, errs[i] = e.o.Start(context.Background(), r.ID, "") })
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrNotReady):
			t.Errorf("Start = %v, want nil or ErrNotReady", err)
		}
	}
	if ok != 1 || len(e.runs()) != 1 {
		t.Errorf("%d starts won and %d RestoreRun pushed, want 1 and 1", ok, len(e.runs()))
	}
}

// TestStartSerialisesTheJob: two planned restores of one job (a plan does
// not block another plan) started at once: the second start waits for the
// first and is ErrBusy. Start A is held in its running check; were B not
// serialised behind it, B would reach the check too and run.
func TestStartSerialisesTheJob(t *testing.T) {
	ctx := context.Background()
	e := newOrchEnv(t)
	e.hubKey = newIdentity(t)
	a, b := e.planned(t), e.planned(t)
	entered, second, release := make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	var calls sync.Mutex
	n := 0
	e.o.Running = func(context.Context, runs.JobKey) (bool, error) {
		calls.Lock()
		n++
		first := n == 1
		calls.Unlock()
		if first {
			close(entered)
			<-release
		} else {
			second <- struct{}{}
		}
		return false, nil
	}
	errA, errB := make(chan error, 1), make(chan error, 1)
	go func() { _, err := e.o.Start(ctx, a.ID, ""); errA <- err }()
	<-entered
	go func() { _, err := e.o.Start(ctx, b.ID, ""); errB <- err }()
	// B must not reach the running check while A holds it; give it the
	// chance to.
	select {
	case <-second:
		t.Error("a second start of the job ran its checks while the first was starting")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-errA; err != nil {
		t.Fatalf("Start A = %v", err)
	}
	if err := <-errB; !errors.Is(err, ErrBusy) {
		t.Errorf("Start B = %v, want ErrBusy", err)
	}
	if len(e.runs()) != 1 {
		t.Errorf("pushed %d RestoreRun, want 1", len(e.runs()))
	}
}
