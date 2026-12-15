package restores

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/delivery"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
)

// The orchestrator's refusals. The API maps each to its status and detail.
var (
	// ErrAgentOffline means the target agent has no live stream, or the
	// request never reached it. It is delivery.ErrAgentOffline.
	ErrAgentOffline = delivery.ErrAgentOffline
	// ErrBusy means a restore of the job on the target agent is active.
	ErrBusy = errors.New("a restore of this job is already active")
	// ErrJobRunning means the job's last run is running.
	ErrJobRunning = errors.New("the job is running")
	// ErrNoPolicy means no policy applies to the job on the target agent.
	ErrNoPolicy = errors.New("no policy applies to the job")
	// ErrNotReady means the restore is not planned.
	ErrNotReady = errors.New("the restore is not ready to start")
	// ErrKeyRequired means the request needs an age identity and the hub
	// does not keep its own.
	ErrKeyRequired = errors.New("the hub does not keep its private key; upload the key file")
	// ErrBadKey means the uploaded key is not an age identity. It never
	// carries the key.
	ErrBadKey = errors.New("the key could not be read")
	// ErrTargetGone means the storage target of a planned restore's
	// archive was deleted since planning.
	ErrTargetGone = errors.New("the archive's storage target no longer exists")
)

// InvalidError is a request whose Field names nothing restorable.
type InvalidError struct {
	// Field is the request field: target_agent, archive_key or target_id
	// (Plan), or job (Start: the job left the host since planning).
	Field  string
	Detail string
}

func (e *InvalidError) Error() string { return e.Field + ": " + e.Detail }

// Push results the orchestrator stores in a restore that never reached the
// agent.
const (
	errPlanOffline = "agent offline"
	errPlanNotSent = "the request could not be sent to the host"
)

// Orchestrator runs restores over the agent streams: it plans and starts
// them for the API and applies what the agents report. The age identity a
// request carries (else the hub key) never leaves the hub: the hub reads
// the archive's age header from the target, unwraps its file key and sends
// the agent only that key, which opens that one archive. Neither is ever
// stored, logged or part of an error.
//
// Starting is the hub's compare-and-set from planned to running, and only
// the winner sends RestoreRun: the agent runs a restore again only if it
// is sent RestoreRun again, which the hub then never does.
type Orchestrator struct {
	Store   *Store
	Lister  *Lister
	Catalog interface {
		GetJob(ctx context.Context, agentID uuid.UUID, job string) (catalog.Job, error)
		// AgentTargetSpec is the target as the agent gets it: with the
		// agent's own key when it has one.
		AgentTargetSpec(ctx context.Context, id string, agentID uuid.UUID) (*agentpb.TargetSpec, error)
		PolicyApplies(ctx context.Context, j catalog.Job) (bool, error)
	}
	// Push sends a message to the agent (hubrpc.Registry.Push).
	Push func(agentID uuid.UUID, m *agentpb.HubMessage) error
	// Online reports whether the agent has a live stream.
	Online func(agentID uuid.UUID) bool
	// Running reports whether the last run of the job is running.
	Running func(ctx context.Context, key runs.JobKey) (bool, error)
	// HubKey returns the hub's private key (hubkey.Identity):
	// hubkey.ErrNotKept when the hub does not keep it.
	HubKey func(ctx context.Context) (age.Identity, error)
	// ConnectedAt returns when the agent stream a message arrived on (ctx
	// is the stream's) registered; false when it is unknown.
	ConnectedAt func(ctx context.Context, agentID uuid.UUID) (time.Time, bool)
	// Notify, when set, receives restore_finished and restore_failed.
	Notify interface {
		Emit(ctx context.Context, ev notify.Event, dedupeKey string) error
	}
	// Drain, when set, ends a notification that outlives its stream (see
	// hub.Sink.Drain).
	Drain context.Context
	Now   func() time.Time
	Log   *slog.Logger

	// mu serialises the active check with Create (Plan) and with
	// MarkRunning (Start), so two requests never both pass it.
	mu sync.Mutex
}

// Plan stores a planning restore and asks the target agent to plan it.
// When the hub does not know the archive's manifest the agent reads it
// from the archive and needs its file key, unwrapped with the request's
// key, else the hub key, else ErrKeyRequired (ErrWrongKey when it does not
// open the archive). A plan that never reached the agent ends
// plan_failed and is ErrAgentOffline; one whose delivery is unknown stays
// planning until the agent answers or the planning expiry.
func (o *Orchestrator) Plan(ctx context.Context, r PlanRequest) (Restore, error) {
	spec, prov, err := o.checkPlan(ctx, r)
	if err != nil {
		return Restore{}, err
	}
	if !o.Online(r.TargetAgentID) {
		return Restore{}, ErrAgentOffline
	}
	manifest, err := o.Lister.ManifestFor(ctx, runs.JobKey{AgentID: r.SourceAgentID, Job: r.Job}, r.ArchiveKey)
	var fileKey []byte
	switch {
	case errors.Is(err, ErrNoManifest):
		if fileKey, err = o.fileKey(ctx, r.TargetID, r.ArchiveKey, r.Key); err != nil {
			return Restore{}, err
		}
	case err != nil:
		return Restore{}, fmt.Errorf("plan restore: %w", err)
	case strings.TrimSpace(r.Key) != "":
		// Not needed, but a key the admin gave must be readable.
		if _, err := uploadedKey(r.Key); err != nil {
			return Restore{}, err
		}
	}
	row := Restore{
		ID: uuid.New(), SourceAgentID: r.SourceAgentID, Job: r.Job, TargetID: r.TargetID, ArchiveKey: r.ArchiveKey,
		TargetAgentID: r.TargetAgentID, Selection: r.Selection, State: StatePlanning, ManifestJSON: manifest, CreatedBy: r.By,
	}
	if err := o.createIdle(ctx, row); err != nil {
		return Restore{}, err
	}
	msg := &agentpb.HubMessage{Body: &agentpb.HubMessage_RestorePlan{RestorePlan: &agentpb.RestorePlan{
		RestoreId: row.ID.String(), Job: row.Job, Selection: selectionPB(row.Selection), FileKey: fileKey,
		Source: &agentpb.RestoreSource{Target: spec, ArchiveKey: row.ArchiveKey, ManifestJson: manifest,
			ArchiveSha256: prov.SHA256, SourceAgentId: row.SourceAgentID.String()},
	}}}
	o.log().InfoContext(ctx, "restore planning", "restore_id", row.ID.String(), "agent_id", row.TargetAgentID.String(),
		"job", row.Job, "archive_key", row.ArchiveKey, "by", r.By)
	if !prov.Recorded {
		o.log().WarnContext(ctx, "restore of an unverified archive allowed", "restore_id", row.ID.String(),
			"archive_key", row.ArchiveKey, "by", r.By)
	}
	if err := o.Push(row.TargetAgentID, msg); err != nil {
		if err := o.planNotSent(ctx, row, err); err != nil {
			return Restore{}, err
		}
	}
	return o.Store.Get(ctx, row.ID)
}

// checkPlan checks the request's target agent, archive and target and
// returns the target's spec and what the hub knows of the archive. An
// archive the job's agent never reported is refused unless the request
// allows unverified archives.
func (o *Orchestrator) checkPlan(ctx context.Context, r PlanRequest) (*agentpb.TargetSpec, Provenance, error) {
	j, err := o.Catalog.GetJob(ctx, r.TargetAgentID, r.Job)
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		return nil, Provenance{}, &InvalidError{Field: "target_agent", Detail: "the host has no job " + r.Job}
	case err != nil:
		return nil, Provenance{}, fmt.Errorf("plan restore: %w", err)
	case j.AgentRevoked:
		return nil, Provenance{}, &InvalidError{Field: "target_agent", Detail: "the host is revoked"}
	case !j.Present:
		return nil, Provenance{}, &InvalidError{Field: "target_agent", Detail: "the host has no job " + r.Job}
	}
	if !strings.HasPrefix(r.ArchiveKey, r.SourceAgentID.String()+"/"+r.Job+"/") {
		return nil, Provenance{}, &InvalidError{Field: "archive_key", Detail: "the archive is not one of the job's"}
	}
	spec, err := o.Catalog.AgentTargetSpec(ctx, r.TargetID, r.TargetAgentID)
	if errors.Is(err, catalog.ErrNotFound) {
		return nil, Provenance{}, &InvalidError{Field: "target_id", Detail: "no such target"}
	}
	if err != nil {
		return nil, Provenance{}, fmt.Errorf("plan restore: %w", err)
	}
	prov, err := o.Lister.Provenance(ctx, runs.JobKey{AgentID: r.SourceAgentID, Job: r.Job}, r.ArchiveKey, r.TargetID)
	if err != nil {
		return nil, Provenance{}, fmt.Errorf("plan restore: %w", err)
	}
	if !prov.Recorded && !r.AllowUnverified {
		return nil, Provenance{}, &InvalidError{Field: "archive_key",
			Detail: "the hub has no record of this archive from its host, so it may have been put on the target by someone else; allow unverified archives to restore it anyway"}
	}
	return spec, prov, nil
}

// createIdle stores row unless a restore of its job on its agent is
// active: ErrBusy.
func (o *Orchestrator) createIdle(ctx context.Context, row Restore) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	active, err := o.Store.Active(ctx, row.TargetAgentID, row.Job)
	if err != nil {
		return fmt.Errorf("plan restore: %w", err)
	}
	if active {
		return ErrBusy
	}
	return o.Store.Create(ctx, row)
}

// planNotSent handles a RestorePlan push that failed with pushErr. Delivery
// unknown keeps the restore planning (nil); a plan that was not sent ends
// plan_failed, and the error says why.
func (o *Orchestrator) planNotSent(ctx context.Context, row Restore, pushErr error) error {
	attrs := []any{"restore_id", row.ID.String(), "agent_id", row.TargetAgentID.String(), "error", pushErr}
	if errors.Is(pushErr, delivery.ErrPushTimeout) {
		o.log().WarnContext(ctx, "restore plan delivery unknown; waiting for the agent's answer", attrs...)
		return nil
	}
	text, ret := errPlanOffline, ErrAgentOffline
	if !errors.Is(pushErr, delivery.ErrAgentOffline) {
		text, ret = errPlanNotSent, fmt.Errorf("send the restore plan: %w", pushErr)
	}
	o.log().WarnContext(ctx, "restore plan not sent", attrs...)
	failed := &agentpb.RestorePlanned{RestoreId: row.ID.String(), Error: text}
	if err := o.Store.SetPlanned(ctx, row.TargetAgentID, failed); err != nil {
		return fmt.Errorf("fail the unsent restore plan: %w", err)
	}
	return ret
}

// Start starts a planned restore: the hub's compare-and-set to running,
// then RestoreRun to the target agent with the archive's file key
// (unwrapped with the request's key, else the hub key, else
// ErrKeyRequired) and the plan lines the
// admin confirmed, which the agent checks against the host before any
// change. key is an uploaded age
// identity ("" for none): a secret, never stored, logged or echoed. A
// RestoreRun that never reached the agent puts the restore back to
// planned and is ErrAgentOffline; one whose delivery is unknown keeps it
// running, and the agent's in-flight report on its next connect settles
// it.
func (o *Orchestrator) Start(ctx context.Context, id uuid.UUID, key string) (Restore, error) {
	prov, err := o.provenanceOf(ctx, id)
	if err != nil {
		return Restore{}, err
	}
	// The file key is read from the target outside the lock; claim then
	// checks the restore and moves it to running.
	r, err := o.startable(ctx, id)
	if err != nil {
		return Restore{}, err
	}
	fileKey, err := o.fileKey(ctx, r.TargetID, r.ArchiveKey, key)
	if err != nil {
		return Restore{}, err
	}
	r, spec, err := o.claim(ctx, id)
	if err != nil {
		return Restore{}, err
	}
	var lines []string
	if r.Plan != nil {
		lines = r.Plan.Lines
	}
	msg := &agentpb.HubMessage{Body: &agentpb.HubMessage_RestoreRun{RestoreRun: &agentpb.RestoreRun{
		RestoreId: r.ID.String(), Job: r.Job, Selection: selectionPB(r.Selection), FileKey: fileKey,
		Source: &agentpb.RestoreSource{Target: spec, ArchiveKey: r.ArchiveKey, ManifestJson: r.ManifestJSON,
			ArchiveSha256: prov.SHA256, SourceAgentId: r.SourceAgentID.String()},
		ExpectedLines: lines,
	}}}
	o.log().InfoContext(ctx, "restore starting", "restore_id", r.ID.String(), "agent_id", r.TargetAgentID.String(), "job", r.Job)
	if err := o.Push(r.TargetAgentID, msg); err != nil {
		attrs := []any{"restore_id", r.ID.String(), "agent_id", r.TargetAgentID.String(), "error", err}
		if errors.Is(err, delivery.ErrPushTimeout) {
			o.log().WarnContext(ctx, "restore start delivery unknown; the agent's report settles it", attrs...)
			return o.Store.Get(ctx, id)
		}
		o.log().WarnContext(ctx, "restore start not sent", attrs...)
		if rerr := o.Store.RevertToPlanned(ctx, id); rerr != nil {
			return Restore{}, fmt.Errorf("revert the unsent restore start: %w", rerr)
		}
		if errors.Is(err, delivery.ErrAgentOffline) {
			return Restore{}, ErrAgentOffline
		}
		return Restore{}, fmt.Errorf("send the restore start: %w", err)
	}
	return o.Store.Get(ctx, id)
}

// startable returns restore id when it is planned; claim runs the full
// checks under the lock.
func (o *Orchestrator) startable(ctx context.Context, id uuid.UUID) (Restore, error) {
	r, err := o.Store.Get(ctx, id)
	if err != nil {
		return Restore{}, err
	}
	if r.State != StatePlanned {
		return Restore{}, ErrNotReady
	}
	return r, nil
}

// claim checks that restore id may start and moves it to running. It
// returns the running restore and its target's spec.
func (o *Orchestrator) claim(ctx context.Context, id uuid.UUID) (Restore, *agentpb.TargetSpec, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r, spec, err := o.ready(ctx, id)
	if err != nil {
		return Restore{}, nil, err
	}
	if err := o.Store.MarkRunning(ctx, id); errors.Is(err, ErrState) {
		return Restore{}, nil, ErrNotReady
	} else if err != nil {
		return Restore{}, nil, err
	}
	r.State = StateRunning
	return r, spec, nil
}

// ready checks that restore id is planned and may start; o.mu is held.
func (o *Orchestrator) ready(ctx context.Context, id uuid.UUID) (Restore, *agentpb.TargetSpec, error) {
	r, err := o.Store.Get(ctx, id)
	if err != nil {
		return Restore{}, nil, err
	}
	if r.State != StatePlanned {
		return Restore{}, nil, ErrNotReady
	}
	if err := o.checkStart(ctx, r); err != nil {
		return Restore{}, nil, err
	}
	spec, err := o.Catalog.AgentTargetSpec(ctx, r.TargetID, r.TargetAgentID)
	if errors.Is(err, catalog.ErrNotFound) {
		return Restore{}, nil, ErrTargetGone
	}
	if err != nil {
		return Restore{}, nil, fmt.Errorf("start restore: load target %s: %w", r.TargetID, err)
	}
	return r, spec, nil
}

// provenanceOf is what the hub knows of restore id's archive; an unknown
// restore has none, and claim then reports it.
func (o *Orchestrator) provenanceOf(ctx context.Context, id uuid.UUID) (Provenance, error) {
	r, err := o.Store.Get(ctx, id)
	if err != nil {
		return Provenance{}, nil //nolint:nilerr // claim reads the row again and reports the error
	}
	prov, err := o.Lister.Provenance(ctx, runs.JobKey{AgentID: r.SourceAgentID, Job: r.Job}, r.ArchiveKey, r.TargetID)
	if err != nil {
		return Provenance{}, fmt.Errorf("start restore: %w", err)
	}
	return prov, nil
}

// checkStart checks the target agent and job of planned restore r.
func (o *Orchestrator) checkStart(ctx context.Context, r Restore) error {
	if !o.Online(r.TargetAgentID) {
		return ErrAgentOffline
	}
	active, err := o.Store.Active(ctx, r.TargetAgentID, r.Job)
	if err != nil {
		return fmt.Errorf("start restore: %w", err)
	}
	if active {
		return ErrBusy
	}
	running, err := o.Running(ctx, runs.JobKey{AgentID: r.TargetAgentID, Job: r.Job})
	if err != nil {
		return fmt.Errorf("start restore: %w", err)
	}
	if running {
		return ErrJobRunning
	}
	j, err := o.Catalog.GetJob(ctx, r.TargetAgentID, r.Job)
	if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		return fmt.Errorf("start restore: %w", err)
	}
	if err != nil || !j.Present {
		return &InvalidError{Field: "job", Detail: "the job is no longer on the host"}
	}
	ok, err := o.Catalog.PolicyApplies(ctx, j)
	if err != nil {
		return fmt.Errorf("start restore: %w", err)
	}
	if !ok {
		return ErrNoPolicy
	}
	return nil
}

func selectionPB(s Selection) *agentpb.RestoreSelection {
	return &agentpb.RestoreSelection{All: s.All, Paths: s.Paths, IncludeGlobals: s.IncludeGlobals}
}

func (o *Orchestrator) now() time.Time {
	if o.Now == nil {
		return time.Now().UTC()
	}
	return o.Now().UTC()
}

func (o *Orchestrator) log() *slog.Logger {
	if o.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return o.Log
}
