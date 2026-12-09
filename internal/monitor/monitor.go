// Package monitor watches, from the hub, for scheduled runs that never
// arrive and for agents that lose their connection. It records a missed
// run for a scheduled slot without a run and emits run_missed,
// agent_offline and agent_online through the notify service.
//
// It never alerts on what a hub restart or a reconnect hides: offline time
// counts from the later of the agent's last heartbeat and the hub start,
// slots are only judged for agents connected long enough to have flushed
// their outbox, and after a gap only the newest overdue slot is judged.
package monitor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
)

// Fixed timings.
const (
	// defaultTick is how often the monitor checks.
	defaultTick = time.Minute
	// earlyStart is how long before its slot a run may start and still
	// count for it.
	earlyStart = 5 * time.Minute
	// offlineAfter is how long an agent may be without a connection before
	// it is offline.
	offlineAfter = 5 * time.Minute
	// onlineGate is how long an agent must be connected before its slots
	// are judged, so the runs in its outbox have arrived.
	onlineGate = 2 * time.Minute
)

// Catalog lists the jobs and the policies that apply to them.
type Catalog interface {
	ListJobs(ctx context.Context) ([]catalog.Job, error)
	ListPolicies(ctx context.Context) ([]catalog.Policy, error)
}

// Runs looks up and records runs.
type Runs interface {
	StartedBetween(ctx context.Context, key runs.JobKey, from, to time.Time) (bool, error)
	RecordMissed(ctx context.Context, key runs.JobKey, expected time.Time) (runs.Run, error)
}

// Agents lists the enrolled agents.
type Agents interface {
	ListAgents(ctx context.Context) ([]enroll.Agent, error)
}

// Online reports since when an agent has its live stream.
type Online interface {
	OnlineSince(agentID uuid.UUID) (time.Time, bool)
}

// Notifier takes the outcomes and events the monitor finds.
type Notifier interface {
	JobOutcome(ctx context.Context, key runs.JobKey, status runs.Status, ev notify.Event) error
	Emit(ctx context.Context, ev notify.Event, dedupeKey string) error
}

// Monitor checks for missed runs and offline agents. Exactly one may run
// per database. Its state (job_watch, agent_watch) survives a restart.
type Monitor struct {
	DB      *sql.DB
	Catalog Catalog
	Runs    Runs
	Enroll  Agents
	Online  Online
	Notify  Notifier
	Now     func() time.Time
	// Started is when the hub started; no agent counts as offline for
	// longer than the hub has run.
	Started time.Time
	// Grace is how long after its slot a run may start; 0 means
	// config.DefaultMissedGrace. It is read on every check, so a reloaded
	// value applies at once; GraceFunc, when set, takes precedence.
	Grace     time.Duration
	GraceFunc func() time.Duration
	// Tick is the interval between checks; 0 means one minute.
	Tick time.Duration
	// Ticks, when set, replaces the ticker; tests drive the loop with it.
	Ticks <-chan time.Time
	// Log receives failed checks and what the monitor finds; nil discards.
	Log *slog.Logger
}

// Run checks once at start and then on every tick until ctx ends. A failing
// check is logged; Run only returns when ctx ends, with nil.
func (m *Monitor) Run(ctx context.Context) error {
	ticks := m.Ticks
	if ticks == nil {
		tick := m.Tick
		if tick <= 0 {
			tick = defaultTick
		}
		t := time.NewTicker(tick)
		defer t.Stop()
		ticks = t.C
	}
	m.checkLogged(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticks:
			m.checkLogged(ctx)
		}
	}
}

func (m *Monitor) checkLogged(ctx context.Context) {
	if err := m.Check(ctx); err != nil && ctx.Err() == nil {
		m.log().ErrorContext(ctx, "monitor check", "error", err)
	}
}

// Check applies the offline rule to every agent and the missed rule to
// every job once, at the clock's now. A failure with one agent or job does
// not stop the others; their errors are joined. What failed is retried by
// the next check: state only advances once its notification is queued.
func (m *Monitor) Check(ctx context.Context) error {
	now := m.Now().UTC()
	return errors.Join(m.checkAgents(ctx, now), m.checkJobs(ctx, now))
}

func (m *Monitor) grace() time.Duration {
	g := m.Grace
	if m.GraceFunc != nil {
		g = m.GraceFunc()
	}
	if g <= 0 {
		return config.DefaultMissedGrace
	}
	return g
}

func (m *Monitor) log() *slog.Logger {
	if m.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return m.Log
}

// millis is t in Unix milliseconds.
func millis(t time.Time) int64 { return t.UnixMilli() }

// fromMillis is the UTC instant of ms Unix milliseconds.
func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// parseAgent parses a stored agent id.
func parseAgent(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, fmt.Errorf("parse agent id %q: %w", s, err)
	}
	return id, nil
}
