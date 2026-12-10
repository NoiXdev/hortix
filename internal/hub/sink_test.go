package hub

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/runs"
)

// recorder implements every part of the sink and records "<part>.<method>".
type recorder struct {
	part  string
	calls *[]string
	err   error
}

func (r recorder) note(m string) error { *r.calls = append(*r.calls, r.part+"."+m); return r.err }

func (r recorder) Seen(context.Context, uuid.UUID, string, time.Time) error { return r.note("Seen") }
func (r recorder) Inventory(context.Context, uuid.UUID, *agentpb.Inventory) error {
	return r.note("Inventory")
}
func (r recorder) RunStarted(context.Context, uuid.UUID, *agentpb.RunStarted) error {
	return r.note("RunStarted")
}
func (r recorder) RunResult(context.Context, uuid.UUID, *agentpb.RunResult) (runs.Ingested, error) {
	return runs.Ingested{}, r.note("RunResult")
}
func (r recorder) PolicyAck(context.Context, uuid.UUID, string) error { return r.note("PolicyAck") }
func (r recorder) OnConnect(context.Context, uuid.UUID) error         { return r.note("OnConnect") }
func (r recorder) Planned(context.Context, uuid.UUID, *agentpb.RestorePlanned) error {
	return r.note("Planned")
}
func (r recorder) Progress(context.Context, uuid.UUID, *agentpb.RestoreProgress) error {
	return r.note("Progress")
}
func (r recorder) Result(context.Context, uuid.UUID, *agentpb.RestoreResult) error {
	return r.note("Result")
}
func (r recorder) InFlight(context.Context, uuid.UUID, *agentpb.RestoresInFlight) error {
	return r.note("InFlight")
}

func TestSinkRoutes(t *testing.T) {
	ctx, id := context.Background(), uuid.New()
	tests := []struct {
		name string
		call func(s *Sink) error
		want string
	}{
		{"heartbeat", func(s *Sink) error { return s.Seen(ctx, id, "v1", time.Now()) }, "inventory.Seen"},
		{"inventory", func(s *Sink) error { return s.Inventory(ctx, id, &agentpb.Inventory{}) }, "inventory.Inventory"},
		{"run started", func(s *Sink) error { return s.RunStarted(ctx, id, &agentpb.RunStarted{}) }, "runs.RunStarted"},
		{"run result", func(s *Sink) error { return s.RunResult(ctx, id, &agentpb.RunResult{}) }, "runs.RunResult"},
		{"policy ack", func(s *Sink) error { return s.PolicyAck(ctx, id, "rev") }, "policies.PolicyAck"},
		{"connect", func(s *Sink) error { return s.OnConnect(ctx, id) }, "policies.OnConnect"},
		{"restore planned", func(s *Sink) error { return s.RestorePlanned(ctx, id, &agentpb.RestorePlanned{}) }, "restores.Planned"},
		{"restore progress", func(s *Sink) error { return s.RestoreProgress(ctx, id, &agentpb.RestoreProgress{}) }, "restores.Progress"},
		{"restore result", func(s *Sink) error { return s.RestoreResult(ctx, id, &agentpb.RestoreResult{}) }, "restores.Result"},
		{"restores in flight", func(s *Sink) error { return s.RestoresInFlight(ctx, id, &agentpb.RestoresInFlight{}) }, "restores.InFlight"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, fail := range []error{nil, errors.New("boom")} {
				var calls []string
				s := &Sink{
					Inventories: recorder{part: "inventory", calls: &calls, err: fail},
					Policies:    recorder{part: "policies", calls: &calls, err: fail},
					Runs:        recorder{part: "runs", calls: &calls, err: fail},
					Restores:    recorder{part: "restores", calls: &calls, err: fail},
				}
				err := tt.call(s)
				if !slices.Equal(calls, []string{tt.want}) {
					t.Errorf("calls = %v, want [%s]", calls, tt.want)
				}
				if !errors.Is(err, fail) || (fail == nil) != (err == nil) {
					t.Errorf("err = %v, want %v", err, fail)
				}
			}
		})
	}
}

// fakeRuns reports each run id as new on its first result only, or fails
// with err.
type fakeRuns struct {
	recorder
	seen map[string]bool
}

func (f *fakeRuns) RunResult(_ context.Context, agentID uuid.UUID, m *agentpb.RunResult) (runs.Ingested, error) {
	if f.err != nil {
		return runs.Ingested{}, f.err
	}
	if f.seen[m.GetRunId()] {
		return runs.Ingested{}, nil
	}
	f.seen[m.GetRunId()] = true
	return runs.Ingested{New: true, Run: runs.Run{ID: uuid.MustParse(m.GetRunId()), AgentID: agentID, Job: m.GetJob()}}, nil
}

// fakeAlerts records the runs it was told about and, per call, the state
// of the context it got.
type fakeAlerts struct {
	got  []runs.Ingested
	ctxs []alertCtx
}

type alertCtx struct {
	err         error
	deadline    time.Time
	hasDeadline bool
}

func (f *fakeAlerts) RunFinished(ctx context.Context, ing runs.Ingested) {
	f.got = append(f.got, ing)
	dl, ok := ctx.Deadline()
	f.ctxs = append(f.ctxs, alertCtx{err: ctx.Err(), deadline: dl, hasDeadline: ok})
}

func TestSinkCallsAlertsOnce(t *testing.T) {
	ctx, agent := context.Background(), uuid.New()
	first, second := uuid.NewString(), uuid.NewString()
	t.Run("only a newly stored result", func(t *testing.T) {
		alerts := &fakeAlerts{}
		s := &Sink{Runs: &fakeRuns{seen: map[string]bool{}}, Alerts: alerts}
		for _, id := range []string{first, first, second, first} {
			if err := s.RunResult(ctx, agent, &agentpb.RunResult{RunId: id, Job: "blog"}); err != nil {
				t.Fatalf("RunResult(%s) = %v", id, err)
			}
		}
		var got []string
		for _, ing := range alerts.got {
			got = append(got, ing.Run.ID.String())
			if !ing.New || ing.Run.AgentID != agent || ing.Run.Job != "blog" {
				t.Errorf("alerted %+v, want the new run of agent %s", ing, agent)
			}
		}
		if want := []string{first, second}; !slices.Equal(got, want) {
			t.Errorf("alerted runs %v, want %v", got, want)
		}
	})
	t.Run("not when storing fails", func(t *testing.T) {
		alerts := &fakeAlerts{}
		s := &Sink{Runs: &fakeRuns{recorder: recorder{err: errBoom}}, Alerts: alerts}
		if err := s.RunResult(ctx, agent, &agentpb.RunResult{RunId: first}); !errors.Is(err, errBoom) {
			t.Fatalf("RunResult = %v, want %v", err, errBoom)
		}
		if len(alerts.got) != 0 {
			t.Errorf("alerted %+v for a result that was not stored", alerts.got)
		}
	})
	t.Run("without alerts", func(t *testing.T) {
		s := &Sink{Runs: &fakeRuns{seen: map[string]bool{}}}
		if err := s.RunResult(ctx, agent, &agentpb.RunResult{RunId: first}); err != nil {
			t.Fatalf("RunResult = %v", err)
		}
	})
}

// TestSinkAlertsOutliveTheStream: once the result is stored, alerting goes
// on although the stream ends, within a bounded time.
func TestSinkAlertsOutliveTheStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	alerts := &fakeAlerts{}
	s := &Sink{Runs: &fakeRuns{seen: map[string]bool{}}, Alerts: alerts}
	if err := s.RunResult(ctx, uuid.New(), &agentpb.RunResult{RunId: uuid.NewString()}); err != nil {
		t.Fatalf("RunResult = %v", err)
	}
	if len(alerts.ctxs) != 1 {
		t.Fatalf("alerted %d times, want 1", len(alerts.ctxs))
	}
	actx := alerts.ctxs[0]
	if actx.err != nil {
		t.Errorf("the alert context is done (%v) because the stream ended", actx.err)
	}
	if !actx.hasDeadline || time.Until(actx.deadline) > alertTimeout {
		t.Errorf("alert deadline = %v (set %v), want within %s", actx.deadline, actx.hasDeadline, alertTimeout)
	}
}

// waitingAlerts blocks each alert until its context ends and reports why.
type waitingAlerts struct {
	entered chan struct{}
	ended   chan error
}

func (w *waitingAlerts) RunFinished(ctx context.Context, _ runs.Ingested) {
	close(w.entered)
	select {
	case <-ctx.Done():
		w.ended <- ctx.Err()
	case <-time.After(5 * time.Second):
		w.ended <- nil
	}
}

// TestSinkDrainCutsAlerts: alerting outlives the stream but not the hub's
// drain, which shutdown ends when its budget runs out.
func TestSinkDrainCutsAlerts(t *testing.T) {
	streamCtx, endStream := context.WithCancel(context.Background())
	drain, cut := context.WithCancel(context.Background())
	alerts := &waitingAlerts{entered: make(chan struct{}), ended: make(chan error, 1)}
	s := &Sink{Runs: &fakeRuns{seen: map[string]bool{}}, Alerts: alerts, Drain: drain}
	done := make(chan error, 1)
	go func() { done <- s.RunResult(streamCtx, uuid.New(), &agentpb.RunResult{RunId: uuid.NewString()}) }()
	<-alerts.entered
	endStream()
	select {
	case err := <-alerts.ended:
		t.Fatalf("the alert ended (%v) with the stream", err)
	case <-time.After(100 * time.Millisecond):
	}
	cut()
	if err := <-alerts.ended; !errors.Is(err, context.Canceled) {
		t.Errorf("alert context ended with %v, want it canceled by the drain", err)
	}
	if err := <-done; err != nil {
		t.Errorf("RunResult = %v", err)
	}
}

// TestSinkWithoutRestores: a hub without restores drops the agent's
// restore messages rather than ending its stream.
func TestSinkWithoutRestores(t *testing.T) {
	ctx, id, s := context.Background(), uuid.New(), &Sink{}
	for _, err := range []error{
		s.RestorePlanned(ctx, id, &agentpb.RestorePlanned{}), s.RestoreProgress(ctx, id, &agentpb.RestoreProgress{}),
		s.RestoreResult(ctx, id, &agentpb.RestoreResult{}), s.RestoresInFlight(ctx, id, &agentpb.RestoresInFlight{}),
	} {
		if err != nil {
			t.Errorf("restore message without restores = %v, want nil", err)
		}
	}
}

var errBoom = errors.New("boom")
