package hubrpc

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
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
