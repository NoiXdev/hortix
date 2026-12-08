package hubrpc

import (
	"context"
	"errors"
	"io"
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
	// OnConnect runs once the stream is registered, so the sink may Push.
	OnConnect(ctx context.Context, agentID uuid.UUID) error
}

type streamHandler struct {
	reg  *Registry
	sink Sink
	now  func() time.Time
}

// NewStreamHandler returns the StreamHandler that registers each stream in
// reg, calls sink.OnConnect and dispatches agent messages to sink.
func NewStreamHandler(reg *Registry, sink Sink, now func() time.Time) StreamHandler {
	return &streamHandler{reg: reg, sink: sink, now: now}
}

type received struct {
	m   *agentpb.AgentMessage
	err error
}

// Serve runs one agent stream until the agent closes it, a Sink call fails or
// the registry supersedes or cuts it. The stream is deregistered on return.
func (h *streamHandler) Serve(ctx context.Context, a enroll.Agent, s agentpb.AgentService_AgentStreamServer) error {
	ls, ctx := h.reg.register(ctx, a.ID, s)
	defer h.reg.deregister(a.ID, ls)
	defer ls.cancel(nil)

	if err := h.sink.OnConnect(ctx, a.ID); err != nil {
		return errInternal()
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
				return errInternal()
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
		return ls.send(&agentpb.HubMessage{Body: &agentpb.HubMessage_ResultAck{ResultAck: &agentpb.ResultAck{RunId: b.RunResult.GetRunId()}}})
	case *agentpb.AgentMessage_PolicyAck:
		return h.sink.PolicyAck(ctx, id, b.PolicyAck.GetRevision())
	}
	return nil
}
