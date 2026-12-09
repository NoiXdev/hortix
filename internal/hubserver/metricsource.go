package hubserver

import (
	"context"
	"fmt"
	"net/http"

	"github.com/noixdev/hortix/internal/metrics"
	"github.com/noixdev/hortix/internal/runs"
)

// metricsSource reads the hub's state for /metrics and /health.
type metricsSource struct{ h *hubProc }

// Snapshot lists the non-revoked agents and their present jobs (a job an
// agent no longer reports, or one of a revoked agent, is history, not state),
// the targets with their latest sizes and the outbox counts.
func (m metricsSource) Snapshot(ctx context.Context) (metrics.Snapshot, error) {
	h := m.h
	var snap metrics.Snapshot
	agents, err := h.enroll.ListAgents(ctx)
	if err != nil {
		return snap, fmt.Errorf("list agents: %w", err)
	}
	for _, a := range agents {
		if a.RevokedAt == nil {
			snap.Agents = append(snap.Agents, metrics.Agent{ID: a.ID.String(), Name: a.Name, Up: h.reg.Online(a.ID)})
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
	snap.NotificationsPending, snap.NotificationsFailed, err = h.notify.OutboxCounts(ctx)
	if err != nil {
		return snap, err
	}
	return snap, nil
}

// metricsHandlers returns the /metrics and /health handlers; both stay off
// (404) while hub.metrics_token is empty. The token is read once at start: a
// changed token needs a restart.
func (h *hubProc) metricsHandlers(token string) (metricsH, healthH http.Handler) {
	src := metricsSource{h}
	return metrics.Handler(metrics.New(src, h.d.Version), token), metrics.HealthHandler(src, token)
}
