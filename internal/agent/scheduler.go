package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
)

const defaultDiscoveryInterval = 60 * time.Second

var (
	// ErrUnknownJob is returned by RunNow for a job that a running scheduler
	// does not find in a discovery made at that moment.
	ErrUnknownJob = errors.New("unknown job")
	// ErrNoPolicy is returned by RunNow for a job no policy applies to.
	ErrNoPolicy = errors.New("no policy applies to the job")
)

// Clock is the scheduler's time source.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time                         { return time.Now() }
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Scheduler runs the discovered jobs on the cron schedule of their policy,
// without a hub if need be: Policy may serve the cached policy.
//
// Discover lists the jobs (Interval, default 60s, between passes), and once
// more at every firing, so a run uses the containers of that moment; it may
// be called concurrently. Policy returns the current effective policy, nil
// if there is none yet. Exec runs one job; it is called in its own goroutine
// for every firing and must cope with overlapping runs of one job (the
// Executor's job lock does). It gets the policy snapshot pol was resolved
// from and must take targets, recipients and credentials from it, never from
// a later Policy() read. Clock defaults to the system clock and Log (nil
// discards) to nothing.
//
// Schedules are evaluated in the policy's time zone, else Timezone (the
// agent's own agent.timezone: the hub sends ""), else UTC. Missed firings are
// never caught up: a late firing runs once and the next one is computed from
// the current time. OnDiscover, when set, is called after every successful
// discovery.
type Scheduler struct {
	Discover   func(ctx context.Context) ([]discovery.Job, []discovery.Problem, error)
	Policy     func() *agentpb.EffectivePolicy
	Exec       func(ctx context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger)
	Clock      Clock
	Interval   time.Duration
	Timezone   string
	Log        *slog.Logger
	OnDiscover func(jobs []discovery.Job, orphans []discovery.Problem)

	mu      sync.Mutex
	running bool
	runCtx  context.Context
	kick    chan struct{} // asks Run for a discovery pass now
	jobs    []discovery.Job
	orphans []discovery.Problem
	runs    sync.WaitGroup // job loops and Exec calls
	badZone string         // last invalid zone logged
}

// schedKey is what a job's schedule depends on; a change restarts its loop.
type schedKey struct{ schedule, zone, policyID string }

type scheduled struct {
	key    schedKey
	cancel context.CancelFunc // nil: the schedule did not parse
}

func (s *Scheduler) clock() Clock {
	if s.Clock == nil {
		return systemClock{}
	}
	return s.Clock
}

func (s *Scheduler) log() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}

// Run discovers and schedules jobs until ctx ends. It returns ctx's error
// once every job loop and every run it started has returned.
func (s *Scheduler) Run(ctx context.Context) error {
	interval := s.Interval
	if interval <= 0 {
		interval = defaultDiscoveryInterval
	}
	kick := make(chan struct{}, 1)
	s.mu.Lock()
	s.running, s.runCtx, s.kick = true, ctx, kick
	s.mu.Unlock()

	active := map[string]*scheduled{}
	defer func() {
		for _, e := range active {
			e.stop()
		}
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		s.runs.Wait()
	}()
	for {
		s.refresh(ctx, active)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.clock().After(interval):
		case <-kick:
		}
	}
}

func (e *scheduled) stop() {
	if e.cancel != nil {
		e.cancel()
	}
}

// refresh rediscovers the jobs and brings the job loops in line with them
// and the current policy. A failed discovery keeps the last known jobs.
func (s *Scheduler) refresh(ctx context.Context, active map[string]*scheduled) {
	jobs, orphans, err := s.Discover(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log().Error("scheduler: discover jobs", "err", err)
		}
	} else {
		s.mu.Lock()
		s.jobs, s.orphans = jobs, orphans
		s.mu.Unlock()
		if s.OnDiscover != nil {
			s.OnDiscover(slices.Clone(jobs), slices.Clone(orphans))
		}
	}

	want := map[string]*agentpb.PolicySpec{}
	p := s.Policy()
	loc := s.location(p)
	if p != nil {
		cur, _ := s.Snapshot()
		for _, j := range cur {
			if pol, ok := ResolvePolicy(p, j.Name); ok {
				want[j.Name] = pol
			}
		}
	}
	for name, e := range active {
		if pol, ok := want[name]; !ok || keyOf(pol, loc) != e.key {
			e.stop()
			delete(active, name)
		}
	}
	for name, pol := range want {
		if _, ok := active[name]; !ok {
			active[name] = s.schedule(ctx, name, pol, loc)
		}
	}
}

func keyOf(pol *agentpb.PolicySpec, loc *time.Location) schedKey {
	return schedKey{schedule: pol.GetSchedule(), zone: loc.String(), policyID: pol.GetId()}
}

// zoneName is the name of the zone schedules are evaluated in: the policy's
// zone if it is non-empty, else the agent's own; "" means UTC. The Session
// reports it to the hub, so the hub computes next runs in the same zone.
func zoneName(p *agentpb.EffectivePolicy, agentZone string) string {
	if z := p.GetTimezone(); z != "" {
		return z
	}
	return agentZone
}

// location is the zone schedules are evaluated in (see zoneName), UTC when
// none is set. An invalid zone is logged once and means UTC.
func (s *Scheduler) location(p *agentpb.EffectivePolicy) *time.Location {
	name := zoneName(p, s.Timezone)
	if name == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		s.mu.Lock()
		first := s.badZone != name
		s.badZone = name
		s.mu.Unlock()
		if first {
			s.log().Error("scheduler: invalid time zone, using UTC", "zone", name, "err", err)
		}
		return time.UTC
	}
	return loc
}

// schedule starts the loop of one job. A schedule that does not parse is
// logged and remembered, so it is reported again only when it changes.
func (s *Scheduler) schedule(ctx context.Context, job string, pol *agentpb.PolicySpec, loc *time.Location) *scheduled {
	e := &scheduled{key: keyOf(pol, loc)}
	sched, err := cron.ParseStandard(pol.GetSchedule())
	if err != nil {
		s.log().Error("scheduler: invalid schedule, job not scheduled", "job", job, "policy", pol.GetId(), "err", err)
		return e
	}
	jobCtx, cancel := context.WithCancel(ctx)
	e.cancel = cancel
	s.runs.Add(1)
	go func() {
		defer s.runs.Done()
		s.loop(jobCtx, job, sched, loc)
	}()
	return e
}

// loop fires job at every scheduled time until ctx ends. The next time is
// computed from the scheduled one; if that has already passed (the clock
// jumped or the host slept), from now, so missed firings collapse into the
// one late firing that just happened.
func (s *Scheduler) loop(ctx context.Context, job string, sched cron.Schedule, loc *time.Location) {
	clk := s.clock()
	next := sched.Next(clk.Now().In(loc))
	for {
		if next.IsZero() {
			s.log().Error("scheduler: schedule never fires again", "job", job)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-clk.After(next.Sub(clk.Now())):
		}
		if ctx.Err() != nil {
			return
		}
		if err := s.fire(job, agentpb.Trigger_TRIGGER_SCHEDULE); err != nil {
			s.log().Warn("scheduler: job not run", "job", job, "err", err)
		}
		n := sched.Next(next)
		if now := clk.Now(); !n.After(now) {
			n = sched.Next(now.In(loc))
		}
		next = n
	}
}

// RunNow starts job with TRIGGER_MANUAL in the background and returns once
// the job is resolved. It returns ErrUnknownJob when the job is not in a
// discovery made now (or the scheduler is not running) and ErrNoPolicy when
// no policy applies.
func (s *Scheduler) RunNow(job string) error {
	return s.fire(job, agentpb.Trigger_TRIGGER_MANUAL)
}

// fire starts one run of job with its current definition and policy. The
// job is resolved from a discovery made now, so a container recreated since
// the last pass is run under its new ID; if that discovery fails, the last
// one is used. A job that is gone is not run, and for a scheduled run Run
// refreshes the job set, which stops the job's loop.
func (s *Scheduler) fire(job string, trigger agentpb.Trigger) error {
	p := s.Policy()
	s.mu.Lock()
	running, ctx, snapshot := s.running, s.runCtx, s.jobs
	s.mu.Unlock()
	if !running {
		return fmt.Errorf("run job %s: %w", job, ErrUnknownJob)
	}
	jobs, _, err := s.Discover(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log().Warn("scheduler: discover jobs at run time, using the last discovery", "job", job, "err", err)
		}
		jobs = snapshot
	}
	i := slices.IndexFunc(jobs, func(j discovery.Job) bool { return j.Name == job })
	if i < 0 {
		if trigger == agentpb.Trigger_TRIGGER_SCHEDULE {
			s.refreshSoon()
		}
		return fmt.Errorf("run job %s: %w", job, ErrUnknownJob)
	}
	pol, ok := ResolvePolicy(p, job)
	if !ok {
		return fmt.Errorf("run job %s: %w", job, ErrNoPolicy)
	}
	j := jobs[i]
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running { // Run is waiting for its runs: start no new one
		return fmt.Errorf("run job %s: %w", job, ErrUnknownJob)
	}
	s.runs.Add(1)
	go func() {
		defer s.runs.Done()
		s.Exec(ctx, j, pol, p, trigger)
	}()
	return nil
}

// refreshSoon asks Run for a discovery pass without waiting for it.
func (s *Scheduler) refreshSoon() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return
	}
	select {
	case s.kick <- struct{}{}:
	default: // a pass is already requested
	}
}

// Snapshot returns a copy of the last successful discovery: the jobs and
// the problems of containers that belong to no job.
func (s *Scheduler) Snapshot() (jobs []discovery.Job, orphans []discovery.Problem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.jobs), slices.Clone(s.orphans)
}
