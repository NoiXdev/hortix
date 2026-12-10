package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
)

// sendTimeout bounds a send made outside the stream's own goroutine, so the
// scheduler and the job runs never wait long on a hub that stopped reading.
const sendTimeout = 5 * time.Second

var (
	errNotConnected = errors.New("not connected to the hub")
	errSendTimeout  = errors.New("send to the hub timed out")
)

// sessionScheduler is what the Session needs from the Scheduler.
type sessionScheduler interface {
	Snapshot() (jobs []discovery.Job, orphans []discovery.Problem)
	RunNow(job string) error
}

// jobRunner runs one job; the Executor is one.
type jobRunner interface {
	Run(ctx context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) *agentpb.RunResult
}

// restorer plans and runs restores; the RestoreHandler is one.
type restorer interface {
	Plan(ctx context.Context, m *agentpb.RestorePlan) *agentpb.RestorePlanned
	Run(ctx context.Context, m *agentpb.RestoreRun, progress func(stage, detail string)) *agentpb.RestoreResult
}

// resultOutbox buffers results until the hub acknowledges them; the Outbox
// is one.
type resultOutbox interface {
	Put(r *agentpb.RunResult) error
	Pending() ([]*agentpb.RunResult, error)
	Ack(runID string) error
}

// policyStore keeps the last effective policy; the PolicyCache is one.
type policyStore interface {
	Save(p *agentpb.EffectivePolicy) error
}

// Session connects the agent's scheduler to the hub stream. It is the
// Handler for RunStream and provides the Scheduler's Exec and OnDiscover and
// the Executor's OnStart:
//
//	sched.Exec, sched.OnDiscover = sess.Exec, sess.OnDiscover
//	sched.Policy = sess.Current.Load
//	exec.OnStart = sess.OnStart
//
// Current is the effective policy the Scheduler reads; the Session swaps it
// when the hub pushes a new one. Timezone is the agent's own agent.timezone,
// the Scheduler's Timezone. Log (nil discards) never receives a policy or a
// secret.
//
// A result is always buffered in the Outbox before it is sent, and leaves
// the Outbox only when the hub acknowledges it; every new session sends what
// is still buffered. RunStarted and inventory updates are best effort: they
// are dropped while the agent is not connected, and every new session starts
// with the current inventory and the RunStarted of every run still in
// flight (started, its result not yet delivered), so a run that started
// while the hub was unreachable is not taken for a missed one. An inventory carries the zone schedules are
// evaluated in (the Scheduler's rule: the policy's zone, else Timezone); a
// pushed policy that changes it is reported with the next discovery.
//
// Restores (nil ignores restore requests with a warning; the
// RestoreHandler is one) plans and runs the restores the hub asks for, each
// on its own goroutine, never on the receive goroutine; RestoreOutbox
// buffers their results like Outbox does for runs (see session_restore.go).
// Context is the agent's lifetime (nil means context.Background()): when it
// ends, a restore that has not stopped a container yet is cancelled at once
// and one in its write phase gets restoreDrain to finish; either way its
// result is buffered. Clock (nil is the system clock) stamps progress and
// times the drain. Wait waits for the restores to end.
type Session struct {
	Scheduler     sessionScheduler
	Executor      jobRunner
	Outbox        resultOutbox
	Cache         policyStore
	Current       *atomic.Pointer[agentpb.EffectivePolicy]
	Timezone      string
	Restores      restorer
	RestoreOutbox *RestoreOutbox
	Context       context.Context // the agent's lifetime; restores outlive a hub session
	Clock         Clock
	Log           *slog.Logger

	mu sync.Mutex
	// send is the current session's send; nil when not connected.
	send func(*agentpb.AgentMessage) error
	// gen counts sessions, so a failed send clears only its own session.
	gen uint64
	// running holds the start of every run in flight, by run id: OnStart
	// adds it, deliver removes it.
	running map[string]*agentpb.RunStarted
	// restoring holds the id of every restore in flight: from its
	// RestoreRun until its result is buffered.
	restoring map[string]bool
	// finished holds the id of every restore that ended or was acknowledged
	// in this process: a RestoreRun for one whose result is gone is never
	// run again.
	finished map[string]bool
	// restores counts the restore goroutines, for Wait.
	restores sync.WaitGroup

	// invMu serialises inventory reports, so they reach the hub in the order
	// they were built; it is held across the (bounded) send.
	invMu sync.Mutex
	// discovered is false until the first discovery: there is no inventory
	// to report before it.
	discovered bool
	// lastInv is the inventory last sent in the current session.
	lastInv *agentpb.Inventory
}

// OnConnect starts a session: it sends the current inventory (once there
// has been a discovery), then the start of every run in flight, oldest
// first, then every buffered run result, oldest first, then every buffered
// restore result and last RestoresInFlight, without waiting for acks in
// between. A start sent again, or after its result, changes nothing on the
// hub.
func (s *Session) OnConnect(send func(*agentpb.AgentMessage) error) error {
	s.invMu.Lock()
	s.mu.Lock()
	s.gen++
	s.send = send
	s.mu.Unlock()
	s.lastInv = nil
	var err error
	if s.discovered {
		err = s.reportLocked(s.inventory(s.Scheduler.Snapshot()))
	}
	s.invMu.Unlock()
	if err != nil {
		return fmt.Errorf("send inventory: %w", err)
	}

	for _, m := range s.inFlight() {
		if err := send(startedMessage(m)); err != nil {
			return fmt.Errorf("send start of run in flight %s: %w", m.GetRunId(), err)
		}
	}

	// Taken before the restore results are read: a restore that ends in
	// between is then listed here or read there, never in neither.
	restoring := s.restoresInFlight()

	pending, err := s.Outbox.Pending()
	if err != nil {
		// Keep the session: the results stay buffered for the next one.
		s.log().Error("session: read buffered results", "err", err)
	}
	for _, r := range pending {
		if err := send(resultMessage(r)); err != nil {
			return fmt.Errorf("send buffered result %s: %w", r.GetRunId(), err)
		}
	}
	return s.reportRestores(send, restoring)
}

// OnMessage handles one hub message. It never ends the session: a message
// the agent cannot act on is logged, so a bad message cannot cause a
// reconnect loop.
func (s *Session) OnMessage(m *agentpb.HubMessage) error {
	switch b := m.GetBody().(type) {
	case *agentpb.HubMessage_Policy:
		s.applyPolicy(b.Policy)
	case *agentpb.HubMessage_RunJob:
		if err := s.Scheduler.RunNow(b.RunJob.GetJob()); err != nil {
			s.log().Warn("session: run now refused", "job", b.RunJob.GetJob(), "request_id", b.RunJob.GetRequestId(), "err", err)
		}
	case *agentpb.HubMessage_ResultAck:
		if err := s.Outbox.Ack(b.ResultAck.GetRunId()); err != nil {
			s.log().Warn("session: drop acknowledged result", "err", err)
		}
	case *agentpb.HubMessage_RestorePlan:
		s.planRestore(b.RestorePlan)
	case *agentpb.HubMessage_RestoreRun:
		s.runRestore(b.RestoreRun)
	case *agentpb.HubMessage_RestoreAck:
		s.ackRestore(b.RestoreAck.GetRestoreId())
	}
	return nil
}

// applyPolicy caches the pushed policy, makes it current and acknowledges
// it. A policy that does not decode or cannot be cached is not applied and
// not acknowledged.
func (s *Session) applyPolicy(m *agentpb.Policy) {
	p := &agentpb.EffectivePolicy{}
	if err := proto.Unmarshal(m.GetPayload(), p); err != nil {
		s.log().Error("session: decode pushed policy", "err", err)
		return
	}
	if err := s.Cache.Save(p); err != nil {
		s.log().Error("session: cache pushed policy", "err", err)
		return
	}
	s.Current.Store(p)
	ack := &agentpb.AgentMessage{Body: &agentpb.AgentMessage_PolicyAck{PolicyAck: &agentpb.PolicyAck{Revision: m.GetRevision()}}}
	if err := s.sendBounded(ack); err != nil {
		s.log().Warn("session: acknowledge policy", "err", err)
	}
}

// OnDiscover is the Scheduler's OnDiscover: it reports the inventory when
// it differs from the last one sent in this session. Without a connection
// it only notes that there is a discovery; the next session reports it.
func (s *Session) OnDiscover(jobs []discovery.Job, orphans []discovery.Problem) {
	s.invMu.Lock()
	defer s.invMu.Unlock()
	s.discovered = true
	if !s.connected() {
		return
	}
	if err := s.reportLocked(s.inventory(jobs, orphans)); err != nil {
		s.log().Warn("session: send inventory", "err", err)
	}
}

// inventory is the inventory of a discovery with the current zone.
func (s *Session) inventory(jobs []discovery.Job, orphans []discovery.Problem) *agentpb.Inventory {
	inv := InventoryFrom(jobs, orphans)
	inv.Timezone = zoneName(s.Current.Load(), s.Timezone)
	return inv
}

// reportLocked sends inv unless it equals the last inventory sent in this
// session. The caller holds invMu.
func (s *Session) reportLocked(inv *agentpb.Inventory) error {
	if s.lastInv != nil && proto.Equal(inv, s.lastInv) {
		return nil
	}
	if err := s.sendBounded(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Inventory{Inventory: inv}}); err != nil {
		return err
	}
	s.lastInv = inv
	return nil
}

// OnStart is the Executor's OnStart: it notes the run as in flight and
// tells the hub it started, if the agent is connected. It is not buffered:
// every new session sends the starts of the runs still in flight.
func (s *Session) OnStart(runID, job string, trigger agentpb.Trigger, startedAt time.Time) {
	m := &agentpb.RunStarted{RunId: runID, Job: job, Trigger: trigger, StartedAt: timestamppb.New(startedAt)}
	s.mu.Lock()
	if s.running == nil {
		s.running = map[string]*agentpb.RunStarted{}
	}
	s.running[runID] = m
	s.mu.Unlock()
	if err := s.sendBounded(startedMessage(m)); err != nil && !errors.Is(err, errNotConnected) {
		s.log().Warn("session: report run start", "run_id", runID, "job", job, "err", err)
	}
}

// inFlight returns the starts of the runs in flight, oldest first.
func (s *Session) inFlight() []*agentpb.RunStarted {
	s.mu.Lock()
	out := slices.Collect(maps.Values(s.running))
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b *agentpb.RunStarted) int {
		if c := a.GetStartedAt().AsTime().Compare(b.GetStartedAt().AsTime()); c != 0 {
			return c
		}
		return strings.Compare(a.GetRunId(), b.GetRunId())
	})
	return out
}

func startedMessage(m *agentpb.RunStarted) *agentpb.AgentMessage {
	return &agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunStarted{RunStarted: m}}
}

// Exec is the Scheduler's Exec: it runs the job on the policy snapshot it is
// given and delivers the result.
func (s *Session) Exec(ctx context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) {
	s.deliver(s.Executor.Run(ctx, job, pol, p, trigger))
}

// deliver ends the run in flight, buffers r and then, if connected, sends
// it. A result that cannot be buffered is not sent: it could never be
// re-sent, and the hub's ack would have nothing to remove.
func (s *Session) deliver(r *agentpb.RunResult) {
	s.mu.Lock()
	delete(s.running, r.GetRunId())
	s.mu.Unlock()
	if err := s.Outbox.Put(r); err != nil {
		s.log().Error("session: buffer run result; the result is lost",
			"run_id", r.GetRunId(), "job", r.GetJob(), "status", r.GetStatus().String(), "err", err)
		return
	}
	if err := s.sendBounded(resultMessage(r)); err != nil && !errors.Is(err, errNotConnected) {
		s.log().Warn("session: send run result; it stays buffered", "run_id", r.GetRunId(), "job", r.GetJob(), "err", err)
	}
}

func resultMessage(r *agentpb.RunResult) *agentpb.AgentMessage {
	return &agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: r}}
}

func (s *Session) connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.send != nil
}

// sendBounded sends m on the current session and waits at most sendTimeout.
// A send that fails ends the session as far as the Session is concerned:
// later sends report errNotConnected until the next OnConnect. A send that
// times out keeps running; RunStream's stream context releases it when the
// session ends.
func (s *Session) sendBounded(m *agentpb.AgentMessage) error {
	s.mu.Lock()
	send, gen := s.send, s.gen
	s.mu.Unlock()
	if send == nil {
		return errNotConnected
	}
	res := make(chan error, 1)
	go func() {
		err := send(m)
		if err != nil {
			s.disconnected(gen)
		}
		res <- err
	}()
	t := time.NewTimer(sendTimeout)
	defer t.Stop()
	select {
	case err := <-res:
		return err
	case <-t.C:
		return errSendTimeout
	}
}

// disconnected forgets the send of session gen, unless a newer session has
// started.
func (s *Session) disconnected(gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen == gen {
		s.send = nil
	}
}

func (s *Session) clock() Clock {
	if s.Clock == nil {
		return systemClock{}
	}
	return s.Clock
}

func (s *Session) log() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}
