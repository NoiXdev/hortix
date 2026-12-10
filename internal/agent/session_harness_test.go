package agent

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/hubrpc"
	"github.com/noixdev/hortix/internal/labels"
	"github.com/noixdev/hortix/internal/runs"
)

// sessionT0 is the start of the results the session tests buffer.
var sessionT0 = time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)

// runsSink is the hub's stream sink in session tests: runs go to the real
// runs.Service, and every message the hub handles becomes an event, in the
// order the hub handled them ("connect", "inventory", "started <id>",
// "result <id>", "policy-ack <rev>"). Heartbeats are not events.
type runsSink struct {
	runs   *runs.Service
	events chan string

	mu          sync.Mutex
	inventories []*agentpb.Inventory
	// beforeAck, if set, runs after a result is stored and before the hub
	// acknowledges it; an error ends the stream without the ack.
	beforeAck func(r *agentpb.RunResult) error
}

func (s *runsSink) Seen(context.Context, uuid.UUID, string, time.Time) error { return nil }

func (s *runsSink) Inventory(_ context.Context, _ uuid.UUID, inv *agentpb.Inventory) error {
	s.mu.Lock()
	s.inventories = append(s.inventories, inv)
	s.mu.Unlock()
	s.events <- "inventory"
	return nil
}

func (s *runsSink) lastInventory() *agentpb.Inventory {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.inventories) == 0 {
		return nil
	}
	return s.inventories[len(s.inventories)-1]
}

func (s *runsSink) RunStarted(ctx context.Context, id uuid.UUID, m *agentpb.RunStarted) error {
	if err := s.runs.RunStarted(ctx, id, m); err != nil {
		return err
	}
	s.events <- "started " + m.GetRunId()
	return nil
}

func (s *runsSink) RunResult(ctx context.Context, id uuid.UUID, m *agentpb.RunResult) error {
	if _, err := s.runs.RunResult(ctx, id, m); err != nil {
		return err
	}
	s.events <- "result " + m.GetRunId()
	if s.beforeAck != nil {
		return s.beforeAck(m)
	}
	return nil
}

func (s *runsSink) PolicyAck(_ context.Context, _ uuid.UUID, rev string) error {
	s.events <- "policy-ack " + rev
	return nil
}

// The restore messages are not events: the agent reports its restores on
// every connect, and the session tests of restores use their own fakes.
func (s *runsSink) RestorePlanned(context.Context, uuid.UUID, *agentpb.RestorePlanned) error {
	return nil
}

func (s *runsSink) RestoreProgress(context.Context, uuid.UUID, *agentpb.RestoreProgress) error {
	return nil
}

func (s *runsSink) RestoreResult(context.Context, uuid.UUID, *agentpb.RestoreResult) error {
	return nil
}

func (s *runsSink) RestoresInFlight(context.Context, uuid.UUID, *agentpb.RestoresInFlight) error {
	return nil
}

func (s *runsSink) OnConnect(context.Context, uuid.UUID) error {
	s.events <- "connect"
	return nil
}

// fakeScheduler serves a fixed discovery and records RunNow calls.
type fakeScheduler struct {
	mu      sync.Mutex
	jobs    []discovery.Job
	orphans []discovery.Problem
	runNow  chan string
	runErr  error
}

func (f *fakeScheduler) Snapshot() ([]discovery.Job, []discovery.Problem) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.jobs), slices.Clone(f.orphans)
}

func (f *fakeScheduler) RunNow(job string) error {
	f.runNow <- job
	return f.runErr
}

// discovered sets the scheduler's discovery and reports it to the session,
// as Scheduler.refresh does.
func (e *sessionEnv) discovered(jobs []discovery.Job, orphans []discovery.Problem) {
	e.sched.mu.Lock()
	e.sched.jobs, e.sched.orphans = jobs, orphans
	e.sched.mu.Unlock()
	e.sess.OnDiscover(jobs, orphans)
}

// runnerFunc adapts a function to the Session's Executor.
type runnerFunc func(ctx context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) *agentpb.RunResult

func (f runnerFunc) Run(ctx context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) *agentpb.RunResult {
	return f(ctx, job, pol, p, trigger)
}

// sessionEnv is a real hub (gRPC server, stream handler, runs.Service) and an
// enrolled agent whose Session runs over agent.RunStream.
type sessionEnv struct {
	sink    *runsSink
	reg     *hubrpc.Registry
	db      *sql.DB
	agentID uuid.UUID
	sched   *fakeScheduler
	outbox  *Outbox
	cache   *PolicyCache
	current *atomic.Pointer[agentpb.EffectivePolicy]
	log     *syncBuf
	sess    *Session
	dial    func(ctx context.Context) (*grpc.ClientConn, error)
}

func newSessionEnv(t *testing.T) *sessionEnv {
	t.Helper()
	sink := &runsSink{events: make(chan string, 256)}
	reg := hubrpc.NewRegistry(time.Now)
	h := newHubWith(t, hubrpc.NewStreamHandler(hubrpc.StreamDeps{
		Registry: reg, Sink: sink, Now: time.Now,
		Revoked: func(context.Context, uuid.UUID) (bool, error) { return false, nil },
	}))
	sink.runs = &runs.Service{DB: h.db, Now: time.Now}
	id, dir := h.enrolled(t, "alpha")
	e := &sessionEnv{
		sink: sink, reg: reg, db: h.db, agentID: id.AgentID(),
		sched:   &fakeScheduler{runNow: make(chan string, 8)},
		outbox:  &Outbox{Dir: dir},
		cache:   &PolicyCache{Dir: dir, Key: id.CacheKey()},
		current: &atomic.Pointer[agentpb.EffectivePolicy]{},
		log:     &syncBuf{},
		dial:    func(ctx context.Context) (*grpc.ClientConn, error) { return Dial(ctx, hubAddr, id, h.dialer()) },
	}
	e.sess = &Session{
		Scheduler: e.sched, Outbox: e.outbox, Cache: e.cache, Current: e.current,
		Log: slog.New(slog.NewTextHandler(e.log, nil)),
	}
	return e
}

// start runs the session's stream until the test ends; it reconnects at
// once after a session ends.
func (e *sessionEnv) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunStream(ctx, e.dial, e.sess, StreamOptions{
			Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
		})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("RunStream = %v, want context.Canceled", err)
		}
	})
}

// expect asserts the next hub events, in order.
func (e *sessionEnv) expect(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		select {
		case got := <-e.sink.events:
			if got != w {
				t.Fatalf("hub handled %q, want %q (expected sequence %q)", got, w, want)
			}
		case <-time.After(waitTimeout):
			t.Fatalf("hub never handled %q (expected sequence %q)\nagent log:\n%s", w, want, e.log.String())
		}
	}
}

// expectQuiet asserts that the hub handles nothing more for a while.
func (e *sessionEnv) expectQuiet(t *testing.T) {
	t.Helper()
	select {
	case got := <-e.sink.events:
		t.Fatalf("hub handled %q, want nothing more", got)
	case <-time.After(300 * time.Millisecond):
	}
}

// push sends m to the connected agent.
func (e *sessionEnv) push(t *testing.T, m *agentpb.HubMessage) {
	t.Helper()
	if err := e.reg.Push(e.agentID, m); err != nil {
		t.Fatalf("push to agent: %v", err)
	}
}

func (e *sessionEnv) rows(t *testing.T, runID string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM runs WHERE id = ?`, runID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *sessionEnv) waitOutboxEmpty(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for len(pendingIDs(t, e.outbox)) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("outbox still holds %v", pendingIDs(t, e.outbox))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// buffered reports whether the agent's outbox holds runID. It is safe to
// call from the hub's goroutines.
func (e *sessionEnv) buffered(runID string) (bool, error) {
	rs, err := e.outbox.Pending()
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rs, func(r *agentpb.RunResult) bool { return r.GetRunId() == runID }), nil
}

// ackLog records, from the hub side, the results that were already gone from
// the agent's outbox before the hub acknowledged them.
type ackLog struct {
	mu    sync.Mutex
	early []string
	errs  []error
}

func (a *ackLog) check(e *sessionEnv) func(*agentpb.RunResult) error {
	return func(r *agentpb.RunResult) error {
		ok, err := e.buffered(r.GetRunId())
		a.mu.Lock()
		defer a.mu.Unlock()
		if err != nil {
			a.errs = append(a.errs, err)
		} else if !ok {
			a.early = append(a.early, r.GetRunId())
		}
		return nil
	}
}

func (a *ackLog) assert(t *testing.T) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := errors.Join(a.errs...); err != nil {
		t.Fatal(err)
	}
	if len(a.early) > 0 {
		t.Errorf("results left the outbox before the hub acknowledged them: %v", a.early)
	}
}

func sessionResult(started time.Time) *agentpb.RunResult {
	return &agentpb.RunResult{
		RunId: uuid.NewString(), Job: "blog", Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, Status: agentpb.Status_STATUS_OK,
		StartedAt: timestamppb.New(started), FinishedAt: timestamppb.New(started.Add(time.Minute)),
	}
}

// blogJobs is a discovery with one job whose database member uses
// credential cred.
func blogJobs(cred string) []discovery.Job {
	return []discovery.Job{{
		Name: "blog",
		Members: []discovery.Member{{
			Container: dockerx.Container{Name: "blog-db-1"}, ServiceKey: "db",
			Spec: labels.Spec{Job: "blog", DB: &labels.DBSpec{Kind: labels.DBPostgres, Credential: cred}},
		}},
	}}
}
