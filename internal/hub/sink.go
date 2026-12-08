package hub

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

// inventorySink is the part of *Inventory the sink uses.
type inventorySink interface {
	Seen(ctx context.Context, agentID uuid.UUID, version string, at time.Time) error
	Inventory(ctx context.Context, agentID uuid.UUID, inv *agentpb.Inventory) error
}

// policySink is the part of *PolicyPusher the sink uses.
type policySink interface {
	OnConnect(ctx context.Context, agentID uuid.UUID) error
	PolicyAck(ctx context.Context, agentID uuid.UUID, revision string) error
}

// runSink is the part of *runs.Service the sink uses.
type runSink interface {
	RunStarted(ctx context.Context, agentID uuid.UUID, m *agentpb.RunStarted) error
	RunResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RunResult) error
}

// Sink is the hub's stream sink (hubrpc.Sink): it routes what agents report
// to the service that owns it.
type Sink struct {
	Inventories inventorySink
	Policies    policySink
	Runs        runSink
}

// Seen records a heartbeat.
func (s *Sink) Seen(ctx context.Context, agentID uuid.UUID, version string, at time.Time) error {
	return s.Inventories.Seen(ctx, agentID, version, at)
}

// Inventory stores the agent's job inventory.
func (s *Sink) Inventory(ctx context.Context, agentID uuid.UUID, inv *agentpb.Inventory) error {
	return s.Inventories.Inventory(ctx, agentID, inv)
}

// RunStarted records a running run.
func (s *Sink) RunStarted(ctx context.Context, agentID uuid.UUID, m *agentpb.RunStarted) error {
	return s.Runs.RunStarted(ctx, agentID, m)
}

// RunResult stores a finished run.
func (s *Sink) RunResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RunResult) error {
	return s.Runs.RunResult(ctx, agentID, m)
}

// PolicyAck records the policy revision the agent applied.
func (s *Sink) PolicyAck(ctx context.Context, agentID uuid.UUID, revision string) error {
	return s.Policies.PolicyAck(ctx, agentID, revision)
}

// OnConnect pushes the current policy to a newly connected agent.
func (s *Sink) OnConnect(ctx context.Context, agentID uuid.UUID) error {
	return s.Policies.OnConnect(ctx, agentID)
}
