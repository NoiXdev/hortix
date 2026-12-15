package hubrpc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/delivery"
)

// maxStreamsPerAgent bounds the live streams of one agent: an agent that
// reconnects before the hub noticed the old connection die briefly has two.
const maxStreamsPerAgent = 2

// pushTimeout bounds one Push: an agent that stops reading fills its HTTP/2
// window and would block the send forever.
const pushTimeout = 10 * time.Second

// ErrPushTimeout means a Push timed out: delivery is unknown. It is the same
// value as delivery.ErrPushTimeout.
var ErrPushTimeout = delivery.ErrPushTimeout

// ErrAgentOffline means the agent has no live stream. It is the same value as
// delivery.ErrAgentOffline.
var ErrAgentOffline = delivery.ErrAgentOffline

var (
	errSuperseded = status.Error(codes.ResourceExhausted, "superseded by a newer stream")
	errRevoked    = status.Error(codes.Unauthenticated, "agent revoked")
	errNotReading = status.Error(codes.ResourceExhausted, "agent not reading")
)

// liveStream is one registered agent stream. gRPC's ServerStream.Send is not
// safe for concurrent use, so every hub-to-agent send goes through send.
type liveStream struct {
	srv    agentpb.AgentService_AgentStreamServer
	ctx    context.Context // the stream's context (cancelled on supersede, cut, end)
	cancel context.CancelCauseFunc
	sendMu sync.Mutex
	closed atomic.Bool // set once Serve is returning
	since  time.Time   // when the stream registered, at the registry's clock
}

// Send phases: a send is pending while it waits for sendMu, acquired once it
// owns the lock and is about to call Send, abandoned if the caller gave up
// first (the send then never touches the transport).
const (
	sendPending int32 = iota
	sendAcquired
	sendAbandoned
)

// send delivers m, serialised with the stream's other sends, and never blocks
// its caller beyond the stream's life or timeout. The Send runs on its own
// goroutine; the caller waits for its result, the stream context and a timer.
//
//   - nil or the Send's error: Send finished, even if the stream ended or the
//     timeout ran out by the time the caller looked.
//   - ErrAgentOffline: definitely not sent (stream closed or ended first).
//   - ErrPushTimeout: delivery unknown (the stream ended or the timeout ran
//     out while Send was still in flight). Only a send stuck inside Send for
//     timeout also cancels the stream ("agent not reading"); one that merely
//     waited for sendMu that long is abandoned without touching the stream.
//
// A Send blocked on a full window is released by the transport context, which
// gRPC cancels once Serve returns, so the goroutine ends with the stream.
func (l *liveStream) send(m *agentpb.HubMessage, timeout time.Duration) error {
	if l.closed.Load() {
		return ErrAgentOffline
	}
	var state atomic.Int32
	acquired := make(chan struct{})
	res := make(chan error, 1)
	go func() {
		l.sendMu.Lock()
		defer l.sendMu.Unlock()
		if l.closed.Load() || !state.CompareAndSwap(sendPending, sendAcquired) {
			res <- ErrAgentOffline
			return
		}
		close(acquired)
		res <- l.srv.Send(m)
	}()

	wait := time.NewTimer(timeout)
	defer wait.Stop()
	select {
	case err := <-res:
		return sendResult(err)
	case <-acquired:
	case <-l.ctx.Done():
		if state.CompareAndSwap(sendPending, sendAbandoned) {
			return ErrAgentOffline
		}
	case <-wait.C:
		if state.CompareAndSwap(sendPending, sendAbandoned) {
			return ErrPushTimeout
		}
	}

	// The goroutine owns the lock and is in (or past) Send. When the stream
	// ends or the timer fires, a Send that already finished still wins: select
	// picks among ready cases at random, and an agent that hangs up right after
	// receiving ends the stream as Send returns.
	stuck := time.NewTimer(timeout)
	defer stuck.Stop()
	select {
	case err := <-res:
		return sendResult(err)
	case <-l.ctx.Done():
		select {
		case err := <-res:
			return sendResult(err)
		default:
			return ErrPushTimeout
		}
	case <-stuck.C:
		select {
		case err := <-res:
			return sendResult(err)
		default:
			l.cancel(errNotReading)
			return ErrPushTimeout
		}
	}
}

func sendResult(err error) error {
	if err == nil || errors.Is(err, ErrAgentOffline) {
		return err
	}
	return fmt.Errorf("push to agent: %w", err)
}

// close makes every later send fail. It never waits for a send in flight: a
// send blocked on a stuck agent is only released by the transport context,
// which gRPC cancels once Serve returns.
func (l *liveStream) close() { l.closed.Store(true) }

// Registry tracks the live streams of agents: at most two per agent, oldest
// first.
type Registry struct {
	mu          sync.Mutex
	streams     map[uuid.UUID][]*liveStream
	now         func() time.Time
	pushTimeout time.Duration // bounds one Push; tests shorten it
}

// NewRegistry returns an empty registry that times stream registrations
// with now (nil means time.Now).
func NewRegistry(now func() time.Time) *Registry {
	if now == nil {
		now = time.Now
	}
	return &Registry{streams: map[uuid.UUID][]*liveStream{}, now: now, pushTimeout: pushTimeout}
}

// register adds a stream for the agent and returns it with a context that is
// cancelled (with a status error as cause) when the stream is superseded or
// cut, and carries the stream's registration (ConnectedAt). A third stream
// supersedes the oldest.
func (r *Registry) register(ctx context.Context, agentID uuid.UUID, srv agentpb.AgentService_AgentStreamServer) (*liveStream, context.Context) {
	since := r.now()
	ctx, cancel := context.WithCancelCause(context.WithValue(ctx, connectedAtKey{}, since))
	l := &liveStream{srv: srv, ctx: ctx, cancel: cancel, since: since}
	r.mu.Lock()
	live := append(r.streams[agentID], l)
	var dropped []*liveStream
	for len(live) > maxStreamsPerAgent {
		dropped = append(dropped, live[0])
		live = live[1:]
	}
	r.streams[agentID] = live
	r.mu.Unlock()
	for _, d := range dropped {
		d.cancel(errSuperseded)
	}
	return l, ctx
}

// deregister removes the stream; it is idempotent.
func (r *Registry) deregister(agentID uuid.UUID, l *liveStream) {
	r.mu.Lock()
	defer r.mu.Unlock()
	live := r.streams[agentID]
	for i, s := range live {
		if s == l {
			live = append(live[:i:i], live[i+1:]...)
			break
		}
	}
	if len(live) == 0 {
		delete(r.streams, agentID)
		return
	}
	r.streams[agentID] = live
}

// Push sends m to the agent's newest stream. It returns ErrAgentOffline when
// the message was definitely not sent (no live stream, or the stream closed or
// ended first) and ErrPushTimeout when delivery is unknown. It never blocks
// longer than twice the push timeout.
func (r *Registry) Push(agentID uuid.UUID, m *agentpb.HubMessage) error {
	r.mu.Lock()
	live := r.streams[agentID]
	if len(live) == 0 {
		r.mu.Unlock()
		return ErrAgentOffline
	}
	newest := live[len(live)-1]
	r.mu.Unlock()
	return newest.send(m, r.pushTimeout)
}

// Online reports whether the agent has at least one live stream.
func (r *Registry) Online(agentID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.streams[agentID]) > 0
}

// OnlineSince reports when the agent's newest live stream registered, and
// false when it has none. After a reconnect that is the new stream's
// registration, even while the old stream lingers.
func (r *Registry) OnlineSince(agentID uuid.UUID) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	live := r.streams[agentID]
	if len(live) == 0 {
		return time.Time{}, false
	}
	return live[len(live)-1].since, true
}

// connectedAtKey is the context key of a stream's registration time.
type connectedAtKey struct{}

// ConnectedAt returns when the stream whose context ctx is (a Sink call's
// ctx) registered, at the registry's clock; false outside a stream. Unlike
// OnlineSince it names the stream a message arrived on, not the agent's
// newest.
func ConnectedAt(ctx context.Context) (time.Time, bool) {
	t, ok := ctx.Value(connectedAtKey{}).(time.Time)
	return t, ok
}

// Cut removes every live stream of the agent from the registry, so no later
// Push reaches them, and ends them with Unauthenticated "agent revoked".
func (r *Registry) Cut(agentID uuid.UUID) {
	r.mu.Lock()
	live := r.streams[agentID]
	delete(r.streams, agentID)
	r.mu.Unlock()
	for _, l := range live {
		l.cancel(errRevoked)
	}
}
