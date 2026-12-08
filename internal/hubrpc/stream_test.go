package hubrpc

import (
	"context"
	"crypto/tls"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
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
	fail       string // method name that returns an error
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

func (f *fakeSink) OnConnect(_ context.Context, id uuid.UUID) error {
	f.connects <- id
	return f.err("OnConnect")
}

// streamEnv is an env serving the real stream handler.
type streamEnv struct {
	*env
	reg  *Registry
	sink *fakeSink
	id   uuid.UUID
	cert tls.Certificate
}

func newStreamEnv(t *testing.T, sink Sink) *streamEnv {
	t.Helper()
	e := newEnv(t)
	reg := NewRegistry()
	fs, _ := sink.(*fakeSink)
	e.sw.set(NewStreamHandler(reg, sink, time.Now))
	e.enr.SetRevokeHook(reg.Cut)
	_, resp, cert := e.enrolled(t, "web-1")
	return &streamEnv{env: e, reg: reg, sink: fs, id: uuid.MustParse(resp.GetAgentId()), cert: cert}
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
	r := NewRegistry()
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
	reg := NewRegistry()
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	inv := &hub.Inventory{DB: e.st.DB(), Now: time.Now}
	sink := &seenOnly{fakeSink: newFakeSink(), inv: inv}
	e.sw.set(NewStreamHandler(reg, sink, func() time.Time { return at }))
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
		})
	}
}
