package hubrpc

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/hub"
)

const wait = 5 * time.Second

// fakeSink records calls and can fail one of them.
type fakeSink struct {
	mu         sync.Mutex
	connects   chan uuid.UUID
	seen       []string
	inventory  []*agentpb.Inventory
	started    []*agentpb.RunStarted
	results    []*agentpb.RunResult
	acks       []string
	restores   []string    // "<method> <restore id>" of the restore messages
	inFlightAt []time.Time // ConnectedAt of each RestoresInFlight's context
	fail       string      // method name that returns an error
	failDetail string
	got        chan string // method name of every dispatched call
}

func newFakeSink() *fakeSink {
	return &fakeSink{connects: make(chan uuid.UUID, 16), got: make(chan string, 64)}
}

func (f *fakeSink) err(method string) error {
	if f.fail == method {
		return errors.New(f.failDetail)
	}
	return nil
}

func (f *fakeSink) Seen(_ context.Context, _ uuid.UUID, version string, _ time.Time) error {
	f.mu.Lock()
	f.seen = append(f.seen, version)
	f.mu.Unlock()
	f.got <- "Seen"
	return f.err("Seen")
}

func (f *fakeSink) Inventory(_ context.Context, _ uuid.UUID, inv *agentpb.Inventory) error {
	f.mu.Lock()
	f.inventory = append(f.inventory, inv)
	f.mu.Unlock()
	f.got <- "Inventory"
	return f.err("Inventory")
}

func (f *fakeSink) RunStarted(_ context.Context, _ uuid.UUID, m *agentpb.RunStarted) error {
	f.mu.Lock()
	f.started = append(f.started, m)
	f.mu.Unlock()
	f.got <- "RunStarted"
	return f.err("RunStarted")
}

func (f *fakeSink) RunResult(_ context.Context, _ uuid.UUID, m *agentpb.RunResult) error {
	f.mu.Lock()
	f.results = append(f.results, m)
	f.mu.Unlock()
	f.got <- "RunResult"
	return f.err("RunResult")
}

func (f *fakeSink) PolicyAck(_ context.Context, _ uuid.UUID, rev string) error {
	f.mu.Lock()
	f.acks = append(f.acks, rev)
	f.mu.Unlock()
	f.got <- "PolicyAck"
	return f.err("PolicyAck")
}

func (f *fakeSink) restore(method, id string) error {
	f.mu.Lock()
	f.restores = append(f.restores, method+" "+id)
	f.mu.Unlock()
	f.got <- method
	return f.err(method)
}

func (f *fakeSink) RestorePlanned(_ context.Context, _ uuid.UUID, m *agentpb.RestorePlanned) error {
	return f.restore("RestorePlanned", m.GetRestoreId())
}

func (f *fakeSink) RestoreProgress(_ context.Context, _ uuid.UUID, m *agentpb.RestoreProgress) error {
	return f.restore("RestoreProgress", m.GetRestoreId())
}

func (f *fakeSink) RestoreResult(_ context.Context, _ uuid.UUID, m *agentpb.RestoreResult) error {
	return f.restore("RestoreResult", m.GetRestoreId())
}

func (f *fakeSink) RestoresInFlight(ctx context.Context, _ uuid.UUID, m *agentpb.RestoresInFlight) error {
	at, ok := ConnectedAt(ctx)
	f.mu.Lock()
	if ok {
		f.inFlightAt = append(f.inFlightAt, at)
	}
	f.mu.Unlock()
	return f.restore("RestoresInFlight", strings.Join(m.GetRestoreIds(), ","))
}

func (f *fakeSink) OnConnect(_ context.Context, id uuid.UUID) error {
	f.connects <- id
	return f.err("OnConnect")
}

// streamEnv is an env serving the real stream handler.
type streamEnv struct {
	*env
	handler StreamHandler
	reg     *Registry
	sink    *fakeSink
	id      uuid.UUID
	cert    tls.Certificate
}

func newStreamEnv(t *testing.T, sink Sink) *streamEnv {
	t.Helper()
	e := newEnv(t)
	reg := NewRegistry(time.Now)
	fs, _ := sink.(*fakeSink)
	handler := NewStreamHandler(StreamDeps{Registry: reg, Sink: sink, Now: time.Now, Revoked: e.enr.Revoked, Log: slog.New(slog.NewTextHandler(e.log, nil))})
	e.sw.set(handler)
	e.enr.SetRevokeHook(func(_ context.Context, id uuid.UUID) { reg.Cut(id) })
	_, resp, cert := e.enrolled(t, "web-1")
	return &streamEnv{env: e, handler: handler, reg: reg, sink: fs, id: uuid.MustParse(resp.GetAgentId()), cert: cert}
}

func (se *streamEnv) open(t *testing.T) agentpb.AgentService_AgentStreamClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*wait)
	t.Cleanup(cancel)
	s, err := se.dial(t, se.cert).AgentStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// connected opens a stream and waits until the hub registered it.
func (se *streamEnv) connected(t *testing.T) agentpb.AgentService_AgentStreamClient {
	t.Helper()
	s := se.open(t)
	select {
	case <-se.sink.connects:
	case <-time.After(wait):
		t.Fatal("OnConnect not called")
	}
	return s
}

func recvAsync(s agentpb.AgentService_AgentStreamClient) <-chan error {
	ch := make(chan error, 1)
	go func() { _, err := s.Recv(); ch <- err }()
	return ch
}

func expectCode(t *testing.T, what string, ch <-chan error, code codes.Code, msg string) {
	t.Helper()
	select {
	case err := <-ch:
		if status.Code(err) != code || status.Convert(err).Message() != msg {
			t.Fatalf("%s: err = %v, want %v %q", what, err, code, msg)
		}
	case <-time.After(wait):
		t.Fatalf("%s: stream not ended", what)
	}
}

func TestPushOffline(t *testing.T) {
	r := NewRegistry(time.Now)
	id := uuid.New()
	if err := r.Push(id, &agentpb.HubMessage{}); !errors.Is(err, ErrAgentOffline) {
		t.Fatalf("Push = %v, want ErrAgentOffline", err)
	}
	if r.Online(id) {
		t.Error("Online for an unknown agent")
	}
	r.Cut(id) // must not panic
}

func TestRegistryThirdStreamSupersedesOldest(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	s1 := se.connected(t)
	end1 := recvAsync(s1)
	s2 := se.connected(t)
	end2 := recvAsync(s2)
	s3 := se.connected(t)

	expectCode(t, "oldest", end1, codes.ResourceExhausted, "superseded by a newer stream")
	select {
	case err := <-end2:
		t.Fatalf("second stream ended: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if !se.reg.Online(se.id) {
		t.Fatal("agent offline with two live streams")
	}

	// Push goes to the newest stream only.
	want := &agentpb.HubMessage{Body: &agentpb.HubMessage_ResultAck{ResultAck: &agentpb.ResultAck{RunId: "r1"}}}
	if err := se.reg.Push(se.id, want); err != nil {
		t.Fatal(err)
	}
	got, err := s3.Recv()
	if err != nil || got.GetResultAck().GetRunId() != "r1" {
		t.Fatalf("newest stream got %v, %v", got, err)
	}
	select {
	case err := <-end2:
		t.Fatalf("older stream received/ended: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRevokeCutsLiveStream(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	s := se.connected(t)
	end := recvAsync(s)
	if !se.reg.Online(se.id) {
		t.Fatal("not online")
	}
	if err := se.enr.Revoke(context.Background(), se.id); err != nil {
		t.Fatal(err)
	}
	expectCode(t, "revoked", end, codes.Unauthenticated, "agent revoked")
	deadline := time.Now().Add(wait)
	for se.reg.Online(se.id) {
		if time.Now().After(deadline) {
			t.Fatal("still online after revoke")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := se.reg.Push(se.id, &agentpb.HubMessage{}); !errors.Is(err, ErrAgentOffline) {
		t.Fatalf("Push after revoke = %v", err)
	}
}

func TestStreamDeregistersWhenItEnds(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	s := se.connected(t)
	if err := s.CloseSend(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(wait)
	for se.reg.Online(se.id) {
		if time.Now().After(deadline) {
			t.Fatal("still online after the agent closed the stream")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHeartbeatUpdatesLastSeen(t *testing.T) {
	e := newEnv(t)
	reg := NewRegistry(time.Now)
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	inv := &hub.Inventory{DB: e.st.DB(), Now: time.Now}
	sink := &seenOnly{fakeSink: newFakeSink(), inv: inv}
	e.sw.set(NewStreamHandler(StreamDeps{Registry: reg, Sink: sink, Now: func() time.Time { return at }, Revoked: e.enr.Revoked}))
	_, resp, cert := e.enrolled(t, "web-1")
	se := &streamEnv{env: e, reg: reg, sink: sink.fakeSink, id: uuid.MustParse(resp.GetAgentId()), cert: cert}

	s := se.connected(t)
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Heartbeat{Heartbeat: &agentpb.Heartbeat{Version: "v9", SentAt: timestamppb.New(at)}}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(wait)
	for {
		var last *int64
		var version string
		if err := e.st.DB().QueryRow(`SELECT last_seen_at, version FROM agents WHERE id = ?`, se.id.String()).Scan(&last, &version); err != nil {
			t.Fatal(err)
		}
		if last != nil && *last == at.UnixMilli() && version == "v9" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent row: last_seen_at=%v version=%q", last, version)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// seenOnly sends Seen to the real hub.Inventory and the rest to the fake.
type seenOnly struct {
	*fakeSink
	inv *hub.Inventory
}

func (s *seenOnly) Seen(ctx context.Context, id uuid.UUID, version string, at time.Time) error {
	return s.inv.Seen(ctx, id, version, at)
}

func TestStreamDispatchesMessages(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	s := se.connected(t)
	send := func(m *agentpb.AgentMessage) {
		t.Helper()
		if err := s.Send(m); err != nil {
			t.Fatal(err)
		}
	}
	send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Heartbeat{Heartbeat: &agentpb.Heartbeat{Version: "v1"}}})
	send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Inventory{Inventory: &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{{Name: "blog"}}}}})
	send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunStarted{RunStarted: &agentpb.RunStarted{RunId: "r1", Job: "blog"}}})
	send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_PolicyAck{PolicyAck: &agentpb.PolicyAck{Revision: "rev7"}}})
	send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: &agentpb.RunResult{RunId: "r1", Job: "blog"}}})
	for _, want := range []string{"Seen", "Inventory", "RunStarted", "PolicyAck", "RunResult"} {
		select {
		case got := <-se.sink.got:
			if got != want {
				t.Fatalf("dispatched %s, want %s", got, want)
			}
		case <-time.After(wait):
			t.Fatalf("%s not dispatched", want)
		}
	}
	// A successful RunResult is acknowledged.
	ack, err := s.Recv()
	if err != nil || ack.GetResultAck().GetRunId() != "r1" {
		t.Fatalf("ack = %v, %v", ack, err)
	}
	if se.sink.seen[0] != "v1" || se.sink.acks[0] != "rev7" || se.sink.inventory[0].GetJobs()[0].GetName() != "blog" {
		t.Errorf("sink saw %v %v %v", se.sink.seen, se.sink.acks, se.sink.inventory)
	}
}

// TestStreamDispatchesRestoreMessages: the agent's restore messages reach
// the sink in order; RestoresInFlight carries when its stream registered.
// The hub acknowledges restore results itself (the sink pushes RestoreAck),
// so the stream sends nothing back.
func TestStreamDispatchesRestoreMessages(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	s := se.connected(t)
	since, ok := se.reg.OnlineSince(se.id)
	if !ok {
		t.Fatal("agent not online")
	}
	msgs := []*agentpb.AgentMessage{
		{Body: &agentpb.AgentMessage_RestorePlanned{RestorePlanned: &agentpb.RestorePlanned{RestoreId: "p1"}}},
		{Body: &agentpb.AgentMessage_RestoreProgress{RestoreProgress: &agentpb.RestoreProgress{RestoreId: "r1", Stage: "download"}}},
		{Body: &agentpb.AgentMessage_RestoreResult{RestoreResult: &agentpb.RestoreResult{RestoreId: "r1", Ok: true}}},
		{Body: &agentpb.AgentMessage_RestoresInFlight{RestoresInFlight: &agentpb.RestoresInFlight{RestoreIds: []string{"r2", "r3"}}}},
	}
	for _, m := range msgs {
		if err := s.Send(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"RestorePlanned", "RestoreProgress", "RestoreResult", "RestoresInFlight"} {
		select {
		case got := <-se.sink.got:
			if got != want {
				t.Fatalf("dispatched %s, want %s", got, want)
			}
		case <-time.After(wait):
			t.Fatalf("%s not dispatched", want)
		}
	}
	se.sink.mu.Lock()
	defer se.sink.mu.Unlock()
	want := []string{"RestorePlanned p1", "RestoreProgress r1", "RestoreResult r1", "RestoresInFlight r2,r3"}
	if strings.Join(se.sink.restores, "|") != strings.Join(want, "|") {
		t.Errorf("sink saw %v, want %v", se.sink.restores, want)
	}
	if len(se.sink.inFlightAt) != 1 || !se.sink.inFlightAt[0].Equal(since) {
		t.Errorf("ConnectedAt in RestoresInFlight = %v, want %s", se.sink.inFlightAt, since)
	}
}

func TestSinkErrorEndsStreamInternal(t *testing.T) {
	const secret = "db-password-hunter2"
	tests := []struct {
		fail string
		msg  *agentpb.AgentMessage // nil: fails on connect
	}{
		{"OnConnect", nil},
		{"Seen", &agentpb.AgentMessage{Body: &agentpb.AgentMessage_Heartbeat{Heartbeat: &agentpb.Heartbeat{}}}},
		{"Inventory", &agentpb.AgentMessage{Body: &agentpb.AgentMessage_Inventory{Inventory: &agentpb.Inventory{}}}},
		{"RunStarted", &agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunStarted{RunStarted: &agentpb.RunStarted{}}}},
		{"RunResult", &agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: &agentpb.RunResult{RunId: "r1"}}}},
		{"PolicyAck", &agentpb.AgentMessage{Body: &agentpb.AgentMessage_PolicyAck{PolicyAck: &agentpb.PolicyAck{}}}},
	}
	for _, tc := range tests {
		t.Run(tc.fail, func(t *testing.T) {
			sink := newFakeSink()
			sink.fail, sink.failDetail = tc.fail, secret
			se := newStreamEnv(t, sink)
			s := se.open(t)
			if tc.msg != nil {
				if err := s.Send(tc.msg); err != nil {
					t.Fatal(err)
				}
			}
			_, err := s.Recv()
			if status.Code(err) != codes.Internal || status.Convert(err).Message() != "internal error" {
				t.Fatalf("err = %v, want Internal \"internal error\"", err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("status leaks the cause: %v", err)
			}
			logged := se.log.String()
			for _, want := range []string{"level=ERROR", secret, "agent_id=" + se.id.String()} {
				if !strings.Contains(logged, want) {
					t.Errorf("server log lacks %q:\n%s", want, logged)
				}
			}
		})
	}
}

// windowHandler revokes the agent after authentication but before the inner
// handler registers the stream: the window Registry.Cut cannot see.
type windowHandler struct {
	inner StreamHandler
	enr   interface {
		Revoke(context.Context, uuid.UUID) error
	}
}

func (w windowHandler) Serve(ctx context.Context, a enroll.Agent, s agentpb.AgentService_AgentStreamServer) error {
	if err := w.enr.Revoke(ctx, a.ID); err != nil {
		return err
	}
	return w.inner.Serve(ctx, a, s)
}

func TestRevokeBetweenAuthAndRegisterIsCaught(t *testing.T) {
	sink := newFakeSink()
	se := newStreamEnv(t, sink)
	se.sw.set(windowHandler{inner: se.handler, enr: se.enr})
	s := se.open(t)
	_, err := s.Recv()
	if status.Code(err) != codes.Unauthenticated || status.Convert(err).Message() != "agent revoked" {
		t.Fatalf("err = %v, want Unauthenticated \"agent revoked\"", err)
	}
	select {
	case <-sink.connects:
		t.Fatal("OnConnect ran for a revoked agent")
	default:
	}
	deadline := time.Now().Add(wait)
	for se.reg.Online(se.id) {
		if time.Now().After(deadline) {
			t.Fatal("revoked stream still online")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRevokedLookupErrorEndsStreamInternal(t *testing.T) {
	e := newEnv(t)
	sink := newFakeSink()
	h := NewStreamHandler(StreamDeps{Registry: NewRegistry(time.Now), Sink: sink, Now: time.Now,
		Revoked: func(context.Context, uuid.UUID) (bool, error) { return false, errors.New("disk on fire") },
		Log:     slog.New(slog.NewTextHandler(e.log, nil))})
	e.sw.set(h)
	_, resp, cert := e.enrolled(t, "web-1")
	se := &streamEnv{env: e, sink: sink, id: uuid.MustParse(resp.GetAgentId()), cert: cert}
	_, err := se.open(t).Recv()
	if status.Code(err) != codes.Internal || strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(e.log.String(), "disk on fire") || !strings.Contains(e.log.String(), "level=ERROR") {
		t.Errorf("cause not logged:\n%s", e.log.String())
	}
	select {
	case <-sink.connects:
		t.Fatal("OnConnect ran after a failed re-check")
	default:
	}
}

func TestNewStreamHandlerPanicsWithoutDeps(t *testing.T) {
	full := StreamDeps{Registry: NewRegistry(time.Now), Sink: newFakeSink(), Revoked: func(context.Context, uuid.UUID) (bool, error) { return false, nil }}
	tests := []struct {
		name string
		mut  func(*StreamDeps)
	}{
		{"no registry", func(d *StreamDeps) { d.Registry = nil }},
		{"no sink", func(d *StreamDeps) { d.Sink = nil }},
		{"no revoked", func(d *StreamDeps) { d.Revoked = nil }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := full
			tc.mut(&d)
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			NewStreamHandler(d)
		})
	}
}

// fakeServer is a stream whose sends are counted.
type fakeServer struct {
	agentpb.AgentService_AgentStreamServer
	sent  atomic.Int32
	delay time.Duration // each Send takes this long but completes
}

func (f *fakeServer) Send(*agentpb.HubMessage) error {
	time.Sleep(f.delay)
	f.sent.Add(1)
	return nil
}

func TestPushAfterCutIsOffline(t *testing.T) {
	r := NewRegistry(time.Now)
	id := uuid.New()
	srv := &fakeServer{}
	r.register(context.Background(), id, srv)
	if err := r.Push(id, &agentpb.HubMessage{}); err != nil {
		t.Fatal(err)
	}
	r.Cut(id)
	// No Serve is running to deregister the stream: Cut itself must.
	if err := r.Push(id, &agentpb.HubMessage{}); !errors.Is(err, ErrAgentOffline) {
		t.Fatalf("Push after Cut = %v, want ErrAgentOffline", err)
	}
	if r.Online(id) {
		t.Error("Online after Cut")
	}
	if n := srv.sent.Load(); n != 1 {
		t.Errorf("sends = %d, want 1", n)
	}
}

func TestSendAfterCloseIsOffline(t *testing.T) {
	r := NewRegistry(time.Now)
	id := uuid.New()
	srv := &fakeServer{}
	ls, _ := r.register(context.Background(), id, srv)
	ls.close()
	if err := ls.send(&agentpb.HubMessage{}, time.Second); !errors.Is(err, ErrAgentOffline) {
		t.Fatalf("send on a closed stream = %v, want ErrAgentOffline", err)
	}
	if srv.sent.Load() != 0 {
		t.Error("closed stream still sent")
	}
}

// doneHandler reports how Serve ended.
type doneHandler struct {
	inner StreamHandler
	done  chan error
}

func (d doneHandler) Serve(ctx context.Context, a enroll.Agent, s agentpb.AgentService_AgentStreamServer) error {
	err := d.inner.Serve(ctx, a, s)
	d.done <- err
	return err
}

// fillWindow pushes 1 MiB policies to an agent that never reads until one
// Push blocks, and returns a channel with that Push's result.
func fillWindow(t *testing.T, se *streamEnv) <-chan error {
	t.Helper()
	payload := make([]byte, 1<<20)
	blocked := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		for {
			ch := make(chan error, 1)
			go func() {
				ch <- se.reg.Push(se.id, &agentpb.HubMessage{Body: &agentpb.HubMessage_Policy{Policy: &agentpb.Policy{Payload: payload}}})
			}()
			select {
			case err := <-ch:
				if err != nil {
					result <- err
					close(blocked)
					return
				}
			case <-time.After(500 * time.Millisecond):
				close(blocked)
				result <- <-ch
				return
			}
		}
	}()
	select {
	case <-blocked:
	case <-time.After(20 * time.Second):
		t.Fatal("no Push ever blocked")
	}
	return result
}

func TestCutEndsStreamWithBlockedPush(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	dh := doneHandler{inner: se.handler, done: make(chan error, 1)}
	se.sw.set(dh)
	_ = se.connected(t) // never Recv
	fillWindow(t, se)
	se.reg.Cut(se.id)
	select {
	case err := <-dh.done:
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("Serve returned %v, want Unauthenticated", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return within 5s of Cut: stuck behind a blocked Send")
	}
}

func TestPushTimesOutOnStuckAgent(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	se.reg.pushTimeout = 300 * time.Millisecond
	dh := doneHandler{inner: se.handler, done: make(chan error, 1)}
	se.sw.set(dh)
	_ = se.connected(t) // never Recv
	result := fillWindow(t, se)
	select {
	case err := <-result:
		if !errors.Is(err, ErrPushTimeout) {
			t.Fatalf("blocked Push = %v, want ErrPushTimeout", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Push did not time out")
	}
	select {
	case err := <-dh.done:
		if status.Code(err) != codes.ResourceExhausted || status.Convert(err).Message() != "agent not reading" {
			t.Fatalf("Serve returned %v, want ResourceExhausted \"agent not reading\"", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not end after the Push timeout")
	}
}

func TestCutEndsStreamBlockedInResultAck(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	dh := doneHandler{inner: se.handler, done: make(chan error, 1)}
	se.sw.set(dh)
	s := se.connected(t) // never Recv
	fillWindow(t, se)
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: &agentpb.RunResult{RunId: "r1"}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-se.sink.got:
	case <-time.After(wait):
		t.Fatal("RunResult not dispatched")
	}
	time.Sleep(200 * time.Millisecond) // let Serve reach its ResultAck send
	se.reg.Cut(se.id)
	select {
	case err := <-dh.done:
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("Serve returned %v, want Unauthenticated", err)
		}
	case <-time.After(wait):
		t.Fatal("Serve stuck after Cut: handler blocked in its own ResultAck send")
	}
}

func TestQueuedPushesDoNotCancelHealthyStream(t *testing.T) {
	r := NewRegistry(time.Now)
	r.pushTimeout = 200 * time.Millisecond
	id := uuid.New()
	srv := &fakeServer{delay: 150 * time.Millisecond} // slow but completing
	_, ctx := r.register(context.Background(), id, srv)
	errs := make(chan error, 4)
	for range 4 {
		go func() { errs <- r.Push(id, &agentpb.HubMessage{}) }()
	}
	var timeouts int
	for range 4 {
		switch err := <-errs; {
		case err == nil:
		case errors.Is(err, ErrPushTimeout):
			timeouts++
		default:
			t.Fatalf("Push = %v", err)
		}
	}
	if timeouts == 0 {
		t.Error("no Push timed out while queued; the test does not exercise the wait bound")
	}
	if ctx.Err() != nil {
		t.Fatalf("a Push that only waited cancelled the stream: %v", context.Cause(ctx))
	}
	if !r.Online(id) {
		t.Error("stream no longer registered")
	}
}

// TestResultAckTimeoutKeepsStream: a ResultAck that waited out the push
// timeout behind other sends (the stream itself is healthy) must not end the
// stream; the result is stored and the agent re-sends it from its outbox.
func TestResultAckTimeoutKeepsStream(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	se.reg.pushTimeout = 200 * time.Millisecond
	s := se.connected(t)

	// Hold the stream's send lock so the ack can only time out while queued.
	se.reg.mu.Lock()
	ls := se.reg.streams[se.id][0]
	se.reg.mu.Unlock()
	ls.sendMu.Lock()
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: &agentpb.RunResult{RunId: "r1"}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-se.sink.got:
	case <-time.After(wait):
		t.Fatal("RunResult not dispatched")
	}
	deadline := time.Now().Add(wait)
	for !strings.Contains(se.log.String(), "level=WARN") {
		if time.Now().After(deadline) {
			ls.sendMu.Unlock()
			t.Fatalf("no warning for the undelivered ack:\n%s", se.log.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	ls.sendMu.Unlock()

	// The stream lives on: the next message is dispatched.
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Heartbeat{Heartbeat: &agentpb.Heartbeat{Version: "v2"}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-se.sink.got:
		if got != "Seen" {
			t.Fatalf("dispatched %s, want Seen", got)
		}
	case <-time.After(wait):
		t.Fatalf("stream ended after the ack timed out:\n%s", se.log.String())
	}
	if !se.reg.Online(se.id) {
		t.Error("agent offline after the ack timed out")
	}
	logged := se.log.String()
	for _, want := range []string{"agent_id=" + se.id.String(), "run_id=r1"} {
		if !strings.Contains(logged, want) {
			t.Errorf("warning lacks %q:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, "level=ERROR") {
		t.Errorf("ack timeout logged as an error:\n%s", logged)
	}
}

// TestOnlineSince: an agent is online since its newest live stream
// registered, at the registry's clock.
func TestOnlineSince(t *testing.T) {
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	now := t1
	r := NewRegistry(func() time.Time { return now })
	id := uuid.New()
	if _, ok := r.OnlineSince(id); ok {
		t.Fatal("OnlineSince of an agent without a stream: online")
	}
	first, _ := r.register(context.Background(), id, &fakeServer{})
	if got, ok := r.OnlineSince(id); !ok || !got.Equal(t1) {
		t.Fatalf("OnlineSince = %s, %v; want %s, true", got, ok, t1)
	}
	now = t1.Add(time.Minute)
	if got, _ := r.OnlineSince(id); !got.Equal(t1) {
		t.Errorf("OnlineSince moved with the clock to %s", got)
	}
	// A reconnect before the old stream ended: the newest stream counts.
	second, _ := r.register(context.Background(), id, &fakeServer{})
	if got, ok := r.OnlineSince(id); !ok || !got.Equal(t1.Add(time.Minute)) {
		t.Errorf("OnlineSince with two streams = %s, %v; want %s", got, ok, t1.Add(time.Minute))
	}
	r.deregister(id, first)
	if got, ok := r.OnlineSince(id); !ok || !got.Equal(t1.Add(time.Minute)) {
		t.Errorf("OnlineSince after the old stream ended = %s, %v; want %s", got, ok, t1.Add(time.Minute))
	}
	r.deregister(id, second)
	if _, ok := r.OnlineSince(id); ok {
		t.Error("OnlineSince after the last stream ended: online")
	}
}
