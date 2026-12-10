package hubserver

import (
	"context"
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
		Push: h.reg.Push, Online: h.reg.Online, Running: h.runs.Running,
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

// restoreAPI is the restore service the API uses: the orchestrator plans
// and starts, the store reads restores, the lister lists archives.
type restoreAPI struct {
	*restores.Orchestrator
	store  *restores.Store
	lister *restores.Lister
}

// Get returns one restore.
func (a restoreAPI) Get(ctx context.Context, id uuid.UUID) (restores.Restore, error) {
	return a.store.Get(ctx, id)
}

// List returns the restores that started, newest first.
func (a restoreAPI) List(ctx context.Context, f restores.ListFilter) ([]restores.Restore, error) {
	return a.store.List(ctx, f)
}

// ListArchives lists the job's archives on every target.
func (a restoreAPI) ListArchives(ctx context.Context, key runs.JobKey) (restores.Listing, error) {
	return a.lister.List(ctx, key)
}
