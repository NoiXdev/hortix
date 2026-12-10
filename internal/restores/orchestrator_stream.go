package restores

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/notify"
)

// The stream side: what agents report about restores (hub.Sink forwards
// it). A message that matches no restore it may change is logged and
// dropped, never an error: an error ends the agent's stream. Messages may
// arrive before the agent's inventory on a new connection; nothing here
// depends on it.

// emitTimeout bounds queueing the notification of one restore.
const emitTimeout = 10 * time.Second

// Planned stores the agent's plan of a restore that is planning.
func (o *Orchestrator) Planned(ctx context.Context, agentID uuid.UUID, m *agentpb.RestorePlanned) error {
	err := o.Store.SetPlanned(ctx, agentID, m)
	if ignorable(err) {
		o.log().WarnContext(ctx, "restore plan ignored", "restore_id", m.GetRestoreId(), "agent_id", agentID.String(), "error", err)
		return nil
	}
	return err
}

// Progress adds a stage the agent reports to a running restore.
func (o *Orchestrator) Progress(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreProgress) error {
	err := o.Store.AddProgress(ctx, agentID, m)
	if ignorable(err) {
		o.log().DebugContext(ctx, "restore progress ignored", "restore_id", m.GetRestoreId(), "agent_id", agentID.String(), "error", err)
		return nil
	}
	return err
}

// Result stores the agent's result of a running restore and acknowledges
// it, also when the restore was final already (the agent's resend), so the
// agent drops it; the call that ended the restore notifies. A result for a
// restore the hub marked interrupted still ends it (the agent's result is
// the truth) and is notified under its own dedupe key, so the
// interruption's notification does not suppress it. A result for a
// restore that is not running yet is left with the agent, which resends
// it on its next connect; one for a restore the hub does not know is
// acknowledged, as nothing could ever take it.
func (o *Orchestrator) Result(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreResult) error {
	fin, err := o.Store.Finish(ctx, agentID, m)
	switch {
	case errors.Is(err, ErrState):
		o.log().WarnContext(ctx, "restore result for a restore that is not running; left with the agent",
			"restore_id", m.GetRestoreId(), "agent_id", agentID.String(), "error", err)
		return nil
	case errors.Is(err, ErrNotFound):
		o.log().WarnContext(ctx, "restore result for an unknown restore; dropped",
			"restore_id", m.GetRestoreId(), "agent_id", agentID.String())
	case err != nil:
		return err
	case fin.New && fin.FromInterrupted:
		// The hub gave the restore up on a reconnect, but the host went on
		// and ended it.
		o.log().WarnContext(ctx, "restore marked interrupted ended after all", "restore_id", fin.Restore.ID.String(),
			"agent_id", agentID.String(), "job", fin.Restore.Job, "state", string(fin.Restore.State))
		o.emitKey(ctx, fin.Restore, resultKey(fin.Restore.ID.String()))
	case fin.New:
		o.log().InfoContext(ctx, "restore ended", "restore_id", fin.Restore.ID.String(), "agent_id", agentID.String(),
			"job", fin.Restore.Job, "state", string(fin.Restore.State))
		o.emit(ctx, fin.Restore)
	}
	o.ack(ctx, agentID, m.GetRestoreId())
	return nil
}

// InFlight applies the agent's report of the restores it still has, sent
// on connect after its buffered results: a running restore it no longer
// has, from before this connection, ends interrupted and is notified; a
// plan it lost ends plan_failed. A report listing a final restore changes
// nothing.
func (o *Orchestrator) InFlight(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoresInFlight) error {
	connectedAt, ok := o.ConnectedAt(ctx, agentID)
	if !ok {
		o.log().WarnContext(ctx, "restores in flight from an agent without a connection; ignored", "agent_id", agentID.String())
		return nil
	}
	ended, err := o.Store.Interrupt(ctx, agentID, m.GetRestoreIds(), connectedAt)
	if err != nil {
		return err
	}
	o.lost(ctx, agentID, ended, "restore lost by its agent")
	return nil
}

// AgentRevoked ends the active restores of an agent that was just revoked
// and will never report again: a running one becomes interrupted and is
// notified, a planning one plan_failed. Planned restores stay; their
// agent is offline, so they cannot start.
func (o *Orchestrator) AgentRevoked(ctx context.Context, agentID uuid.UUID) error {
	ended, err := o.Store.Abandon(ctx, agentID)
	if err != nil {
		return fmt.Errorf("end the restores of revoked agent %s: %w", agentID, err)
	}
	o.lost(ctx, agentID, ended, "restore ended: its agent was revoked")
	return nil
}

// lost logs the restores of agentID that ended without the agent's result
// and notifies the interrupted ones.
func (o *Orchestrator) lost(ctx context.Context, agentID uuid.UUID, ended []Restore, msg string) {
	for _, r := range ended {
		o.log().WarnContext(ctx, msg, "restore_id", r.ID.String(), "agent_id", agentID.String(),
			"job", r.Job, "state", string(r.State))
		if r.State == StateInterrupted {
			o.emit(ctx, r)
		}
	}
}

// ack acknowledges the result of restore id to the agent. A failed ack is
// logged: the agent resends the result on its next connect, which changes
// nothing and is acknowledged then.
func (o *Orchestrator) ack(ctx context.Context, agentID uuid.UUID, id string) {
	msg := &agentpb.HubMessage{Body: &agentpb.HubMessage_RestoreAck{RestoreAck: &agentpb.RestoreAck{RestoreId: id}}}
	if err := o.Push(agentID, msg); err != nil {
		o.log().WarnContext(ctx, "restore result ack not delivered", "restore_id", id, "agent_id", agentID.String(), "error", err)
	}
}

// emit notifies restore_finished or restore_failed for final restore r,
// deduplicated per restore (see emitKey).
func (o *Orchestrator) emit(ctx context.Context, r Restore) {
	o.emitKey(ctx, r, "restore:"+r.ID.String())
}

// resultKey is the dedupe key of the result of restore id that arrived
// after the hub marked it interrupted, which was notified under
// restore:<id> already.
func resultKey(id string) string { return "restore:" + id + ":result" }

// emitKey notifies restore_finished or restore_failed for final restore r
// under dedupeKey. It runs detached from the stream (the result is stored,
// a resend is not new), bounded by emitTimeout and ended by Drain. A
// failure is logged.
func (o *Orchestrator) emitKey(ctx context.Context, r Restore, dedupeKey string) {
	if o.Notify == nil {
		return
	}
	kind := notify.KindRestoreFailed
	if r.State == StateFinished {
		kind = notify.KindRestoreFinished
	}
	ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), emitTimeout)
	defer cancel()
	if o.Drain != nil {
		stop := context.AfterFunc(o.Drain, cancel)
		defer stop()
		if o.Drain.Err() != nil {
			cancel()
		}
	}
	ev := notify.Event{Kind: kind, At: o.now(), AgentID: r.TargetAgentID, Job: r.Job, RunID: r.ID.String(), Error: r.Error}
	if err := o.Notify.Emit(ectx, ev, dedupeKey); err != nil {
		o.log().WarnContext(ctx, "notify restore", "restore_id", r.ID.String(), "error", err)
	}
}

// ignorable reports whether err is a report that matches no restore it may
// change.
func ignorable(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrState)
}
