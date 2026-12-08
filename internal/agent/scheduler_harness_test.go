package agent

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
)

const waitTimeout = 5 * time.Second

// fakeClock is a manual Clock. After registers a waiter that fires once Set
// moves the time to or past its deadline.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []clockWaiter
}

type clockWaiter struct {
	at time.Time
	ch chan time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{now: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	at := c.now.Add(d)
	if !at.After(c.now) {
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, clockWaiter{at: at, ch: ch})
	return ch
}

// Set moves the clock to t and fires every waiter that is due.
func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if w.at.After(t) {
			kept = append(kept, w)
			continue
		}
		w.ch <- t
	}
	c.waiters = kept
}

func (c *fakeClock) pending(at time.Time) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, w := range c.waiters {
		if w.at.Equal(at) {
			n++
		}
	}
	return n
}

// waitPending waits until n waiters are registered for exactly at.
func (c *fakeClock) waitPending(t *testing.T, at time.Time, n int) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for c.pending(at) < n {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d waiter(s) at %s (now %s)", n, at.UTC(), c.Now().UTC())
		}
		time.Sleep(time.Millisecond)
	}
}

type execCall struct {
	job, policy string
	trigger     agentpb.Trigger
	at          time.Time
	// resolvedFrom reports whether the PolicySpec is one of the passed
	// EffectivePolicy's own specs (pointer identity).
	resolvedFrom bool
	revision     string
}

// schedHarness runs a Scheduler against a fake clock and scripted
// discovery and policy functions.
type schedHarness struct {
	t          *testing.T
	clock      *fakeClock
	s          *Scheduler
	calls      chan execCall
	discovered chan []discovery.Job
	block      chan struct{} // when set, Exec waits for it to close

	mu      sync.Mutex
	jobs    []discovery.Job
	orphans []discovery.Problem
	discErr error
	policy  *agentpb.EffectivePolicy

	cancel context.CancelFunc
	done   chan error
}

func newSchedHarness(t *testing.T, start time.Time, p *agentpb.EffectivePolicy, jobs ...string) *schedHarness {
	t.Helper()
	h := &schedHarness{
		t: t, clock: newFakeClock(start), policy: p,
		calls: make(chan execCall, 100), discovered: make(chan []discovery.Job, 100),
	}
	h.setJobs(jobs...)
	h.s = &Scheduler{
		Discover: func(context.Context) ([]discovery.Job, []discovery.Problem, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.discErr != nil {
				return nil, nil, h.discErr
			}
			return slices.Clone(h.jobs), slices.Clone(h.orphans), nil
		},
		Policy: func() *agentpb.EffectivePolicy {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.policy
		},
		Exec: func(_ context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) {
			h.calls <- execCall{job: job.Name, policy: pol.GetId(), trigger: trigger, at: h.clock.Now(),
				resolvedFrom: slices.Contains(p.GetPolicies(), pol), revision: p.GetRevision()}
			if h.block != nil {
				<-h.block
			}
		},
		OnDiscover: func(jobs []discovery.Job, _ []discovery.Problem) { h.discovered <- jobs },
		Clock:      h.clock,
		Interval:   1000 * time.Hour,
	}
	return h
}

func (h *schedHarness) setJobs(names ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.jobs = nil
	for _, n := range names {
		h.jobs = append(h.jobs, discovery.Job{Name: n})
	}
	h.discErr = nil
}

func (h *schedHarness) setDiscoverErr(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.discErr = err
}

func (h *schedHarness) setPolicy(p *agentpb.EffectivePolicy) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.policy = p
}

// start runs the scheduler; the test's cleanup stops it and checks that Run
// returned the context's error.
func (h *schedHarness) start() {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel, h.done = cancel, make(chan error, 1)
	go func() { h.done <- h.s.Run(ctx) }()
	h.t.Cleanup(func() {
		cancel()
		select {
		case err := <-h.done:
			if !errors.Is(err, context.Canceled) {
				h.t.Errorf("Run = %v, want context.Canceled", err)
			}
		case <-time.After(waitTimeout):
			h.t.Error("Run did not return after cancel")
		}
	})
}

func (h *schedHarness) waitDiscovered() []discovery.Job {
	h.t.Helper()
	select {
	case jobs := <-h.discovered:
		return jobs
	case <-time.After(waitTimeout):
		h.t.Fatal("timed out waiting for a discovery")
		return nil
	}
}

func (h *schedHarness) expectExec() execCall {
	h.t.Helper()
	select {
	case c := <-h.calls:
		return c
	case <-time.After(waitTimeout):
		h.t.Fatal("timed out waiting for a run")
		return execCall{}
	}
}

func (h *schedHarness) expectNoExec() {
	h.t.Helper()
	select {
	case c := <-h.calls:
		h.t.Fatalf("unexpected run %+v", c)
	case <-time.After(20 * time.Millisecond):
	}
}

// fireAt waits for n jobs to be waiting for at, moves the clock there and
// returns the n runs, sorted by job.
func (h *schedHarness) fireAt(at time.Time, n int) []execCall {
	h.t.Helper()
	h.clock.waitPending(h.t, at, n)
	h.clock.Set(at)
	var out []execCall
	for range n {
		out = append(out, h.expectExec())
	}
	slices.SortFunc(out, func(a, b execCall) int { return cmp.Compare(a.job, b.job) })
	return out
}

func cronPolicy(schedule string) *agentpb.EffectivePolicy {
	return &agentpb.EffectivePolicy{
		DefaultPolicyId: "default",
		Policies:        []*agentpb.PolicySpec{{Id: "default", Schedule: schedule}},
	}
}

func cronPolicyTZ(schedule, tz string) *agentpb.EffectivePolicy {
	p := cronPolicy(schedule)
	p.Timezone = tz
	return p
}

func utc(y int, mo time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, mo, d, h, mi, s, 0, time.UTC)
}
