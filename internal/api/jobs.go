package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/hubrpc"
	"github.com/noixdev/hortix/internal/runs"
)

// jobView is a discovered job.
type jobView struct {
	AgentID         string               `json:"agent_id" format:"uuid"`
	AgentName       string               `json:"agent_name"`
	Name            string               `json:"name"`
	PolicyID        *string              `json:"policy_id" nullable:"true" doc:"The assigned policy; null means the default policy"`
	EffectivePolicy *effectivePolicyView `json:"effective_policy" doc:"The policy that applies: the assigned one, else the default; null when none applies"`
	Present         bool                 `json:"present" doc:"The job is in the agent's latest inventory"`
	FirstSeen       time.Time            `json:"first_seen"`
	LastSeen        time.Time            `json:"last_seen"`
	LastRun         *lastRunView         `json:"last_run" doc:"The newest final run (a running one only while none finished); null when there is none"`
	LastSuccessAt   *time.Time           `json:"last_success_at" nullable:"true" doc:"When the newest run with status ok or partial finished; null when there is none"`
	NextRunAt       *time.Time           `json:"next_run_at" nullable:"true" doc:"The next scheduled run in the agent's time zone; null without an effective policy, for an absent job or a revoked agent, and while the agent's zone is unknown or invalid"`
	Health          string               `json:"health" enum:"ok,warning,failed,unknown" doc:"unknown: no final run yet or the agent is revoked; failed: the last final run failed; warning: it is partial or skipped_busy, or the job has label problems; else ok"`
	Problems        []problemView        `json:"problems"`
	Members         []memberView         `json:"members" doc:"The job's containers as last reported"`
}

// memberView is one container of a job.
type memberView struct {
	Service    string   `json:"service"`
	Container  string   `json:"container"`
	What       []string `json:"what"`
	Credential string   `json:"credential" doc:"The credential id the container's label names, empty for none"`
}

// problemView is a label problem of a job or run.
type problemView struct {
	Container string `json:"container"`
	Label     string `json:"label"`
	Message   string `json:"message"`
}

type jobsOutput struct {
	Body struct {
		Jobs []jobView `json:"jobs"`
	}
}

type jobInput struct {
	Agent string `path:"agent" doc:"Agent id"`
	Job   string `path:"job"`
}

type jobOutput struct {
	Body jobView
}

type assignPolicyInput struct {
	Agent string `path:"agent" doc:"Agent id"`
	Job   string `path:"job"`
	Body  struct {
		PolicyID *string `json:"policy_id" nullable:"true" doc:"The policy to use; null returns the job to the default policy"`
	}
}

type runNowOutput struct {
	Body struct {
		RequestID string `json:"request_id"`
	}
}

func (s *server) jobRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "list-jobs", Method: http.MethodGet, Path: "/jobs",
		Summary: "Every discovered job with its policy and last run",
	}, s.listJobs)
	route(s, viewer, huma.Operation{
		OperationID: "get-job", Method: http.MethodGet, Path: "/jobs/{agent}/{job}",
		Summary: "One job with its members",
	}, s.getJob)
	route(s, admin, huma.Operation{
		OperationID: "assign-job-policy", Method: http.MethodPut, Path: "/jobs/{agent}/{job}/policy", DefaultStatus: http.StatusNoContent,
		Summary: "Assign a policy to a job and push it to the agent",
	}, s.assignPolicy)
	route(s, admin, huma.Operation{
		OperationID: "run-job", Method: http.MethodPost, Path: "/jobs/{agent}/{job}/run", DefaultStatus: http.StatusAccepted,
		Summary: "Ask the agent to run a job now",
	}, s.runNow)
}

type listJobsInput struct {
	Agent string `query:"agent" doc:"Only the jobs of this agent id"`
}

func (s *server) listJobs(ctx context.Context, in *listJobsInput) (*jobsOutput, error) {
	var filter uuid.UUID
	if in.Agent != "" {
		var err error
		if filter, err = uuid.Parse(in.Agent); err != nil {
			return nil, huma.Error422UnprocessableEntity("agent must be an agent id (UUID)")
		}
	}
	jobs, err := s.d.Catalog.ListJobs(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.jobState(ctx)
	if err != nil {
		return nil, err
	}
	out := &jobsOutput{}
	out.Body.Jobs = make([]jobView, 0, len(jobs))
	for _, j := range jobs {
		if filter != uuid.Nil && j.AgentID != filter {
			continue
		}
		out.Body.Jobs = append(out.Body.Jobs, st.view(j))
	}
	return out, nil
}

func (s *server) getJob(ctx context.Context, in *jobInput) (*jobOutput, error) {
	j, err := s.job(ctx, in)
	if err != nil {
		return nil, err
	}
	st, err := s.jobState(ctx)
	if err != nil {
		return nil, err
	}
	return &jobOutput{Body: st.view(j)}, nil
}

func (s *server) assignPolicy(ctx context.Context, in *assignPolicyInput) (*struct{}, error) {
	agentID, err := uuid.Parse(in.Agent)
	if err != nil {
		return nil, huma.Error404NotFound("job or policy not found")
	}
	err = s.d.Catalog.AssignPolicy(ctx, agentID, in.Job, in.Body.PolicyID)
	if errors.Is(err, catalog.ErrNotFound) {
		return nil, huma.Error404NotFound("job or policy not found")
	}
	if err != nil {
		return nil, err
	}
	s.audit(ctx, actor(ctx), "job.assign_policy", agentID.String()+"/"+in.Job, policyAudit{PolicyID: in.Body.PolicyID})
	s.pushAgentAsync(ctx, "job.assign_policy", agentID)
	return nil, nil
}

// policyAudit is the audit detail of a policy assignment.
type policyAudit struct {
	PolicyID *string `json:"policy_id"`
}

func (s *server) runNow(ctx context.Context, in *jobInput) (*runNowOutput, error) {
	j, err := s.job(ctx, in)
	if err != nil {
		return nil, err
	}
	if !j.Present {
		return nil, huma.Error404NotFound("job not found")
	}
	if ok, err := s.policyApplies(ctx, j); err != nil {
		return nil, err
	} else if !ok {
		// The web UI matches this detail and "agent offline" below
		// (RUN_NOW_NO_POLICY and RUN_NOW_AGENT_OFFLINE in
		// web/src/features/jobs/runNowMessage.ts) to tell the two 409s
		// apart; change them together.
		return nil, huma.Error409Conflict("no policy applies to the job")
	}
	id, err := runs.RunNow(s.d.Registry, j.AgentID, j.Name)
	switch {
	case errors.Is(err, hubrpc.ErrAgentOffline):
		return nil, huma.Error409Conflict("agent offline")
	case errors.Is(err, hubrpc.ErrPushTimeout):
		return nil, huma.NewError(http.StatusGatewayTimeout, "agent did not accept the request in time")
	case err != nil:
		return nil, err
	}
	s.audit(ctx, actor(ctx), "job.run", j.AgentID.String()+"/"+j.Name, runAudit{RequestID: id})
	out := &runNowOutput{}
	out.Body.RequestID = id
	return out, nil
}

// runAudit is the audit detail of a run-now request.
type runAudit struct {
	RequestID string `json:"request_id"`
}

// policyApplies reports whether the job has a policy: its assignment (the
// foreign key keeps the assigned policy in existence) or the default.
// Without one the agent would refuse a run-now request it already accepted.
func (s *server) policyApplies(ctx context.Context, j catalog.Job) (bool, error) {
	ps, err := s.d.Catalog.ListPolicies(ctx)
	if err != nil {
		return false, fmt.Errorf("list policies: %w", err)
	}
	_, _, ok := j.EffectivePolicy(ps)
	return ok, nil
}

// job looks up the job of the path; a malformed agent id is not found.
func (s *server) job(ctx context.Context, in *jobInput) (catalog.Job, error) {
	agentID, err := uuid.Parse(in.Agent)
	if err != nil {
		return catalog.Job{}, huma.Error404NotFound("job not found")
	}
	j, err := s.d.Catalog.GetJob(ctx, agentID, in.Job)
	if errors.Is(err, catalog.ErrNotFound) {
		return catalog.Job{}, huma.Error404NotFound("job not found")
	}
	return j, err
}

func problemViews(ps []*agentpb.Problem) []problemView {
	out := make([]problemView, 0, len(ps))
	for _, p := range ps {
		out = append(out, problemView{Container: p.GetContainer(), Label: p.GetLabel(), Message: p.GetMessage()})
	}
	return out
}

// nonNil returns s, or an empty slice for nil, so JSON shows [] not null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
