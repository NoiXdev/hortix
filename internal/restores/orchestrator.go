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
	"github.com/noixdev/hortix/internal/hubkey"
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
)

// InvalidError is a plan request whose Field names nothing restorable.
type InvalidError struct {
	// Field is the request field: target_agent, archive_key or target_id.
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
// request carries goes to the agent in the message only; it is never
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
		TargetSpec(ctx context.Context, id string) (*agentpb.TargetSpec, error)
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

// PlanRequest asks to plan restoring ArchiveKey (an archive of Job of
// SourceAgentID on target TargetID) onto the same job of TargetAgentID.
// Key is an uploaded age identity ("" for none); By is the user asking.
type PlanRequest struct {
	SourceAgentID uuid.UUID
	Job           string
	ArchiveKey    string
	TargetID      string
	TargetAgentID uuid.UUID
	Selection     Selection
	Key           string
	By            string
}

// Plan stores a planning restore and asks the target agent to plan it.
// When the hub does not know the archive's manifest the agent reads it
// from the archive and needs an identity: the request's key, else the hub
// key, else ErrKeyRequired. A plan that never reached the agent ends
// plan_failed and is ErrAgentOffline; one whose delivery is unknown stays
// planning until the agent answers or the planning expiry.
func (o *Orchestrator) Plan(ctx context.Context, r PlanRequest) (Restore, error) {
	spec, err := o.checkPlan(ctx, r)
	if err != nil {
		return Restore{}, err
	}
	if !o.Online(r.TargetAgentID) {
		return Restore{}, ErrAgentOffline
	}
	manifest, err := o.Lister.ManifestFor(ctx, runs.JobKey{AgentID: r.SourceAgentID, Job: r.Job}, r.ArchiveKey)
	var identity []byte
	switch {
	case errors.Is(err, ErrNoManifest):
		if identity, err = o.identity(ctx, r.Key); err != nil {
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
		RestoreId: row.ID.String(), Job: row.Job, Selection: selectionPB(row.Selection), Identity: identity,
		Source: &agentpb.RestoreSource{Target: spec, ArchiveKey: row.ArchiveKey, ManifestJson: manifest},
	}}}
	o.log().InfoContext(ctx, "restore planning", "restore_id", row.ID.String(), "agent_id", row.TargetAgentID.String(),
		"job", row.Job, "archive_key", row.ArchiveKey, "by", r.By)
	if err := o.Push(row.TargetAgentID, msg); err != nil {
		if err := o.planNotSent(ctx, row, err); err != nil {
			return Restore{}, err
		}
	}
	return o.Store.Get(ctx, row.ID)
}

// checkPlan checks the request's target agent, archive and target and
// returns the target's spec.
func (o *Orchestrator) checkPlan(ctx context.Context, r PlanRequest) (*agentpb.TargetSpec, error) {
	j, err := o.Catalog.GetJob(ctx, r.TargetAgentID, r.Job)
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		return nil, &InvalidError{Field: "target_agent", Detail: "the host has no job " + r.Job}
	case err != nil:
		return nil, fmt.Errorf("plan restore: %w", err)
	case j.AgentRevoked:
		return nil, &InvalidError{Field: "target_agent", Detail: "the host is revoked"}
	case !j.Present:
		return nil, &InvalidError{Field: "target_agent", Detail: "the host has no job " + r.Job}
	}
	if !strings.HasPrefix(r.ArchiveKey, r.SourceAgentID.String()+"/"+r.Job+"/") {
		return nil, &InvalidError{Field: "archive_key", Detail: "the archive is not one of the job's"}
	}
	spec, err := o.Catalog.TargetSpec(ctx, r.TargetID)
	if errors.Is(err, catalog.ErrNotFound) {
		return nil, &InvalidError{Field: "target_id", Detail: "no such target"}
	}
	if err != nil {
		return nil, fmt.Errorf("plan restore: %w", err)
	}
	return spec, nil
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
// then RestoreRun to the target agent with the identity (the request's
// key, else the hub key, else ErrKeyRequired). A RestoreRun that never
// reached the agent puts the restore back to planned and is
// ErrAgentOffline; one whose delivery is unknown keeps it running, and the
// agent's in-flight report on its next connect settles it.
func (o *Orchestrator) Start(ctx context.Context, id uuid.UUID, key string) (Restore, error) {
	r, spec, identity, err := o.claim(ctx, id, key)
	if err != nil {
		return Restore{}, err
	}
	msg := &agentpb.HubMessage{Body: &agentpb.HubMessage_RestoreRun{RestoreRun: &agentpb.RestoreRun{
		RestoreId: r.ID.String(), Job: r.Job, Selection: selectionPB(r.Selection), Identity: identity,
		Source: &agentpb.RestoreSource{Target: spec, ArchiveKey: r.ArchiveKey, ManifestJson: r.ManifestJSON},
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

// claim checks that restore id may start and moves it to running. It
// returns the running restore, its target's spec and the identity.
func (o *Orchestrator) claim(ctx context.Context, id uuid.UUID, key string) (Restore, *agentpb.TargetSpec, []byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r, err := o.Store.Get(ctx, id)
	if err != nil {
		return Restore{}, nil, nil, err
	}
	if r.State != StatePlanned {
		return Restore{}, nil, nil, ErrNotReady
	}
	if err := o.checkStart(ctx, r); err != nil {
		return Restore{}, nil, nil, err
	}
	spec, err := o.Catalog.TargetSpec(ctx, r.TargetID)
	if err != nil {
		return Restore{}, nil, nil, fmt.Errorf("start restore: load target %s: %w", r.TargetID, err)
	}
	identity, err := o.identity(ctx, key)
	if err != nil {
		return Restore{}, nil, nil, err
	}
	if err := o.Store.MarkRunning(ctx, id); errors.Is(err, ErrState) {
		return Restore{}, nil, nil, ErrNotReady
	} else if err != nil {
		return Restore{}, nil, nil, err
	}
	r.State = StateRunning
	return r, spec, identity, nil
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
	if errors.Is(err, catalog.ErrNotFound) {
		return ErrNoPolicy
	}
	if err != nil {
		return fmt.Errorf("start restore: %w", err)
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

// HubKeyKept reports whether the hub keeps its private key, so a request
// needs no uploaded key.
func (o *Orchestrator) HubKeyKept(ctx context.Context) bool {
	_, err := o.HubKey(ctx)
	if err != nil && !errors.Is(err, hubkey.ErrNotKept) {
		o.log().WarnContext(ctx, "read the hub key", "error", err)
	}
	return err == nil
}

// identity returns the age identity for the agent: the uploaded key as the
// trimmed text given, else the hub key, else ErrKeyRequired.
func (o *Orchestrator) identity(ctx context.Context, key string) ([]byte, error) {
	if strings.TrimSpace(key) != "" {
		return uploadedKey(key)
	}
	id, err := o.HubKey(ctx)
	if errors.Is(err, hubkey.ErrNotKept) {
		return nil, ErrKeyRequired
	}
	if err != nil {
		// hubkey's errors never carry key material.
		return nil, fmt.Errorf("load the hub key: %w", err)
	}
	x, ok := id.(*age.X25519Identity)
	if !ok {
		return nil, fmt.Errorf("load the hub key: unexpected identity type %T", id)
	}
	return []byte(x.String()), nil
}

// uploadedKey returns key trimmed, with CRLF line ends made LF (a key
// file saved on Windows), or ErrBadKey when it holds no age identity.
func uploadedKey(key string) ([]byte, error) {
	k := strings.TrimSpace(strings.ReplaceAll(key, "\r\n", "\n"))
	ids, err := age.ParseIdentities(strings.NewReader(k))
	if err != nil || len(ids) == 0 {
		return nil, ErrBadKey
	}
	return []byte(k), nil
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
