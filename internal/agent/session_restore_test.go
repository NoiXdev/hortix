package agent

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
)

const (
	restoreA = "3b8f6c1e-3a52-4d7e-9a1f-1c2d3e4f5a64"
	restoreB = "4b8f6c1e-3a52-4d7e-9a1f-1c2d3e4f5a65"
)

// restoreStages are the progress stages of a successful restore of the
// fixture's archive.
var restoreStages = []string{"download", "verify", "safety_backup", "stop", "restore_entry", "start"}

// restoreSessionEnv is a Session with a real RestoreHandler over the restore
// fixture. Its Discover counts handlings and, while gate is open, blocks
// until the gate is closed or the restore's context ends. Sent messages are
// recorded in sent, in the order the session sent them.
type restoreSessionEnv struct {
	fx     *restoreFixture
	sess   *Session
	outbox *RestoreOutbox
	log    *syncBuf
	clock  *fakeClock
	sent   chan *agentpb.AgentMessage
	// stall, while open, holds every progress send: a stalled stream.
	stall   chan struct{}
	gate    chan struct{}
	entered chan struct{}
	// release opens the gate; calling it again does nothing.
	release func()
	handled atomic.Int32
}

func newRestoreSessionEnv(t *testing.T) *restoreSessionEnv {
	t.Helper()
	fx := newRestoreFixture(t, restoreJob)
	dir := t.TempDir()
	e := &restoreSessionEnv{
		fx: fx, outbox: &RestoreOutbox{Dir: dir}, log: &syncBuf{}, clock: newFakeClock(execNow),
		sent: make(chan *agentpb.AgentMessage, 256), gate: make(chan struct{}), entered: make(chan struct{}, 16),
	}
	inner := fx.h.Discover
	fx.h.Discover = func(ctx context.Context) ([]discovery.Job, error) {
		e.handled.Add(1)
		e.entered <- struct{}{}
		select {
		case <-e.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return inner(ctx)
	}
	e.sess = &Session{
		Scheduler: &fakeScheduler{runNow: make(chan string, 8)}, Outbox: &Outbox{Dir: dir},
		Current: &atomic.Pointer[agentpb.EffectivePolicy]{}, Restores: fx.h, RestoreOutbox: e.outbox,
		Clock: e.clock, Log: slog.New(slog.NewTextHandler(e.log, nil)),
	}
	released := false
	e.release = func() {
		if !released {
			released = true
			close(e.gate)
		}
	}
	t.Cleanup(func() {
		e.release()
		e.sess.Wait()
		if strings.Contains(e.log.String(), fx.key.String()) {
			t.Errorf("identity logged:\n%s", e.log.String())
		}
	})
	return e
}

func (e *restoreSessionEnv) send(m *agentpb.AgentMessage) error {
	if m.GetRestoreProgress() != nil && e.stall != nil {
		<-e.stall
	}
	e.sent <- m
	return nil
}

// connect starts a session whose sends are recorded.
func (e *restoreSessionEnv) connect(t *testing.T) {
	t.Helper()
	if err := e.sess.OnConnect(e.send); err != nil {
		t.Fatalf("OnConnect: %v", err)
	}
}

// deliver hands m to the session as the receive goroutine does and fails if
// OnMessage does not return.
func (e *restoreSessionEnv) deliver(t *testing.T, m *agentpb.HubMessage) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- e.sess.OnMessage(m) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("OnMessage = %v, want nil", err)
		}
	case <-time.After(waitTimeout):
		t.Fatal("OnMessage blocked the receive goroutine")
	}
}

// waitEntered waits until a handling has reached Discover.
func (e *restoreSessionEnv) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-e.entered:
	case <-time.After(waitTimeout):
		t.Fatal("the restore handler was never called")
	}
}

func (e *restoreSessionEnv) next(t *testing.T) *agentpb.AgentMessage {
	t.Helper()
	select {
	case m := <-e.sent:
		return m
	case <-time.After(waitTimeout):
		t.Fatalf("the session sent nothing more\nlog:\n%s", e.log.String())
		return nil
	}
}

func (e *restoreSessionEnv) quiet(t *testing.T) {
	t.Helper()
	select {
	case m := <-e.sent:
		t.Fatalf("the session sent %v, want nothing more", m)
	case <-time.After(200 * time.Millisecond):
	}
}

// expectInFlight asserts the next message is RestoresInFlight with ids.
func (e *restoreSessionEnv) expectInFlight(t *testing.T, ids ...string) {
	t.Helper()
	m := e.next(t).GetRestoresInFlight()
	if m == nil || !slices.Equal(m.GetRestoreIds(), ids) {
		t.Fatalf("got %v, want restores in flight %q", m, ids)
	}
}

// expectRun asserts the progress of a successful restore of id and returns
// its result. Progress is coalesced: the stages sent are some of
// restoreStages, in order, and always the last one.
func (e *restoreSessionEnv) expectRun(t *testing.T, id string) *agentpb.RestoreResult {
	t.Helper()
	var stages []string
	for {
		m := e.next(t)
		if p := m.GetRestoreProgress(); p != nil {
			if p.GetRestoreId() != id || !p.GetAt().AsTime().Equal(execNow) {
				t.Errorf("progress = %v, want restore %s at %s", p, id, execNow)
			}
			stages = append(stages, p.GetStage())
			continue
		}
		r := m.GetRestoreResult()
		if r == nil || r.GetRestoreId() != id || !r.GetOk() {
			t.Fatalf("got %v, want the ok result of restore %s", m, id)
		}
		if !inOrderSubset(stages, restoreStages) || len(stages) == 0 || stages[len(stages)-1] != "start" {
			t.Errorf("progress stages = %v, want some of %v in order, ending with start", stages, restoreStages)
		}
		return r
	}
}

// inOrderSubset reports whether got is all is a subsequence of all.
func inOrderSubset(got, all []string) bool {
	i := 0
	for _, g := range got {
		for i < len(all) && all[i] != g {
			i++
		}
		if i == len(all) {
			return false
		}
		i++
	}
	return true
}

func (e *restoreSessionEnv) runMsg(id string) *agentpb.HubMessage {
	m := e.fx.runMsg()
	m.RestoreId = id
	return &agentpb.HubMessage{Body: &agentpb.HubMessage_RestoreRun{RestoreRun: m}}
}

func (e *restoreSessionEnv) planMsg(id string) *agentpb.HubMessage {
	m := e.fx.planMsg(false)
	m.RestoreId = id
	return &agentpb.HubMessage{Body: &agentpb.HubMessage_RestorePlan{RestorePlan: m}}
}

func TestSessionRunsRestoreOffReceiveGoroutine(t *testing.T) {
	tests := []struct {
		name   string
		msg    func(e *restoreSessionEnv) *agentpb.HubMessage
		expect func(t *testing.T, e *restoreSessionEnv)
	}{
		{
			name: "plan",
			msg:  func(e *restoreSessionEnv) *agentpb.HubMessage { return e.planMsg(restoreA) },
			expect: func(t *testing.T, e *restoreSessionEnv) {
				p := e.next(t).GetRestorePlanned()
				if p.GetRestoreId() != restoreA || p.GetError() != "" || len(p.GetLines()) == 0 {
					t.Errorf("planned = %v, want a plan of %s", p, restoreA)
				}
			},
		},
		{
			name: "run",
			msg:  func(e *restoreSessionEnv) *agentpb.HubMessage { return e.runMsg(restoreA) },
			expect: func(t *testing.T, e *restoreSessionEnv) {
				r := e.expectRun(t, restoreA)
				if stored, ok, err := e.outbox.Get(restoreA); err != nil || !ok || !proto.Equal(stored, r) {
					t.Errorf("outbox holds %v, %v, %v; want the sent result", stored, ok, err)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newRestoreSessionEnv(t)
			e.connect(t)
			e.expectInFlight(t) // always sent, even when empty
			e.deliver(t, tc.msg(e))
			e.waitEntered(t) // the handler is blocked, OnMessage has returned
			e.release()
			tc.expect(t, e)
			e.quiet(t)
		})
	}
}

func TestRestoreRunIsIdempotent(t *testing.T) {
	e := newRestoreSessionEnv(t)
	e.connect(t)
	e.expectInFlight(t)

	e.deliver(t, e.runMsg(restoreA))
	e.waitEntered(t)
	e.deliver(t, e.runMsg(restoreA)) // a retry while it runs is ignored
	e.release()
	first := e.expectRun(t, restoreA)
	e.quiet(t)

	e.deliver(t, e.runMsg(restoreA)) // a retry after the result re-sends it
	if got := e.next(t).GetRestoreResult(); !proto.Equal(got, first) {
		t.Errorf("re-sent %v, want the stored result %v", got, first)
	}
	e.quiet(t)
	e.sess.Wait()
	if n := e.handled.Load(); n != 1 {
		t.Errorf("the handler ran %d times, want 1", n)
	}
}

func TestSessionReportsRestoresOnConnect(t *testing.T) {
	e := newRestoreSessionEnv(t)
	e.sess.OnDiscover(blogJobs("pg"), nil)
	run := sessionResult(sessionT0)
	if err := e.sess.Outbox.Put(run); err != nil {
		t.Fatal(err)
	}
	buffered := restoreResult(restoreB, sessionT0)
	if err := e.outbox.Put(buffered); err != nil {
		t.Fatal(err)
	}
	// restoreA starts while the agent is not connected and is still running
	// when it connects.
	e.deliver(t, e.runMsg(restoreA))
	e.waitEntered(t)

	e.connect(t)
	if m := e.next(t); m.GetInventory() == nil {
		t.Fatalf("got %v, want the inventory first", m)
	}
	if m := e.next(t); m.GetRunResult().GetRunId() != run.GetRunId() {
		t.Fatalf("got %v, want the buffered run result", m)
	}
	if m := e.next(t); !proto.Equal(m.GetRestoreResult(), buffered) {
		t.Fatalf("got %v, want the buffered restore result", m)
	}
	e.expectInFlight(t, restoreA)

	e.release()
	e.expectRun(t, restoreA)
	e.quiet(t)
}

func TestRestoreAckClearsOutbox(t *testing.T) {
	e := newRestoreSessionEnv(t)
	for _, id := range []string{restoreA, restoreB} {
		if err := e.outbox.Put(restoreResult(id, sessionT0)); err != nil {
			t.Fatal(err)
		}
	}
	ack := func(id string) *agentpb.HubMessage {
		return &agentpb.HubMessage{Body: &agentpb.HubMessage_RestoreAck{RestoreAck: &agentpb.RestoreAck{RestoreId: id}}}
	}
	e.deliver(t, ack(restoreA))
	e.deliver(t, ack("../not-an-id")) // logged, keeps the session
	if ids := restorePendingIDs(t, e.outbox); !slices.Equal(ids, []string{restoreB}) {
		t.Errorf("pending = %v, want [%s]", ids, restoreB)
	}
	if !strings.Contains(e.log.String(), "level=WARN") {
		t.Errorf("the bad ack was not logged:\n%s", e.log.String())
	}
}

func TestSessionIgnoresRestoresWithoutHandler(t *testing.T) {
	e := newRestoreSessionEnv(t)
	e.sess.Restores = nil
	e.connect(t)
	e.expectInFlight(t)
	e.deliver(t, e.planMsg(restoreA))
	e.deliver(t, e.runMsg(restoreB))
	e.quiet(t)
	if n := e.handled.Load(); n != 0 {
		t.Errorf("handled %d restores without a handler", n)
	}
	if got := strings.Count(e.log.String(), "level=WARN"); got != 2 {
		t.Errorf("logged %d warnings, want 2:\n%s", got, e.log.String())
	}
}

// TestSessionRestoreEndsWithRootContext: agent shutdown cancels a running
// restore, and its result is still buffered for the next start.
func TestSessionRestoreEndsWithRootContext(t *testing.T) {
	e := newRestoreSessionEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	e.sess.Context = ctx
	e.deliver(t, e.runMsg(restoreA))
	e.waitEntered(t)
	cancel()
	e.sess.Wait()
	r, ok, err := e.outbox.Get(restoreA)
	if err != nil || !ok || r.GetOk() || !strings.HasPrefix(r.GetError(), shutdownPrefix) || !strings.Contains(r.GetError(), "context canceled") {
		t.Errorf("buffered %v, %v, %v; want the cancelled result", r, ok, err)
	}
	if ids := e.sess.restoresInFlight(); len(ids) != 0 {
		t.Errorf("restores in flight after the cancelled run = %v, want none", ids)
	}
}
