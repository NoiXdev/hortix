package hubserver

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/hub"
	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/hubrpc"
	"github.com/noixdev/hortix/internal/monitor"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/restores"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

// hubProc is one running hub: its services and the current config file.
type hubProc struct {
	d   Deps
	log *slog.Logger
	cfg atomic.Pointer[config.File]

	st      *store.Store
	box     *secretbox.Box
	ca      *ca.CA
	enroll  *enroll.Service
	catalog *catalog.Catalog
	auth    *auth.Service
	setup   *auth.Setup
	runs    *runs.Service
	notify  *notify.Service
	reg     *hubrpc.Registry
	inv     *hub.Inventory
	pusher  *hub.PolicyPusher
	// pushAll pushes every online agent's policy (h.pusher; tests swap it).
	pushAll func(context.Context) error
	keys    *hubKeys
	// keyLog logs how encryption.agents entries meet the hosts after an
	// enrolment, rename, revoke or config apply.
	keyLog agentKeyLog
	// The restores: records, archive listing and orchestration (the API
	// reaches them through an adapter, Plan 5 Task 6).
	restoreStore *restores.Store
	archives     *restores.Lister
	restores     *restores.Orchestrator
	// alerts hears of every newly stored final run (h.notify; tests swap it).
	alerts hub.Alerts
	// drain ends the work that outlives an agent stream (the reads and the
	// alert after a stored result); shutdown cancels it when its budget is
	// nearly spent.
	drain       context.Context
	cancelDrain context.CancelFunc

	// reloadMu serializes reloads (SIGHUP and the API).
	reloadMu sync.Mutex
}

// newHub builds the services over st; every one of them uses d.Now.
func newHub(f config.File, d Deps, st *store.Store, box *secretbox.Box) *hubProc {
	h := &hubProc{d: d, log: d.Log, st: st, box: box}
	h.drain, h.cancelDrain = context.WithCancel(context.Background())
	h.cfg.Store(&f)
	db := st.DB()
	h.ca = ca.New(st, box, d.Now)
	h.enroll = enroll.New(db, d.Now)
	h.catalog = catalog.New(db, box, d.Now)
	h.keyLog = catalog.NewKeyLog(h.catalog, d.Log)
	h.auth = &auth.Service{DB: db, Now: d.Now, Log: d.Log, Box: box}
	h.setup = &auth.Setup{Store: st, Service: h.auth}
	h.runs = &runs.Service{DB: db, Now: d.Now, Log: d.Log, Drain: h.drain}
	h.notify = &notify.Service{
		DB: db, Catalog: h.catalog, Secrets: h.catalog, Now: d.Now, Log: d.Log,
		PublicURL: f.Hub.PublicURL, Version: d.Version,
	}
	h.alerts = h.notify
	h.reg = hubrpc.NewRegistry(d.Now)
	h.keys = &hubKeys{st: st, box: box, cfg: h.cfg.Load, log: d.Log}
	h.pusher = &hub.PolicyPusher{
		DB: db, Catalog: h.catalog, Registry: h.reg,
		Recipients: h.keys.Recipients,
		// Ruling R1: the hub sends no zone; agents use their agent.timezone.
		Timezone: func(uuid.UUID) string { return "" },
		Log:      h.log,
	}
	h.pushAll = h.pusher.PushAll
	h.inv = &hub.Inventory{DB: db, Now: d.Now, OnChange: func(ctx context.Context, agentID uuid.UUID) {
		if err := h.pusher.PushAgent(ctx, agentID); err != nil {
			h.log.WarnContext(ctx, "push policy after inventory change", "agent_id", agentID.String(), "error", err)
		}
	}}
	h.newRestores()
	h.enroll.SetRevokeHook(h.revoked)
	return h
}

// revoked runs after an agent was revoked: it cuts the agent's live
// streams and ends its active restores, which it will never report on.
// The restores end even if the revoking request goes away meanwhile; a
// failure is logged (the revoke itself stands).
func (h *hubProc) revoked(ctx context.Context, agentID uuid.UUID) {
	h.reg.Cut(agentID)
	h.keyLog.NameFreed(ctx, agentID)
	if err := h.restores.AgentRevoked(context.WithoutCancel(ctx), agentID); err != nil {
		h.log.ErrorContext(ctx, "end the restores of a revoked agent", "agent_id", agentID.String(), "error", err)
	}
}

// monitor returns the missed-run and offline monitor of a hub that started
// at started; the missed grace is read from the current file on every check.
func (h *hubProc) monitor(started time.Time) *monitor.Monitor {
	return &monitor.Monitor{
		DB: h.st.DB(), Catalog: h.catalog, Runs: h.runs, Enroll: h.enroll, Online: h.reg, Notify: h.notify,
		Now: h.d.Now, Started: started, Grace: func() time.Duration { return h.cfg.Load().Hub.MissedGrace }, Log: h.log,
	}
}

// prepare runs the startup steps before the listeners open.
func (h *hubProc) prepare(ctx context.Context) error {
	if err := h.ca.Ensure(ctx); err != nil {
		return fmt.Errorf("ensure CA: %w", err)
	}
	if _, err := hubkey.Ensure(ctx, h.st, h.box); err != nil {
		return fmt.Errorf("ensure hub key: %w", err)
	}
	if err := h.keys.applyPolicy(ctx); err != nil {
		return fmt.Errorf("apply keep_private_key: %w", err)
	}
	if _, err := h.apply(ctx, *h.cfg.Load()); err != nil {
		return fmt.Errorf("apply config: %w", err)
	}
	return h.logSetupToken(ctx)
}

// apply makes the file's targets, policies, credentials and users the
// managed items. Reconcile warnings are logged and returned, and so is
// (at info level) every encryption.agents entry that matches no host.
func (h *hubProc) apply(ctx context.Context, f config.File) ([]string, error) {
	warnings, err := h.catalog.Reconcile(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("reconcile catalog: %w", err)
	}
	for _, w := range warnings {
		h.log.WarnContext(ctx, "config", "warning", w)
	}
	h.keyLog.Unmatched(ctx)
	if err := h.auth.ReconcileUsers(ctx, f.Users); err != nil {
		return nil, err
	}
	return warnings, nil
}

// logSetupToken logs the setup token while no user exists. It is the one
// secret the hub ever logs: it is how the first admin is created.
func (h *hubProc) logSetupToken(ctx context.Context) error {
	need, err := h.setup.NeedsSetup(ctx)
	if err != nil {
		return fmt.Errorf("check setup: %w", err)
	}
	if !need {
		return nil
	}
	tok, err := h.setup.SetupToken(ctx)
	if err != nil {
		return fmt.Errorf("setup token: %w", err)
	}
	h.log.WarnContext(ctx, "no users yet: open "+setupHint(h.cfg.Load().Hub.PublicURL)+" and create the first admin with the setup token", "setup_token", tok)
	return nil
}

// setupHint is where the setup log line sends the first admin:
// <public_url>/setup, or the web UI's /setup page when no public URL is set.
func setupHint(publicURL string) string {
	if u := strings.TrimRight(publicURL, "/"); u != "" {
		return u + "/setup"
	}
	return "/setup on the web UI"
}

// signLocal enrolls the embedded agent in-process (Local.Sign).
func (h *hubProc) signLocal(ctx context.Context, csrPEM []byte, name string) (uuid.UUID, []byte, []byte, error) {
	id, err := h.enroll.RegisterLocal(ctx, name)
	if err != nil {
		return uuid.Nil, nil, nil, err
	}
	certPEM, cert, err := h.ca.SignAgentCSR(csrPEM, id, name)
	if err != nil {
		return uuid.Nil, nil, nil, fmt.Errorf("sign local agent certificate: %w", err)
	}
	if err := h.enroll.RegisterCert(ctx, id, ca.SerialHex(cert), cert.NotAfter); err != nil {
		return uuid.Nil, nil, nil, fmt.Errorf("register local agent certificate: %w", err)
	}
	h.enrolled(ctx, id)
	return id, certPEM, h.ca.CAPEM(), nil
}

// agentKeyLog is the hub log of how config keys meet the hosts
// (*catalog.KeyLog).
type agentKeyLog interface {
	NameTaken(ctx context.Context, agentID uuid.UUID)
	NameFreed(ctx context.Context, agentID uuid.UUID)
	NameVacated(ctx context.Context, name string)
	Unmatched(ctx context.Context)
}

// enrolPushTimeout bounds the policy push after an enrolment, as the API
// bounds its pushes after a mutation.
const enrolPushTimeout = 2 * time.Minute

// enrolled runs after an agent enrolled (over gRPC or as the embedded
// agent). Config keys of encryption.agents apply by name to the one active
// agent that has it, so a new namesake makes an entry ambiguous for the
// agents enrolled before: every online agent gets its policy again. The new
// agent is not connected yet and gets its own when it connects. The push
// outlives the enrolment, bounded by enrolPushTimeout and the hub's drain;
// a failure is logged. Whether the new name now gets or makes ambiguous a
// config entry is logged first, in the same goroutine: the enrol path must
// not block on the store's write lock.
func (h *hubProc) enrolled(_ context.Context, agentID uuid.UUID) {
	ctx, cancel := context.WithTimeout(h.drain, enrolPushTimeout)
	go func() {
		defer cancel()
		h.keyLog.NameTaken(ctx, agentID)
		if err := h.pushAll(ctx); err != nil {
			h.log.ErrorContext(ctx, "push policies after an enrolment", "agent_id", agentID.String(), "error", err)
		}
	}()
}
