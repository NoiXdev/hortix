package hubrpc

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
)

// maxStreamsPerAgent bounds the live streams of one agent: an agent that
// reconnects before the hub noticed the old connection die briefly has two.
const maxStreamsPerAgent = 2

// ErrAgentOffline means the agent has no live stream.
var ErrAgentOffline = errors.New("agent offline")

var (
	errSuperseded = status.Error(codes.ResourceExhausted, "superseded by a newer stream")
	errRevoked    = status.Error(codes.Unauthenticated, "agent revoked")
)

// liveStream is one registered agent stream. gRPC's ServerStream.Send is not
// safe for concurrent use, so every hub-to-agent send goes through send.
type liveStream struct {
	srv    agentpb.AgentService_AgentStreamServer
	cancel context.CancelCauseFunc
	sendMu sync.Mutex
}

func (l *liveStream) send(m *agentpb.HubMessage) error {
	l.sendMu.Lock()
	defer l.sendMu.Unlock()
	return l.srv.Send(m)
}

// Registry tracks the live streams of agents: at most two per agent, oldest
// first.
type Registry struct {
	mu      sync.Mutex
	streams map[uuid.UUID][]*liveStream
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{streams: map[uuid.UUID][]*liveStream{}} }

// register adds a stream for the agent and returns it with a context that is
// cancelled (with a status error as cause) when the stream is superseded or
// cut. A third stream supersedes the oldest.
func (r *Registry) register(ctx context.Context, agentID uuid.UUID, srv agentpb.AgentService_AgentStreamServer) (*liveStream, context.Context) {
	ctx, cancel := context.WithCancelCause(ctx)
	l := &liveStream{srv: srv, cancel: cancel}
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
// the agent has no live stream.
func (r *Registry) Push(agentID uuid.UUID, m *agentpb.HubMessage) error {
	r.mu.Lock()
	live := r.streams[agentID]
	if len(live) == 0 {
		r.mu.Unlock()
		return ErrAgentOffline
	}
	newest := live[len(live)-1]
	r.mu.Unlock()
	if err := newest.send(m); err != nil {
		return fmt.Errorf("push to agent: %w", err)
	}
	return nil
}

// Online reports whether the agent has at least one live stream.
func (r *Registry) Online(agentID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.streams[agentID]) > 0
}

// Cut ends every live stream of the agent with Unauthenticated "agent
// revoked". The streams deregister themselves as their Serve returns.
func (r *Registry) Cut(agentID uuid.UUID) {
	r.mu.Lock()
	live := append([]*liveStream(nil), r.streams[agentID]...)
	r.mu.Unlock()
	for _, l := range live {
		l.cancel(errRevoked)
	}
}
