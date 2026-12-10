package hubserver

import (
	"context"
	"fmt"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/hubrpc"
	"github.com/noixdev/hortix/internal/restores"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/target"
)

// listTimeout bounds the listing of one target's archives.
const listTimeout = 30 * time.Second

// newRestores builds the restore store, the archive lister and the
// orchestrator over the hub's services. It runs after newHub built them.
func (h *hubProc) newRestores() {
	db := h.st.DB()
	h.restoreStore = &restores.Store{DB: db, Now: h.d.Now}
	h.archives = &restores.Lister{
		Catalog: h.catalog, Runs: h.runs, Store: h.restoreStore, Targets: target.FromSpec, Timeout: listTimeout,
	}
	h.restores = &restores.Orchestrator{
		Store: h.restoreStore, Lister: h.archives, Catalog: h.catalog,
		Push: h.reg.Push, Online: h.reg.Online, Running: h.jobRunning,
		HubKey: func(ctx context.Context) (age.Identity, error) { return hubkey.Identity(ctx, h.st, h.box) },
		ConnectedAt: func(ctx context.Context, agentID uuid.UUID) (time.Time, bool) {
			if at, ok := hubrpc.ConnectedAt(ctx); ok {
				return at, true
			}
			return h.reg.OnlineSince(agentID)
		},
		Notify: h.notify, Drain: h.drain, Now: h.d.Now, Log: h.log,
	}
}

// jobRunning reports whether the newest run of the job is running.
func (h *hubProc) jobRunning(ctx context.Context, key runs.JobKey) (bool, error) {
	last, err := h.runs.List(ctx, runs.Filter{AgentID: &key.AgentID, Job: key.Job, Limit: 1})
	if err != nil {
		return false, fmt.Errorf("find the last run of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return len(last) == 1 && last[0].Status == runs.StatusRunning, nil
}
