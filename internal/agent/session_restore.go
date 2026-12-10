package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
)

// Restore handling of the Session.
//
// Each RestorePlan and RestoreRun is handled on its own goroutine under the
// Session's Context, so a restore never blocks the receive goroutine and
// outlives the hub session it was asked in. The message, with its age
// identity, is held only by that goroutine and dropped when it ends; it is
// never logged.
//
// A restore id is in flight from its RestoreRun until its result is
// buffered. A RestoreRun delivered again (a push retry or a reconnect) is
// ignored while its restore is in flight and answered with the buffered
// result after it, so a restore runs once. The result leaves the
// RestoreOutbox when the hub acknowledges it; a RestoreRun for a restore
// that ended or was acknowledged in this process is never run again, and
// one whose buffered result cannot be read is answered with a failure.
//
// When Context ends (agent shutdown), a restore that has not reached the
// stop stage is cancelled at once: nothing on the host has changed. One
// that has may finish its write phase for restoreDrain, so a routine
// restart does not truncate the volume or database being written. Progress
// is sent from a separate goroutine and coalesced, so a stalled stream
// never slows a restore.

const (
	// restoreDrain is how long a restore in its write phase may run on
	// after the agent started shutting down; the deploy files give the
	// agent a 2 minute stop grace period.
	restoreDrain = 90 * time.Second
	// shutdownPrefix starts the error of a restore that shutdown cancelled.
	shutdownPrefix = "the agent shut down during the restore: "
)

// restoreCtx is the root context of the restores.
func (s *Session) restoreCtx() context.Context {
	if s.Context == nil {
		return context.Background()
	}
	return s.Context
}

// Wait waits until every restore goroutine has ended, so a restore that
// agent shutdown cancelled has buffered its result before the process exits.
// Call it once the stream has ended: OnMessage must not start a restore
// while Wait is waiting.
func (s *Session) Wait() { s.restores.Wait() }

// goRestore runs f on a goroutine Wait waits for.
func (s *Session) goRestore(f func(ctx context.Context)) {
	s.restores.Add(1)
	go func() {
		defer s.restores.Done()
		f(s.restoreCtx())
	}()
}

// planRestore plans m and sends the plan, bounded.
func (s *Session) planRestore(m *agentpb.RestorePlan) {
	if s.Restores == nil {
		s.log().Warn("session: restore requested, but this agent cannot restore", "restore_id", m.GetRestoreId())
		return
	}
	s.goRestore(func(ctx context.Context) {
		planned := s.Restores.Plan(ctx, m)
		msg := &agentpb.AgentMessage{Body: &agentpb.AgentMessage_RestorePlanned{RestorePlanned: planned}}
		if err := s.sendBounded(msg); err != nil {
			s.log().Warn("session: send restore plan", "restore_id", m.GetRestoreId(), "err", err)
		}
	})
}

// runRestore runs m once: it claims the restore id on the receive goroutine,
// so a second delivery of m sees the claim, and does the rest on a restore
// goroutine.
func (s *Session) runRestore(m *agentpb.RestoreRun) {
	id := m.GetRestoreId()
	if s.Restores == nil || s.RestoreOutbox == nil {
		s.log().Warn("session: restore requested, but this agent cannot restore", "restore_id", id)
		return
	}
	if err := checkRestoreID(id); err != nil {
		s.log().Warn("session: restore refused", "err", err)
		return
	}
	s.mu.Lock()
	if s.restoring[id] {
		s.mu.Unlock()
		s.log().Info("session: restore already running; request ignored", "restore_id", id)
		return
	}
	if s.restoring == nil {
		s.restoring = map[string]bool{}
	}
	s.restoring[id] = true
	s.mu.Unlock()

	s.goRestore(func(root context.Context) {
		stored, ok, err := s.RestoreOutbox.Get(id)
		switch {
		case err != nil:
			// Not run: a restore changes the host, and this one may have
			// run already. Get quarantined the file.
			s.log().Error("session: read buffered restore result; restore not run again", "restore_id", id, "err", err)
			now := timestamppb.New(s.clock().Now())
			s.finishRestore(&agentpb.RestoreResult{RestoreId: id, Error: errUnreadableResult, StartedAt: now, FinishedAt: now}, nil)
		case ok:
			s.endRestore(id)
			s.log().Info("session: restore already finished; result sent again", "restore_id", id)
			s.sendRestoreResult(stored)
		case s.hasFinished(id):
			s.endRestore(id)
			s.log().Warn("session: restore already finished and acknowledged; request ignored", "restore_id", id)
		default:
			res, progress := s.execRestore(root, m)
			s.finishRestore(res, progress)
		}
	})
}

// errUnreadableResult answers a RestoreRun whose buffered result cannot be
// read.
const errUnreadableResult = "the stored result could not be read; check the host"

// execRestore runs m under a context that the end of root does not cancel
// directly: a restoreGuard cancels it at once while no container has been
// stopped, and only after restoreDrain once the restore writes. A restore
// that shutdown cancelled before it returned says so in its error; one that
// failed on its own while the agent began shutting down does not. The returned progress sender
// still holds the last stage.
func (s *Session) execRestore(root context.Context, m *agentpb.RestoreRun) (*agentpb.RestoreResult, *progressSender) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(root))
	defer cancel()
	g := &restoreGuard{cancel: cancel}
	done, guarded := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(guarded)
		s.guardRestore(root, m.GetRestoreId(), g, done)
	}()
	progress := s.startProgress(m.GetRestoreId())
	res := s.Restores.Run(ctx, m, func(stage, detail string) {
		g.reached(stage)
		progress.report(stage, detail)
	})
	g.returned()
	close(done)
	<-guarded
	if g.cancelledByShutdown() && !res.GetOk() {
		res.Error = shutdownPrefix + res.GetError()
	}
	return res, progress
}

// guardRestore cancels the restore of g when root ends: at once before its
// write phase, else when restoreDrain has passed. It returns when done is
// closed (the restore returned) or after cancelling.
func (s *Session) guardRestore(root context.Context, id string, g *restoreGuard, done <-chan struct{}) {
	select {
	case <-done:
		return
	case <-root.Done():
	}
	switch g.cancelUnlessWriting() {
	case shutdownTooLate:
		return
	case shutdownCancelled:
		s.log().Warn("session: agent shutting down; restore cancelled before any change", "restore_id", id)
		return
	case shutdownDrain:
	}
	s.log().Warn("session: agent shutting down; letting the restore finish its write phase", "restore_id", id, "drain", restoreDrain)
	select {
	case <-done:
	case <-s.clock().After(restoreDrain):
		if g.cancelNow() {
			s.log().Error("session: restore did not finish within the drain; cancelled", "restore_id", id)
		}
	}
}

// finishRestore buffers res, flushes the restore's progress (nil: none),
// ends the restore and sends res.
func (s *Session) finishRestore(res *agentpb.RestoreResult, progress *progressSender) {
	id := res.GetRestoreId()
	if err := s.RestoreOutbox.Put(res); err != nil {
		// Sent anyway: unbuffered, it can only be lost if this send
		// fails too, and the hub then marks the restore interrupted.
		s.log().Error("session: buffer restore result", "restore_id", id, "ok", res.GetOk(), "err", err)
	}
	if progress != nil {
		progress.stop()
	}
	s.endRestore(id)
	s.sendRestoreResult(res)
}

// endRestore clears the claim on restore id and remembers it as finished.
func (s *Session) endRestore(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.restoring, id)
	s.markFinishedLocked(id)
}

func (s *Session) markFinishedLocked(id string) {
	if s.finished == nil {
		s.finished = map[string]bool{}
	}
	s.finished[id] = true
}

func (s *Session) hasFinished(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finished[id]
}

func (s *Session) sendRestoreResult(r *agentpb.RestoreResult) {
	if err := s.sendBounded(restoreResultMessage(r)); err != nil && !errors.Is(err, errNotConnected) {
		s.log().Warn("session: send restore result; it stays buffered", "restore_id", r.GetRestoreId(), "err", err)
	}
}

func restoreResultMessage(r *agentpb.RestoreResult) *agentpb.AgentMessage {
	return &agentpb.AgentMessage{Body: &agentpb.AgentMessage_RestoreResult{RestoreResult: r}}
}

// ackRestore drops the acknowledged result of restore id. The id is
// remembered as finished first, so a RestoreRun retry that comes while the
// result is being removed is not run again.
func (s *Session) ackRestore(id string) {
	if s.RestoreOutbox == nil {
		return
	}
	if err := checkRestoreID(id); err != nil {
		s.log().Warn("session: restore ack refused", "err", err)
		return
	}
	s.mu.Lock()
	s.markFinishedLocked(id)
	s.mu.Unlock()
	if err := s.RestoreOutbox.Ack(id); err != nil {
		s.log().Warn("session: drop acknowledged restore result", "restore_id", id, "err", err)
	}
}

// restoresInFlight returns the ids of the restores in flight, sorted.
func (s *Session) restoresInFlight() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.restoring))
}

// reportRestores sends every buffered restore result, oldest first, and
// then RestoresInFlight with restoring, even when it is empty: the hub marks
// a running restore that is in neither as interrupted. If the buffered
// results cannot be read, RestoresInFlight is not sent, so the hub does not
// interrupt a restore whose result is buffered; the next session reports.
func (s *Session) reportRestores(send func(*agentpb.AgentMessage) error, restoring []string) error {
	if s.RestoreOutbox != nil {
		pending, err := s.RestoreOutbox.Pending()
		if err != nil {
			s.log().Error("session: read buffered restore results; restores in flight not reported", "err", err)
			return nil
		}
		for _, r := range pending {
			if err := send(restoreResultMessage(r)); err != nil {
				return fmt.Errorf("send buffered restore result %s: %w", r.GetRestoreId(), err)
			}
		}
	}
	msg := &agentpb.AgentMessage{Body: &agentpb.AgentMessage_RestoresInFlight{RestoresInFlight: &agentpb.RestoresInFlight{RestoreIds: restoring}}}
	if err := send(msg); err != nil {
		return fmt.Errorf("send restores in flight: %w", err)
	}
	return nil
}
