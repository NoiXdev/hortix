package hubrpc

import (
	"context"
	"errors"
	"log/slog"
	"strings"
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
