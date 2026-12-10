package hub

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/runs"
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
	RunResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RunResult) (runs.Ingested, error)
}

// RestoreSink is the part of *restores.Orchestrator the sink uses: it
// stores what agents report about restores and acknowledges results.
type RestoreSink interface {
	Planned(ctx context.Context, agentID uuid.UUID, m *agentpb.RestorePlanned) error
	Progress(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreProgress) error
	Result(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreResult) error
	InFlight(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoresInFlight) error
}

// Sink is the hub's stream sink (hubrpc.Sink): it routes what agents report
// to the service that owns it.
type Sink struct {
	Inventories inventorySink
	Policies    policySink
	Runs        runSink
	// Restores receives the restore messages; without it they are dropped.
	Restores RestoreSink
	// Alerts, when set, hears of every newly stored final run. It handles
	// its own failures: they never reach the stream.
	Alerts Alerts
	// Drain, when set, ends alerting that outlives its stream: the hub
	// cancels it when its shutdown budget runs out. A stream that ends does
	// not end alerting; Drain does.
	Drain context.Context
}

// Alerts turns a newly stored final run into notifications
// (*notify.Service).
type Alerts interface {
	RunFinished(ctx context.Context, ing runs.Ingested)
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

// alertTimeout bounds alerting on one stored run.
const alertTimeout = 10 * time.Second

// RunResult stores a finished run and, once it is stored for the first
// time, tells Alerts about it. Alerting is detached from the stream's
// cancellation (the agent's resend of a stored run is not New, so an alert
// cut short by a disconnect would be lost), bounded by alertTimeout and
// ended by Drain.
func (s *Sink) RunResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RunResult) error {
	ing, err := s.Runs.RunResult(ctx, agentID, m)
	if err != nil {
		return err
	}
	if ing.New && s.Alerts != nil {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertTimeout)
		defer cancel()
		if s.Drain != nil {
			stop := context.AfterFunc(s.Drain, cancel)
			defer stop()
			if s.Drain.Err() != nil {
				cancel()
			}
		}
		s.Alerts.RunFinished(actx, ing)
	}
	return nil
}

// PolicyAck records the policy revision the agent applied.
func (s *Sink) PolicyAck(ctx context.Context, agentID uuid.UUID, revision string) error {
	return s.Policies.PolicyAck(ctx, agentID, revision)
}

// OnConnect pushes the current policy to a newly connected agent.
func (s *Sink) OnConnect(ctx context.Context, agentID uuid.UUID) error {
	return s.Policies.OnConnect(ctx, agentID)
}

// RestorePlanned stores an agent's plan of a restore.
func (s *Sink) RestorePlanned(ctx context.Context, agentID uuid.UUID, m *agentpb.RestorePlanned) error {
	if s.Restores == nil {
		return nil
	}
	return s.Restores.Planned(ctx, agentID, m)
}

// RestoreProgress stores a stage of a running restore.
func (s *Sink) RestoreProgress(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreProgress) error {
	if s.Restores == nil {
		return nil
	}
	return s.Restores.Progress(ctx, agentID, m)
}

// RestoreResult stores the result of a restore; Restores acknowledges it.
func (s *Sink) RestoreResult(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreResult) error {
	if s.Restores == nil {
		return nil
	}
	return s.Restores.Result(ctx, agentID, m)
}

// RestoresInFlight ends the restores the reconnected agent lost.
func (s *Sink) RestoresInFlight(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoresInFlight) error {
	if s.Restores == nil {
		return nil
	}
	return s.Restores.InFlight(ctx, agentID, m)
}
