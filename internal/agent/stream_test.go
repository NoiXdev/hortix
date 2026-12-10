package agent

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/hubrpc"
)

// failDial is a dialer that always fails.
func failDial(context.Context) (*grpc.ClientConn, error) { return nil, errors.New("hub down") }

func TestAgentReconnectBackoff(t *testing.T) {
	const s = time.Second
	tests := []struct {
		name   string
		jitter float64
		// sessionLen is how long each failed session takes, as seen by Now.
		sessionLen time.Duration // time each failed session takes (via Now)
		wantBases  []time.Duration
	}{
		{"no jitter", 0, 0, []time.Duration{1 * s, 2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s}},
		{"max jitter", 0.999999, 0, []time.Duration{1 * s, 2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s}},
		{"mid jitter", 0.5, 0, []time.Duration{1 * s, 2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s}},
		{"long sessions reset the backoff", 0, 61 * s, []time.Duration{1 * s, 1 * s, 1 * s}},
		{"session of exactly 60s does not reset", 0, 60 * s, []time.Duration{1 * s, 2 * s, 4 * s}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			clock := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
			var delays []time.Duration
			dial := func(context.Context) (*grpc.ClientConn, error) {
				clock = clock.Add(tc.sessionLen)
				return nil, errors.New("hub down")
			}
			opts := StreamOptions{
				Now:    func() time.Time { return clock },
				Jitter: func() float64 { return tc.jitter },
				Sleep: func(_ context.Context, d time.Duration) error {
					delays = append(delays, d)
					if len(delays) == len(tc.wantBases) {
						cancel()
					}
					return nil
				},
			}
			err := RunStream(ctx, dial, nopHandler{}, opts)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("RunStream = %v, want context.Canceled", err)
			}
			if len(delays) != len(tc.wantBases) {
				t.Fatalf("delays = %v, want %d of them", delays, len(tc.wantBases))
			}
			for i, base := range tc.wantBases {
				want := base - time.Duration(tc.jitter*0.5*float64(base))
				if delays[i] != want || delays[i] < base/2 || delays[i] > base {
					t.Errorf("delay %d = %v, want %v (within [%v, %v])", i, delays[i], want, base/2, base)
				}
			}
		})
	}
}

func TestRunStreamReturnsWhenSleepIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	opts := StreamOptions{Sleep: func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }}
	if err := RunStream(ctx, failDial, nopHandler{}, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunStream = %v", err)
	}
}

type nopHandler struct{}

func (nopHandler) OnConnect(func(*agentpb.AgentMessage) error) error { return nil }
func (nopHandler) OnMessage(*agentpb.HubMessage) error               { return nil }

// hubSink records heartbeats and lets the test push to the connected agent.
type hubSink struct {
	connects   chan uuid.UUID
	heartbeats chan string
	inventory  chan *agentpb.Inventory
}

func newHubSink() *hubSink {
	return &hubSink{connects: make(chan uuid.UUID, 8), heartbeats: make(chan string, 64), inventory: make(chan *agentpb.Inventory, 8)}
}

func (h *hubSink) Seen(_ context.Context, _ uuid.UUID, v string, _ time.Time) error {
	h.heartbeats <- v
	return nil
}

func (h *hubSink) Inventory(_ context.Context, _ uuid.UUID, inv *agentpb.Inventory) error {
	h.inventory <- inv
	return nil
}
func (h *hubSink) RunStarted(context.Context, uuid.UUID, *agentpb.RunStarted) error { return nil }
func (h *hubSink) RunResult(context.Context, uuid.UUID, *agentpb.RunResult) error   { return nil }
func (h *hubSink) PolicyAck(context.Context, uuid.UUID, string) error               { return nil }
func (h *hubSink) RestorePlanned(context.Context, uuid.UUID, *agentpb.RestorePlanned) error {
	return nil
}
func (h *hubSink) RestoreProgress(context.Context, uuid.UUID, *agentpb.RestoreProgress) error {
	return nil
}
func (h *hubSink) RestoreResult(context.Context, uuid.UUID, *agentpb.RestoreResult) error {
	return nil
}
func (h *hubSink) RestoresInFlight(context.Context, uuid.UUID, *agentpb.RestoresInFlight) error {
	return nil
}
func (h *hubSink) OnConnect(_ context.Context, id uuid.UUID) error {
	h.connects <- id
	return nil
}

// recHandler sends an inventory on connect and records pushed messages.
type recHandler struct {
	msgs   chan *agentpb.HubMessage
	failOn bool
}

func (r *recHandler) OnConnect(send func(*agentpb.AgentMessage) error) error {
	return send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Inventory{Inventory: &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{{Name: "blog"}}}}})
}

func (r *recHandler) OnMessage(m *agentpb.HubMessage) error {
	r.msgs <- m
	if r.failOn {
		return errors.New("handler refused")
	}
	return nil
}

func TestRunStreamSessionAndReconnect(t *testing.T) {
	sink := newHubSink()
	reg := hubrpc.NewRegistry(time.Now)
	h := newHubWith(t, hubrpc.NewStreamHandler(hubrpc.StreamDeps{Registry: reg, Sink: sink, Now: time.Now, Revoked: func(context.Context, uuid.UUID) (bool, error) { return false, nil }}))
	id, _ := h.enrolled(t, "alpha")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	rh := &recHandler{msgs: make(chan *agentpb.HubMessage, 8), failOn: true}
	dials := make(chan struct{}, 8)
	dial := func(ctx context.Context) (*grpc.ClientConn, error) {
		dials <- struct{}{}
		return Dial(ctx, hubAddr, id, h.dialer())
	}
	go func() {
		done <- RunStream(ctx, dial, rh, StreamOptions{
			Heartbeat: time.Millisecond, // clamped to 5s; the immediate first heartbeat is what the test sees
			Version:   "v-test",
			Sleep:     func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
		})
	}()

	select {
	case v := <-sink.heartbeats:
		if v != "v-test" {
			t.Fatalf("heartbeat version = %q", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no heartbeat")
	}
	select {
	case inv := <-sink.inventory:
		if inv.GetJobs()[0].GetName() != "blog" {
			t.Fatalf("inventory = %v", inv)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no inventory sent by OnConnect")
	}
	if err := reg.Push(id.AgentID(), &agentpb.HubMessage{Body: &agentpb.HubMessage_ResultAck{ResultAck: &agentpb.ResultAck{RunId: "r1"}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-rh.msgs:
		if m.GetResultAck().GetRunId() != "r1" {
			t.Fatalf("message = %v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnMessage not called")
	}
	// OnMessage failed, so the session ended and the loop dialled again (the
	// first dial is already queued).
	for n := 0; n < 2; {
		select {
		case <-dials:
			n++
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d dials", n)
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunStream = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunStream did not return after cancel")
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRunStreamLogsWhySessionsEnd(t *testing.T) {
	buf := &syncBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	opts := StreamOptions{
		Log: slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Sleep: func(context.Context, time.Duration) error {
			if n++; n == 2 {
				cancel()
			}
			return nil
		},
	}
	_ = RunStream(ctx, func(context.Context) (*grpc.ClientConn, error) { return nil, errors.New("tls: bad certificate") }, nopHandler{}, opts)
	got := buf.String()
	if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "tls: bad certificate") {
		t.Fatalf("no warn line with the cause:\n%s", got)
	}
}

func TestRunStreamLogsCancellationAtDebug(t *testing.T) {
	buf := &syncBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	dial := func(ctx context.Context) (*grpc.ClientConn, error) { cancel(); return nil, ctx.Err() }
	_ = RunStream(ctx, dial, nopHandler{}, StreamOptions{Log: slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	got := buf.String()
	if strings.Contains(got, "level=WARN") || !strings.Contains(got, "level=DEBUG") {
		t.Fatalf("cancellation not logged at debug only:\n%s", got)
	}
}
