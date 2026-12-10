package restores

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/notify"
)

func TestPlannedAndProgress(t *testing.T) {
	ctx := context.Background()
	e := newOrchEnv(t)
	r := e.planned(t)
	if r.State != StatePlanned || r.Plan == nil || r.Plan.Lines[0] != "volume shop_data" {
		t.Fatalf("planned row = %+v", r)
	}
	// Late or foreign answers are ignored without ending the stream.
	if err := e.o.Planned(ctx, e.agent, planned(r.ID, "")); err != nil {
		t.Errorf("Planned for a planned restore = %v, want nil", err)
	}
	if err := e.o.Planned(ctx, uuid.New(), planned(r.ID, "")); err != nil {
		t.Errorf("Planned from another agent = %v, want nil", err)
	}
	if err := e.o.Progress(ctx, e.agent, progress(r.ID, "download", "", t0)); err != nil {
		t.Errorf("Progress for a planned restore = %v, want nil", err)
	}
	e.hubKey = newIdentity(t)
	if _, err := e.o.Start(ctx, r.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.o.Progress(ctx, e.agent, progress(r.ID, "download", "", t0)); err != nil {
		t.Fatal(err)
	}
	if got := e.get(t, r.ID); len(got.Steps) != 1 || got.Steps[0].Stage != "download" {
		t.Errorf("steps = %+v, want the download stage", got.Steps)
	}
}

// TestResultEmitsOnce: a result ends the restore, is acknowledged and
// notified; the agent's resend of it is acknowledged again but not
// notified again.
func TestResultEmitsOnce(t *testing.T) {
	tests := []struct {
		name      string
		ok        bool
		wantState State
		wantKind  notify.Kind
		wantError string
	}{
		{"finished", true, StateFinished, notify.KindRestoreFinished, ""},
		{"failed", false, StateFailed, notify.KindRestoreFailed, "disk full"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e := newOrchEnv(t)
			r := e.started(t)
			e.clock.Set(t0.Add(10 * time.Minute))
			res := result(r.ID, tc.ok, tc.wantError)
			for range 2 {
				if err := e.o.Result(ctx, e.agent, res); err != nil {
					t.Fatal(err)
				}
			}
			if got := e.get(t, r.ID); got.State != tc.wantState {
				t.Errorf("state = %s, want %s", got.State, tc.wantState)
			}
			if acks := e.acks(); len(acks) != 2 || acks[0] != r.ID.String() || acks[1] != r.ID.String() {
				t.Errorf("acks = %v, want the restore acknowledged twice", acks)
			}
			if len(e.notify.evs) != 1 {
				t.Fatalf("emitted %d events, want 1", len(e.notify.evs))
			}
			ev, key := e.notify.evs[0], e.notify.keys[0]
			want := notify.Event{Kind: tc.wantKind, At: t0.Add(10 * time.Minute), AgentID: e.agent, Job: "shop", RunID: r.ID.String(), Error: tc.wantError}
			if ev != want || key != "restore:"+r.ID.String() {
				t.Errorf("emitted %+v %q, want %+v restore:%s", ev, key, want, r.ID)
			}
		})
	}
}

// TestResultUnmatched: a result for a restore that is not running yet is
// left with the agent (not acknowledged); one for a restore the hub does
// not know is acknowledged, as nothing could ever take it.
func TestResultUnmatched(t *testing.T) {
	ctx := context.Background()
	e := newOrchEnv(t)
	r := e.planned(t)
	if err := e.o.Result(ctx, e.agent, result(r.ID, true, "")); err != nil {
		t.Fatal(err)
	}
	if got := e.get(t, r.ID); got.State != StatePlanned || len(e.acks()) != 0 || len(e.notify.evs) != 0 {
		t.Errorf("result for a planned restore: state %s, acks %v, events %d; want planned, none, none", got.State, e.acks(), len(e.notify.evs))
	}
	if !strings.Contains(e.logs.String(), "level=WARN") {
		t.Error("the ignored result was not logged as a warning")
	}
	unknown := uuid.NewString()
	if err := e.o.Result(ctx, e.agent, &agentpb.RestoreResult{RestoreId: unknown, Ok: true}); err != nil {
		t.Fatal(err)
	}
	if acks := e.acks(); len(acks) != 1 || acks[0] != unknown || len(e.notify.evs) != 0 {
		t.Errorf("acks = %v, events %d; want the unknown result acknowledged, nothing emitted", acks, len(e.notify.evs))
	}
}

// TestInFlightAfterResults: on reconnect the agent sends its buffered
// results, then the restores in flight. A buffered result keeps finished;
// a running restore that is in neither becomes interrupted and notified; a
// plan the agent lost becomes plan_failed, unnotified.
func TestInFlightAfterResults(t *testing.T) {
	ctx := context.Background()
	e := newOrchEnv(t)
	e.hubKey = newIdentity(t)
	newRunning := func(job string) uuid.UUID {
		t.Helper()
		e.cat.jobs[e.agent.String()+"/"+job] = e.cat.jobs[e.agent.String()+"/shop"]
		id := e.createFor(t, e.agent, job)
		if err := e.o.Planned(ctx, e.agent, planned(id, "")); err != nil {
			t.Fatal(err)
		}
		if _, err := e.o.Start(ctx, id, ""); err != nil {
			t.Fatal(err)
		}
		return id
	}
	buffered, lost, kept := newRunning("shop"), newRunning("blog"), newRunning("wiki")
	planning := e.createFor(t, e.agent, "docs")
	e.connectedAt = t0.Add(time.Minute)
	e.clock.Set(t0.Add(2 * time.Minute))

	if err := e.o.Result(ctx, e.agent, result(buffered, true, "")); err != nil {
		t.Fatal(err)
	}
	inFlight := &agentpb.RestoresInFlight{RestoreIds: []string{kept.String(), buffered.String()}}
	if err := e.o.InFlight(ctx, e.agent, inFlight); err != nil {
		t.Fatal(err)
	}
	want := map[uuid.UUID]State{buffered: StateFinished, lost: StateInterrupted, kept: StateRunning, planning: StatePlanFailed}
	for id, st := range want {
		if got := e.get(t, id); got.State != st {
			t.Errorf("%s is %s, want %s", id, got.State, st)
		}
	}
	kinds := map[string]notify.Kind{}
	for i, ev := range e.notify.evs {
		kinds[e.notify.keys[i]] = ev.Kind
		if ev.Kind == notify.KindRestoreFailed && (ev.Job != "blog" || ev.Error != errInterrupted || ev.AgentID != e.agent) {
			t.Errorf("interrupted event = %+v", ev)
		}
	}
	wantKinds := map[string]notify.Kind{"restore:" + buffered.String(): notify.KindRestoreFinished, "restore:" + lost.String(): notify.KindRestoreFailed}
	if len(kinds) != len(wantKinds) || len(e.notify.evs) != 2 {
		t.Fatalf("emitted %v, want %v", kinds, wantKinds)
	}
	for k, v := range wantKinds {
		if kinds[k] != v {
			t.Errorf("emitted %v, want %v", kinds, wantKinds)
		}
	}
	// A second report changes nothing and notifies nothing.
	if err := e.o.InFlight(ctx, e.agent, inFlight); err != nil {
		t.Fatal(err)
	}
	if len(e.notify.evs) != 2 {
		t.Errorf("a repeated report emitted %d events, want 2", len(e.notify.evs))
	}
}

// TestInFlightWithoutConnection: a report the hub cannot place on a
// connection changes nothing.
func TestInFlightWithoutConnection(t *testing.T) {
	e := newOrchEnv(t)
	r := e.started(t)
	e.clock.Set(t0.Add(time.Hour))
	if err := e.o.InFlight(context.Background(), e.agent, &agentpb.RestoresInFlight{}); err != nil {
		t.Fatal(err)
	}
	if got := e.get(t, r.ID); got.State != StateRunning {
		t.Errorf("state = %s, want running", got.State)
	}
}

// ctxNotify records the state of the context each Emit got.
type ctxNotify struct {
	errs      []error
	deadlines []bool
}

func (n *ctxNotify) Emit(ctx context.Context, _ notify.Event, _ string) error {
	_, ok := ctx.Deadline()
	n.errs, n.deadlines = append(n.errs, ctx.Err()), append(n.deadlines, ok)
	return nil
}

// TestEmitOutlivesTheStream: a stored result is notified although its
// stream ended, within a bounded time, but not after the hub's drain ended.
func TestEmitOutlivesTheStream(t *testing.T) {
	e := newOrchEnv(t)
	n := &ctxNotify{}
	e.o.Notify = n
	ended, endStream := context.WithCancel(context.Background())
	endStream()
	r := Restore{ID: uuid.New(), TargetAgentID: e.agent, Job: "shop", State: StateFinished}
	e.o.emit(ended, r)
	drain, cut := context.WithCancel(context.Background())
	cut()
	e.o.Drain = drain
	e.o.emit(context.Background(), r)
	if len(n.errs) != 2 || n.errs[0] != nil || !n.deadlines[0] || n.errs[1] == nil {
		t.Errorf("emit contexts: errs %v, deadlines %v; want live with a deadline, then cut by the drain", n.errs, n.deadlines)
	}
}

// TestResultAfterInterrupt: the agent's result is the truth, so a result
// for a restore the hub marked interrupted (it gave it up on a reconnect
// while the host went on) still ends it finished or failed, is
// acknowledged and notified once more, under its own dedupe key so the
// interruption's notification does not suppress it. The agent's resend is
// acknowledged but not notified again.
func TestResultAfterInterrupt(t *testing.T) {
	tests := []struct {
		name      string
		ok        bool
		wantState State
		wantKind  notify.Kind
		wantErr   string
	}{
		{"finished", true, StateFinished, notify.KindRestoreFinished, ""},
		{"failed", false, StateFailed, notify.KindRestoreFailed, "disk full"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e := newOrchEnv(t)
			r := e.started(t)
			e.connectedAt = t0.Add(time.Minute)
			e.clock.Set(t0.Add(2 * time.Minute))
			if err := e.o.InFlight(ctx, e.agent, &agentpb.RestoresInFlight{}); err != nil {
				t.Fatal(err)
			}
			if got := e.get(t, r.ID); got.State != StateInterrupted {
				t.Fatalf("state = %s, want interrupted", got.State)
			}
			res := result(r.ID, tc.ok, tc.wantErr)
			for range 2 {
				if err := e.o.Result(ctx, e.agent, res); err != nil {
					t.Fatal(err)
				}
			}
			if got := e.get(t, r.ID); got.State != tc.wantState || got.Error != tc.wantErr {
				t.Errorf("row = %s %q, want %s %q", got.State, got.Error, tc.wantState, tc.wantErr)
			}
			if acks := e.acks(); len(acks) != 2 || acks[0] != r.ID.String() || acks[1] != r.ID.String() {
				t.Errorf("acks = %v, want the result acknowledged twice", acks)
			}
			if len(e.notify.evs) != 2 {
				t.Fatalf("emitted %d events, want the interruption's and the result's", len(e.notify.evs))
			}
			ev, key := e.notify.evs[1], e.notify.keys[1]
			if ev.Kind != tc.wantKind || ev.Error != tc.wantErr || key != "restore:"+r.ID.String()+":result" {
				t.Errorf("result event = %+v %q", ev, key)
			}
			if e.notify.keys[0] != "restore:"+r.ID.String() {
				t.Errorf("interruption key = %q", e.notify.keys[0])
			}
		})
	}
}
