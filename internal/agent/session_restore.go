package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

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
// RestoreOutbox when the hub acknowledges it.

// restoreCtx is the context restores run under.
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

	s.goRestore(func(ctx context.Context) {
		stored, ok, err := s.RestoreOutbox.Get(id)
		if err != nil {
			// Not run: a restore changes the host, and this one may have
			// run already. The hub marks it interrupted on the next connect.
			s.endRestore(id)
			s.log().Error("session: read buffered restore result; request ignored", "restore_id", id, "err", err)
			return
		}
		if ok {
			s.endRestore(id)
			s.log().Info("session: restore already finished; result sent again", "restore_id", id)
			s.sendRestoreResult(stored)
			return
		}
		res := s.Restores.Run(ctx, m, s.restoreProgress(id))
		if err := s.RestoreOutbox.Put(res); err != nil {
			// Sent anyway: unbuffered, it can only be lost if this send
			// fails too, and the hub then marks the restore interrupted.
			s.log().Error("session: buffer restore result", "restore_id", id, "ok", res.GetOk(), "err", err)
		}
		s.endRestore(id)
		s.sendRestoreResult(res)
	})
}

// restoreProgress sends each stage of restore id, best effort: a stage that
// cannot be sent is not retried.
func (s *Session) restoreProgress(id string) func(stage, detail string) {
	return func(stage, detail string) {
		p := &agentpb.RestoreProgress{RestoreId: id, Stage: stage, Detail: detail, At: timestamppb.New(s.Restores.now())}
		err := s.sendBounded(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RestoreProgress{RestoreProgress: p}})
		if err != nil && !errors.Is(err, errNotConnected) {
			s.log().Warn("session: send restore progress", "restore_id", id, "stage", stage, "err", err)
		}
	}
}

func (s *Session) endRestore(id string) {
	s.mu.Lock()
	delete(s.restoring, id)
	s.mu.Unlock()
}

func (s *Session) sendRestoreResult(r *agentpb.RestoreResult) {
	if err := s.sendBounded(restoreResultMessage(r)); err != nil && !errors.Is(err, errNotConnected) {
		s.log().Warn("session: send restore result; it stays buffered", "restore_id", r.GetRestoreId(), "err", err)
	}
}

func restoreResultMessage(r *agentpb.RestoreResult) *agentpb.AgentMessage {
	return &agentpb.AgentMessage{Body: &agentpb.AgentMessage_RestoreResult{RestoreResult: r}}
}

// ackRestore drops the acknowledged result of restore id.
func (s *Session) ackRestore(id string) {
	if s.RestoreOutbox == nil {
		return
	}
	if err := s.RestoreOutbox.Ack(id); err != nil {
		s.log().Warn("session: drop acknowledged restore result", "err", err)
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
