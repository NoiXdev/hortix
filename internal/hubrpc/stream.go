package hubrpc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/enroll"
)

// Sink receives what agents report over their streams. An error from any
// method ends the stream with codes.Internal; the agent reconnects and
// resends what is unacknowledged.
type Sink interface {
	Seen(ctx context.Context, agentID uuid.UUID, version string, at time.Time) error
	Inventory(ctx context.Context, agentID uuid.UUID, inv *agentpb.Inventory) error
	RunStarted(ctx context.Context, agentID uuid.UUID, m *agentpb.RunStarted) error
	RunResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RunResult) error
	PolicyAck(ctx context.Context, agentID uuid.UUID, revision string) error
	// The restore messages. The sink acknowledges a RestoreResult itself
	// (RestoreAck), as only it knows whether the result may be dropped.
	// The ctx of RestoresInFlight carries its stream's ConnectedAt.
	RestorePlanned(ctx context.Context, agentID uuid.UUID, m *agentpb.RestorePlanned) error
	RestoreProgress(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreProgress) error
	RestoreResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreResult) error
	RestoresInFlight(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoresInFlight) error
	// OnConnect runs once the stream is registered, so the sink may Push.
	OnConnect(ctx context.Context, agentID uuid.UUID) error
}

// StreamDeps are the collaborators of the stream handler.
type StreamDeps struct {
	Registry *Registry
	Sink     Sink
	Now      func() time.Time
	// Revoked reports whether the agent is revoked (unknown counts as
	// revoked). Serve calls it after registering the stream.
	Revoked func(ctx context.Context, agentID uuid.UUID) (bool, error)
	// Log receives the causes of stream failures; nil discards.
	Log *slog.Logger
}

type streamHandler struct {
	reg     *Registry
	sink    Sink
	now     func() time.Time
	revoked func(ctx context.Context, agentID uuid.UUID) (bool, error)
	log     *slog.Logger
}

// NewStreamHandler returns the StreamHandler that registers each stream in
// d.Registry, calls d.Sink.OnConnect and dispatches agent messages to d.Sink.
// It panics if Registry, Sink or Revoked is nil.
func NewStreamHandler(d StreamDeps) StreamHandler {
	if d.Registry == nil || d.Sink == nil || d.Revoked == nil {
		panic("hubrpc: NewStreamHandler needs Registry, Sink and Revoked")
	}
	h := &streamHandler{reg: d.Registry, sink: d.Sink, now: d.Now, revoked: d.Revoked, log: d.Log}
	if h.now == nil {
		h.now = time.Now
	}
	if h.log == nil {
		h.log = slog.New(slog.DiscardHandler)
	}
	return h
}

type received struct {
	m   *agentpb.AgentMessage
	err error
}

// Serve runs one agent stream until the agent closes it, a Sink call fails or
// the registry supersedes or cuts it. The stream is deregistered and closed
// for sends on return.
//
// Revocation is re-checked after registering: a Revoke that committed after
// authentication but before registration called Cut on a registry that did
// not hold this stream yet.
func (h *streamHandler) Serve(ctx context.Context, a enroll.Agent, s agentpb.AgentService_AgentStreamServer) error {
	ls, ctx := h.reg.register(ctx, a.ID, s)
	defer h.reg.deregister(a.ID, ls)
	defer ls.cancel(nil)
	defer ls.close()

	revoked, err := h.revoked(ctx, a.ID)
	if err != nil {
		return h.fail(ctx, a.ID, "check agent revocation", err)
	}
	if revoked {
		return errRevoked
	}
	if err := h.sink.OnConnect(ctx, a.ID); err != nil {
		return h.fail(ctx, a.ID, "agent connect handler", err)
	}
	// Recv blocks until the transport ends it, so it runs on its own
	// goroutine and the loop can also react to supersede and cut.
	msgs := make(chan received)
	go func() {
		for {
			m, err := s.Recv()
			select {
			case msgs <- received{m, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return endError(ctx)
		case r := <-msgs:
			if errors.Is(r.err, io.EOF) {
				return nil
			}
			if r.err != nil {
				return r.err
			}
			if err := h.dispatch(ctx, a.ID, ls, r.m); err != nil {
				return h.fail(ctx, a.ID, "agent message handler", err, "message", fmt.Sprintf("%T", r.m.GetBody()))
			}
		}
	}
}

// endError is the status a stream ends with once its context is done: the
// cause set by the registry, else the transport's own cancellation.
func endError(ctx context.Context) error {
	if cause := context.Cause(ctx); cause != nil {
		if _, ok := status.FromError(cause); ok {
			return cause
		}
	}
	return status.FromContextError(ctx.Err()).Err()
}

// fail logs err server-side and returns the status for the agent. If the
// stream was ended by supersede, cut or the transport, that is the answer and
// the log is Debug; any other cause is logged at Error and the agent only
// sees a generic Internal.
func (h *streamHandler) fail(ctx context.Context, id uuid.UUID, msg string, err error, kv ...any) error {
	attrs := append([]slog.Attr{slog.String("agent_id", id.String()), slog.Any("error", err)}, toAttrs(kv)...)
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		h.log.LogAttrs(ctx, slog.LevelDebug, msg, attrs...)
		if ctx.Err() != nil {
			return endError(ctx)
		}
		return status.FromContextError(err).Err()
	}
	h.log.LogAttrs(ctx, slog.LevelError, msg, attrs...)
	return errInternal()
}

func errInternal() error { return status.Error(codes.Internal, "internal error") }

func (h *streamHandler) dispatch(ctx context.Context, id uuid.UUID, ls *liveStream, m *agentpb.AgentMessage) error {
	switch b := m.GetBody().(type) {
	case *agentpb.AgentMessage_Heartbeat:
		return h.sink.Seen(ctx, id, b.Heartbeat.GetVersion(), h.now())
	case *agentpb.AgentMessage_Inventory:
		return h.sink.Inventory(ctx, id, b.Inventory)
	case *agentpb.AgentMessage_RunStarted:
		return h.sink.RunStarted(ctx, id, b.RunStarted)
	case *agentpb.AgentMessage_RunResult:
		if err := h.sink.RunResult(ctx, id, b.RunResult); err != nil {
			return err
		}
		return h.ackResult(ctx, id, ls, b.RunResult.GetRunId())
	case *agentpb.AgentMessage_PolicyAck:
		return h.sink.PolicyAck(ctx, id, b.PolicyAck.GetRevision())
	case *agentpb.AgentMessage_RestorePlanned:
		return h.sink.RestorePlanned(ctx, id, b.RestorePlanned)
	case *agentpb.AgentMessage_RestoreProgress:
		return h.sink.RestoreProgress(ctx, id, b.RestoreProgress)
	case *agentpb.AgentMessage_RestoreResult:
		return h.sink.RestoreResult(ctx, id, b.RestoreResult)
	case *agentpb.AgentMessage_RestoresInFlight:
		return h.sink.RestoresInFlight(ctx, id, b.RestoresInFlight)
	}
	return nil
}

// ackResult acknowledges a stored result. An ack that timed out on a stream
// that is still alive (it only waited behind other sends) does not end the
// stream: the result is stored, and the agent re-sends it from its outbox on
// the next connect, which stores nothing new.
func (h *streamHandler) ackResult(ctx context.Context, id uuid.UUID, ls *liveStream, runID string) error {
	err := ls.send(&agentpb.HubMessage{Body: &agentpb.HubMessage_ResultAck{ResultAck: &agentpb.ResultAck{RunId: runID}}}, h.reg.pushTimeout)
	if errors.Is(err, ErrPushTimeout) && ctx.Err() == nil {
		h.log.LogAttrs(ctx, slog.LevelWarn, "result ack not delivered in time",
			slog.String("agent_id", id.String()), slog.String("run_id", runID), slog.Any("error", err))
		return nil
	}
	return err
}
