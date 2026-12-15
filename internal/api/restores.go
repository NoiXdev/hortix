package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/restores"
	"github.com/noixdev/hortix/internal/runs"
)

// maxKeyLength bounds an uploaded age identity; a key file holds one
// identity of 74 characters plus comments. The maxLength tags of the key
// fields repeat it.
const maxKeyLength = 16384

// Restores is the restore service as the API uses it: the orchestrator,
// the stored restores and the archive listing. The key Plan and Start take
// is a secret the API never stores, logs, audits or echoes.
type Restores interface {
	Plan(ctx context.Context, r restores.PlanRequest) (restores.Restore, error)
	Start(ctx context.Context, id uuid.UUID, key string) (restores.Restore, error)
	HubKeyKept(ctx context.Context) bool
	Get(ctx context.Context, id uuid.UUID) (restores.Restore, error)
	List(ctx context.Context, f restores.ListFilter) ([]restores.Restore, error)
	ListArchives(ctx context.Context, key runs.JobKey) (restores.Listing, error)
}

type archivesOutput struct {
	Body struct {
		Archives     []archiveView     `json:"archives" doc:"Newest first"`
		TargetErrors []targetErrorView `json:"target_errors" doc:"The targets that could not be listed"`
		HubKeyKept   bool              `json:"hub_key_kept" doc:"The hub keeps its private key, so a restore needs no uploaded key"`
	}
}

// selectionInput is what a restore restores: every entry (all) or the
// entry paths in paths, never both.
type selectionInput struct {
	All            bool     `json:"all,omitempty" doc:"Restore every entry; exclusive with paths"`
	Paths          []string `json:"paths,omitempty" doc:"The entry paths to restore; exclusive with all"`
	IncludeGlobals bool     `json:"include_globals,omitempty" doc:"Also restore the database globals (roles)"`
}

type planRestoreInput struct {
	Body struct {
		SourceAgent string         `json:"source_agent" format:"uuid" doc:"The agent whose job made the archive"`
		Job         string         `json:"job" minLength:"1"`
		ArchiveKey  string         `json:"archive_key" minLength:"1" doc:"The archive's key as the archive listing gives it"`
		TargetID    string         `json:"target_id" minLength:"1" doc:"The storage target holding the archive"`
		TargetAgent string         `json:"target_agent" format:"uuid" doc:"The agent that restores; it must have the job"`
		Selection   selectionInput `json:"selection"`
		Key         string         `json:"key,omitempty" writeOnly:"true" maxLength:"16384" doc:"Write-only: the age identity (key file content) when the hub does not keep its private key and the hub does not know the archive's contents; passed to the host for this request only, never stored or returned"`
		// AllowUnverified is the admin's explicit consent to restore an
		// archive its host never reported.
		AllowUnverified bool `json:"allow_unverified,omitempty" doc:"Restore an archive the listing marks unverified (its host never reported it to this hub, e.g. after the hub's database was lost). Without it such an archive is refused"`
	}
}

type idOutput struct {
	Body struct {
		ID string `json:"id" format:"uuid"`
	}
}

type restoreIDInput struct {
	ID string `path:"id"`
}

type startRestoreInput struct {
	ID   string `path:"id"`
	Body struct {
		Confirm string `json:"confirm" doc:"The job name, typed to confirm"`
		Key     string `json:"key,omitempty" writeOnly:"true" maxLength:"16384" doc:"Write-only: the age identity (key file content) when the hub does not keep its private key; passed to the host for this request only, never stored or returned"`
	}
}

type restoreOutput struct {
	Body restoreView
}

type listRestoresInput struct {
	Agent string `query:"agent" doc:"Only restores onto this agent id"`
	Job   string `query:"job" doc:"Only restores of this job"`
	Limit int    `query:"limit" minimum:"1" maximum:"100" default:"20"`
}

type listRestoresOutput struct {
	Body struct {
		Restores []RestoreSummary `json:"restores" doc:"Restores that started, newest first"`
	}
}

func (s *server) restoreRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "list-archives", Method: http.MethodGet, Path: "/jobs/{agent}/{job}/archives",
		Summary: "The job's archives on every storage target",
	}, s.listArchives)
	route(s, admin, huma.Operation{
		OperationID: "plan-restore", Method: http.MethodPost, Path: "/restores", DefaultStatus: http.StatusAccepted,
		Summary: "Ask the target agent to plan restoring an archive",
	}, s.planRestore)
	route(s, viewer, huma.Operation{
		OperationID: "get-restore", Method: http.MethodGet, Path: "/restores/{id}",
		Summary: "One restore with its plan, progress and the archive's entries",
	}, s.getRestore)
	route(s, admin, huma.Operation{
		OperationID: "start-restore", Method: http.MethodPost, Path: "/restores/{id}/start", DefaultStatus: http.StatusAccepted,
		Summary: "Start a planned restore",
	}, s.startRestore)
	route(s, viewer, huma.Operation{
		OperationID: "list-restores", Method: http.MethodGet, Path: "/restores",
		Summary: "Restores that started, newest first",
	}, s.listRestores)
}

func (s *server) listArchives(ctx context.Context, in *jobInput) (*archivesOutput, error) {
	agentID, err := uuid.Parse(in.Agent)
	if err != nil {
		return nil, huma.Error404NotFound("job not found")
	}
	l, err := s.d.Restores.ListArchives(ctx, runs.JobKey{AgentID: agentID, Job: in.Job})
	if err != nil {
		return nil, err
	}
	out := &archivesOutput{}
	out.Body.Archives = make([]archiveView, 0, len(l.Archives))
	for _, a := range l.Archives {
		out.Body.Archives = append(out.Body.Archives, newArchiveView(a))
	}
	out.Body.TargetErrors = make([]targetErrorView, 0, len(l.TargetErrors))
	for _, e := range l.TargetErrors {
		out.Body.TargetErrors = append(out.Body.TargetErrors, targetErrorView(e))
	}
	out.Body.HubKeyKept = s.d.Restores.HubKeyKept(ctx)
	return out, nil
}

func (s *server) planRestore(ctx context.Context, in *planRestoreInput) (*idOutput, error) {
	b := &in.Body
	if b.Selection.All == (len(b.Selection.Paths) > 0) {
		return nil, fieldError("selection", "choose either all entries or a list of paths")
	}
	// The schema checked both ids are UUIDs.
	source, err := uuid.Parse(b.SourceAgent)
	if err != nil {
		return nil, fieldError("source_agent", "not an agent id")
	}
	target, err := uuid.Parse(b.TargetAgent)
	if err != nil {
		return nil, fieldError("target_agent", "not an agent id")
	}
	r, err := s.d.Restores.Plan(ctx, restores.PlanRequest{
		SourceAgentID: source, Job: b.Job, ArchiveKey: b.ArchiveKey, TargetID: b.TargetID, TargetAgentID: target,
		Selection: restores.Selection{All: b.Selection.All, Paths: b.Selection.Paths, IncludeGlobals: b.Selection.IncludeGlobals},
		Key:       b.Key, By: actor(ctx), AllowUnverified: b.AllowUnverified,
	})
	if err != nil {
		return nil, restoreErr(err)
	}
	out := &idOutput{}
	out.Body.ID = r.ID.String()
	return out, nil
}

func (s *server) getRestore(ctx context.Context, in *restoreIDInput) (*restoreOutput, error) {
	r, err := s.restore(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &restoreOutput{Body: s.restoreView(ctx, r)}, nil
}

func (s *server) startRestore(ctx context.Context, in *startRestoreInput) (*restoreOutput, error) {
	r, err := s.restore(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if in.Body.Confirm != r.Job {
		return nil, fieldError("confirm", "type the job name to confirm")
	}
	r, err = s.d.Restores.Start(ctx, r.ID, in.Body.Key)
	if err != nil {
		return nil, restoreErr(err)
	}
	s.audit(ctx, actor(ctx), "restore.start", r.TargetAgentID.String()+"/"+r.Job, restoreAudit{
		RestoreID: r.ID.String(), ArchiveKey: r.ArchiveKey, SourceAgentID: r.SourceAgentID.String(),
		Selection: auditSelection(r.Selection),
	})
	return &restoreOutput{Body: s.restoreView(ctx, r)}, nil
}

func (s *server) listRestores(ctx context.Context, in *listRestoresInput) (*listRestoresOutput, error) {
	f := restores.ListFilter{Job: in.Job, Limit: in.Limit}
	if in.Agent != "" {
		id, err := uuid.Parse(in.Agent)
		if err != nil {
			return nil, queryFieldError("agent", "agent must be an agent id")
		}
		f.AgentID = &id
	}
	rs, err := s.d.Restores.List(ctx, f)
	if err != nil {
		return nil, err
	}
	kept := s.d.Restores.HubKeyKept(ctx)
	out := &listRestoresOutput{}
	out.Body.Restores = make([]RestoreSummary, 0, len(rs))
	for _, r := range rs {
		out.Body.Restores = append(out.Body.Restores, newRestoreSummary(r, kept))
	}
	return out, nil
}

// restore looks up the restore of the path; a malformed id is not found.
func (s *server) restore(ctx context.Context, rawID string) (restores.Restore, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return restores.Restore{}, huma.Error404NotFound("restore not found")
	}
	r, err := s.d.Restores.Get(ctx, id)
	if err != nil {
		return restores.Restore{}, restoreErr(err)
	}
	return r, nil
}

// restoreAudit is the audit detail of a restore start. It never holds the
// key.
type restoreAudit struct {
	RestoreID     string `json:"restore_id"`
	ArchiveKey    string `json:"archive_key"`
	SourceAgentID string `json:"source_agent_id"`
	// Selection is "all" or the number of entry paths selected.
	Selection any `json:"selection"`
}

func auditSelection(sel restores.Selection) any {
	if sel.All {
		return "all"
	}
	return len(sel.Paths)
}

// restoreConflicts are the orchestrator's 409 refusals with their details;
// the web UI matches these strings.
var restoreConflicts = []struct {
	err    error
	detail string
}{
	{restores.ErrAgentOffline, "agent offline"},
	{restores.ErrBusy, "a restore of this job is already active"},
	{restores.ErrJobRunning, "the job is running"},
	{restores.ErrNoPolicy, "no policy applies to the job"},
	{restores.ErrNotReady, "the restore is not ready to start"},
	{restores.ErrTargetGone, "the archive's storage target no longer exists"},
	{restores.ErrTargetUnreadable, "the archive could not be read from its storage target"},
}

// restoreErr maps the restore service's errors to problem responses; any
// other error is returned unchanged, to be logged and answered as a 500.
// None of the details holds the key.
func restoreErr(err error) error {
	var invalid *restores.InvalidError
	if errors.As(err, &invalid) {
		return fieldError(invalid.Field, invalid.Detail)
	}
	switch {
	case errors.Is(err, restores.ErrKeyRequired):
		return fieldError("key", "the hub does not keep its private key; upload the key file")
	case errors.Is(err, restores.ErrBadKey):
		return fieldError("key", "the key could not be read")
	case errors.Is(err, restores.ErrWrongKey):
		return fieldError("key", "the key does not open this archive")
	case errors.Is(err, restores.ErrNotFound):
		return huma.Error404NotFound("restore not found")
	}
	for _, c := range restoreConflicts {
		if errors.Is(err, c.err) {
			return huma.Error409Conflict(c.detail)
		}
	}
	return err
}

// queryFieldError is fieldError for a query parameter.
func queryFieldError(field, detail string) error {
	return huma.Error422UnprocessableEntity(detail, &huma.ErrorDetail{Message: detail, Location: "query." + field})
}

// fieldError is a 422 problem whose detail and single error name the
// request body field, the way huma reports a schema violation.
func fieldError(field, detail string) error {
	return huma.Error422UnprocessableEntity(detail, &huma.ErrorDetail{Message: detail, Location: "body." + field})
}
