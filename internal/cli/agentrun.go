package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/buildinfo"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/target"
)

// renewCheckInterval is how often a connected agent checks whether its
// certificate is due for renewal.
const renewCheckInterval = time.Hour

// connection is an enrolled agent and the hub it talks to.
type connection struct {
	id      *agent.Identity
	hubAddr string // host:port; the host is the TLS server name
	dataDir string // identity, policy cache, outbox and scratch
}

func (c connection) dial(ctx context.Context) (*grpc.ClientConn, error) {
	return agent.Dial(ctx, c.hubAddr, c.id)
}

// runConnected runs the scheduler on the cached policy and the hub stream
// side by side until ctx ends, renewing the certificate when it is due. A
// signal on signals (SIGHUP) is logged and ignored: the policy comes from
// the hub.
func runConnected(ctx context.Context, d Deps, f config.File, c connection, log *slog.Logger, signals <-chan os.Signal) error {
	exec, eng, err := newExecutor(ctx, d, f, c.dataDir, c.id.AgentID().String(), c.id.Name(), log)
	if err != nil {
		return err
	}
	cache := &agent.PolicyCache{Dir: c.dataDir, Key: c.id.CacheKey()}
	current := &atomic.Pointer[agentpb.EffectivePolicy]{}
	switch p, err := cache.Load(); {
	case err == nil:
		current.Store(p)
	case errors.Is(err, fs.ErrNotExist):
		log.InfoContext(ctx, "no cached policy yet; waiting for the hub")
	default:
		log.WarnContext(ctx, "cached policy unusable; waiting for the hub", "error", err)
	}
	sched := newScheduler(f, eng, log)
	g, gctx := errgroup.WithContext(ctx)
	// On shutdown a restore is cancelled before its write phase and
	// otherwise given a 90 s drain (within the deploy files' 2 min stop
	// grace period); Wait below lets it buffer its result.
	sess := newSession(gctx, d, f, c, exec, sched, cache, current, log)
	sched.Exec, sched.OnDiscover, sched.Policy = sess.Exec, sess.OnDiscover, current.Load
	exec.OnStart = sess.OnStart
	log.InfoContext(ctx, "agent starting", "agent_id", c.id.AgentID().String(), "name", c.id.Name(), "hub", c.hubAddr)

	g.Go(func() error { return sched.Run(gctx) })
	g.Go(func() error {
		return agent.RunStream(gctx, c.dial, sess, agent.StreamOptions{Version: buildinfo.Version, Now: d.Now, Log: log})
	})
	g.Go(func() error {
		renewLoop(gctx, c.id, d.Now, renewCheckInterval, func(ctx context.Context) error {
			conn, err := c.dial(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = conn.Close() }()
			return agent.Renew(ctx, conn, c.id)
		}, log)
		return nil
	})
	g.Go(func() error {
		onSignal(gctx, signals, func() { log.InfoContext(gctx, "SIGHUP ignored: policy comes from the hub") })
		return nil
	})
	err = g.Wait()
	sess.Wait()
	return ignoreCancel(ctx, err)
}

// runStandalone runs the config file's policies without a hub; results go
// to out as one JSON line each. A signal on signals (SIGHUP) reloads the
// policy from the config file.
func runStandalone(ctx context.Context, d Deps, f config.File, out io.Writer, log *slog.Logger, signals <-chan os.Signal) error {
	if len(f.Policies) == 0 {
		path := f.Path
		if path == "" {
			if path = d.Getenv("HORTIX_CONFIG"); path == "" {
				path = config.DefaultPath
			}
		}
		return fmt.Errorf("standalone agent needs at least one policy in %s", path)
	}
	p, err := agent.StandalonePolicy(f)
	if err != nil {
		return err
	}
	agentID, err := persistedAgentID(f.Agent.DataDir, agentIDCreate)
	if err != nil {
		return err
	}
	name, err := agentName(d, f, "")
	if err != nil {
		return err
	}
	exec, eng, err := newExecutor(ctx, d, f, f.Agent.DataDir, agentID, name, log)
	if err != nil {
		return err
	}
	current := &atomic.Pointer[agentpb.EffectivePolicy]{}
	current.Store(p)
	var outMu sync.Mutex
	sched := newScheduler(f, eng, log)
	sched.Policy = current.Load
	sched.Exec = func(ctx context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) {
		r := exec.Run(ctx, job, pol, p, trigger)
		outMu.Lock()
		defer outMu.Unlock()
		if err := agent.LogResult(out, r); err != nil {
			log.ErrorContext(ctx, "write run result", "run_id", r.GetRunId(), "error", err)
		}
	}
	log.InfoContext(ctx, "standalone agent starting", "agent_id", agentID, "name", name)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return sched.Run(gctx) })
	g.Go(func() error {
		onSignal(gctx, signals, func() { reloadStandalone(gctx, d, current, log) })
		return nil
	})
	return ignoreCancel(ctx, g.Wait())
}

// newExecutor connects to Docker and builds the job executor; archives are
// built in <dataDir>/scratch.
func newExecutor(ctx context.Context, d Deps, f config.File, dataDir, agentID, name string, log *slog.Logger) (*agent.Executor, dockerx.Engine, error) {
	eng, err := d.Engine(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to docker: %w", err)
	}
	helper, err := helperImage(ctx, d, Config{HelperImage: f.Agent.HelperImage}, eng)
	if err != nil {
		return nil, nil, err
	}
	scratch := filepath.Join(dataDir, "scratch")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create scratch dir: %w", err)
	}
	return &agent.Executor{
		Engine: eng, ScratchDir: scratch, AgentID: agentID, AgentName: name, HelperImage: helper,
		Version: buildinfo.Version, Targets: target.FromSpec, Now: d.Now, Log: log,
	}, eng, nil
}

// newSession builds the hub session of a connected agent. Restores run
// under ctx; progress is stamped with the deps clock, like the results.
func newSession(ctx context.Context, d Deps, f config.File, c connection, exec *agent.Executor, sched *agent.Scheduler,
	cache *agent.PolicyCache, current *atomic.Pointer[agentpb.EffectivePolicy], log *slog.Logger) *agent.Session {
	return &agent.Session{
		Scheduler: sched, Executor: exec, Outbox: &agent.Outbox{Dir: c.dataDir, Log: log},
		Cache: cache, Current: current, Timezone: f.Agent.Timezone,
		Restores:      newRestoreHandler(exec, sched, current.Load, log),
		RestoreOutbox: &agent.RestoreOutbox{Dir: c.dataDir, Log: log},
		Clock:         funcClock(d.Now), Context: ctx, Log: log,
	}
}

// funcClock is an agent.Clock that reads the time from the function; its
// timers are real.
type funcClock func() time.Time

func (c funcClock) Now() time.Time                       { return c() }
func (funcClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// newRestoreHandler builds the handler of the hub's restore requests: it
// works like exec (same engine, scratch dir, identity, helper image,
// version and clock), finds jobs with sched's discovery and reads the
// current effective policy through policy.
func newRestoreHandler(exec *agent.Executor, sched *agent.Scheduler, policy func() *agentpb.EffectivePolicy, log *slog.Logger) *agent.RestoreHandler {
	return &agent.RestoreHandler{
		Engine: exec.Engine, ScratchDir: exec.ScratchDir, AgentID: exec.AgentID, AgentName: exec.AgentName,
		Version: exec.Version, HelperImage: exec.HelperImage, Targets: target.FromSpec, Now: exec.Now,
		Discover: func(ctx context.Context) ([]discovery.Job, error) {
			jobs, _, err := sched.Discover(ctx)
			return jobs, err
		},
		Policy: policy, Log: log,
	}
}

func newScheduler(f config.File, eng dockerx.Engine, log *slog.Logger) *agent.Scheduler {
	return &agent.Scheduler{
		Discover: func(ctx context.Context) ([]discovery.Job, []discovery.Problem, error) {
			return discovery.DiscoverAll(ctx, eng)
		},
		Interval: f.Agent.DiscoveryInterval,
		Timezone: f.Agent.Timezone,
		Log:      log,
	}
}

// renewable is the part of *agent.Identity the renewal loop uses.
type renewable interface{ NeedsRenewal(now time.Time) bool }

// renewLoop checks at start and then every interval whether the certificate
// is due and renews it. A failure is logged and retried at the next check.
// The running stream keeps its handshake; the next reconnect presents the
// new certificate.
func renewLoop(ctx context.Context, id renewable, now func() time.Time, every time.Duration, renew func(context.Context) error, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if id.NeedsRenewal(now()) {
			if err := renew(ctx); err != nil {
				if ctx.Err() != nil {
					return
				}
				log.WarnContext(ctx, "renew agent certificate; retrying at the next check", "error", err)
			} else {
				log.InfoContext(ctx, "agent certificate renewed")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ignoreCancel turns the error a run loop returns because ctx ended into a
// clean exit.
func ignoreCancel(ctx context.Context, err error) error {
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return nil
	}
	return err
}
