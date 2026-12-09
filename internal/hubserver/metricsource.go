package hubserver

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/noixdev/hortix/internal/metrics"
	"github.com/noixdev/hortix/internal/monitor"
	"github.com/noixdev/hortix/internal/runs"
)

// metricsSource reads the hub's state for /metrics and /health.
type metricsSource struct {
	h *hubProc
	// started is when the hub started: no agent counts as offline for longer
	// than the hub has run (the monitor's rule).
	started time.Time
}

// failedWindow is how long a delivery that failed for good keeps /health at
// 503.
const failedWindow = 24 * time.Hour

// Health is the part of the snapshot /health needs; it skips the target sizes.
func (m metricsSource) Health(ctx context.Context) (metrics.Snapshot, error) {
	return m.snapshot(ctx, false)
}

// Snapshot is everything the metrics show.
func (m metricsSource) Snapshot(ctx context.Context) (metrics.Snapshot, error) {
	return m.snapshot(ctx, true)
}

// snapshot lists the non-revoked agents and their present jobs (a job an
// agent no longer reports, or one of a revoked agent, is history, not state)
// and the recently failed notifications. With full it also lists the
// targets with their latest sizes and the pending and failed outbox counts;
// without, it skips them (what /health needs).
func (m metricsSource) snapshot(ctx context.Context, full bool) (metrics.Snapshot, error) {
	h := m.h
	now := h.d.Now()
	var snap metrics.Snapshot
	agents, err := h.enroll.ListAgents(ctx)
	if err != nil {
		return snap, fmt.Errorf("list agents: %w", err)
	}
	for _, a := range agents {
		if a.RevokedAt == nil {
			up := h.reg.Online(a.ID)
			_, off := monitor.Offline(a, up, m.started, now)
			snap.Agents = append(snap.Agents, metrics.Agent{ID: a.ID.String(), Name: a.Name, Up: up, Offline: off})
		}
	}
	jobs, err := h.catalog.ListJobs(ctx)
	if err != nil {
		return snap, fmt.Errorf("list jobs: %w", err)
	}
	last, err := h.runs.LastPerJob(ctx)
	if err != nil {
		return snap, fmt.Errorf("last runs: %w", err)
	}
	success, err := h.runs.LastSuccessPerJob(ctx)
	if err != nil {
		return snap, fmt.Errorf("last successes: %w", err)
	}
	var keys []runs.JobKey
	for _, j := range jobs {
		if !j.Present || j.AgentRevoked {
			continue
		}
		key := runs.JobKey{AgentID: j.AgentID, Job: j.Name}
		keys = append(keys, key)
		mj := metrics.Job{AgentID: j.AgentID.String(), Agent: j.AgentName, Name: j.Name}
		var lastFinal *runs.Run
		if r, ok := last[key]; ok {
			mj.LastRun = r.StartedAt
			if r.Status != runs.StatusRunning {
				lastFinal = &r
			}
		}
		if at, ok := success[key]; ok {
			mj.LastSuccess = at
		}
		mj.Health = runs.Health(lastFinal, false, len(j.Inventory.GetProblems()) > 0)
		snap.Jobs = append(snap.Jobs, mj)
	}
	if !full {
		_, _, snap.NotificationsFailedRecent, err = h.notify.OutboxCounts(ctx, now.Add(-failedWindow))
		return snap, err
	}
	targets, err := h.catalog.ListTargets(ctx)
	if err != nil {
		return snap, fmt.Errorf("list targets: %w", err)
	}
	ids := make([]string, 0, len(targets))
	for _, t := range targets {
		ids = append(ids, t.ID)
	}
	sizes, err := h.runs.LatestUploadSizes(ctx, keys, ids)
	if err != nil {
		return snap, fmt.Errorf("target sizes: %w", err)
	}
	for _, t := range targets {
		snap.Targets = append(snap.Targets, metrics.Target{ID: t.ID, Name: t.Name, LatestSize: sizes[t.ID]})
	}
	snap.NotificationsPending, snap.NotificationsFailed, snap.NotificationsFailedRecent, err = h.notify.OutboxCounts(ctx, now.Add(-failedWindow))
	if err != nil {
		return snap, err
	}
	return snap, nil
}

// metricsHandlers returns the /metrics and /health handlers for a hub that
// started at started. Both stay off (404) while hub.metrics_token is empty;
// the token is read from the current config on every request, so a reload
// rotates it.
func (h *hubProc) metricsHandlers(started time.Time) (metricsH, healthH http.Handler) {
	src := metricsSource{h: h, started: started}
	token := func() string { return h.cfg.Load().Hub.MetricsToken }
	return metrics.Handler(metrics.New(src, h.d.Version), token, h.log), metrics.HealthHandler(src, token, h.log)
}
