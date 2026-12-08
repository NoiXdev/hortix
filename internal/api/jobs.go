package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	AgentID   string        `json:"agent_id" format:"uuid"`
	AgentName string        `json:"agent_name"`
	Name      string        `json:"name"`
	PolicyID  *string       `json:"policy_id" nullable:"true" doc:"The assigned policy; null means the default policy"`
	Present   bool          `json:"present" doc:"The job is in the agent's latest inventory"`
	FirstSeen time.Time     `json:"first_seen"`
	LastSeen  time.Time     `json:"last_seen"`
	LastRun   *runView      `json:"last_run" doc:"The newest final run (a running one only while none finished); null when there is none"`
	Problems  []problemView `json:"problems"`
	Members   []memberView  `json:"members,omitempty" doc:"The job's containers; only in the response for one job"`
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

func (s *server) listJobs(ctx context.Context, _ *struct{}) (*jobsOutput, error) {
	jobs, err := s.d.Catalog.ListJobs(ctx)
	if err != nil {
		return nil, err
	}
	last, err := s.d.Runs.LastPerJob(ctx)
	if err != nil {
		return nil, err
	}
	out := &jobsOutput{}
	out.Body.Jobs = make([]jobView, 0, len(jobs))
	for _, j := range jobs {
		out.Body.Jobs = append(out.Body.Jobs, newJobView(j, last))
	}
	return out, nil
}

func (s *server) getJob(ctx context.Context, in *jobInput) (*jobOutput, error) {
	j, err := s.job(ctx, in)
	if err != nil {
		return nil, err
	}
	last, err := s.d.Runs.LastPerJob(ctx)
	if err != nil {
		return nil, err
	}
	out := &jobOutput{Body: newJobView(j, last)}
	out.Body.Members = []memberView{}
	for _, m := range j.Inventory.GetMembers() {
		out.Body.Members = append(out.Body.Members, memberView{
			Service: m.GetService(), Container: m.GetContainer(), What: nonNil(m.GetWhat()), Credential: m.GetCredential(),
		})
	}
	return out, nil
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

// job looks up the job of the path; a malformed agent id is not found.
// policyApplies reports whether the job has a policy: its assignment (the
// foreign key keeps the assigned policy in existence) or the default.
// Without one the agent would refuse a run-now request it already accepted.
func (s *server) policyApplies(ctx context.Context, j catalog.Job) (bool, error) {
	if j.PolicyID != nil {
		return true, nil
	}
	ps, err := s.d.Catalog.ListPolicies(ctx)
	if err != nil {
		return false, fmt.Errorf("list policies: %w", err)
	}
	return slices.ContainsFunc(ps, func(p catalog.Policy) bool { return p.Default }), nil
}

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

func newJobView(j catalog.Job, last map[runs.JobKey]runs.Run) jobView {
	v := jobView{
		AgentID: j.AgentID.String(), AgentName: j.AgentName, Name: j.Name, PolicyID: j.PolicyID,
		Present: j.Present, FirstSeen: j.FirstSeen, LastSeen: j.LastSeen,
		Problems: problemViews(j.Inventory.GetProblems()),
	}
	if r, ok := last[runs.JobKey{AgentID: j.AgentID, Job: j.Name}]; ok {
		rv := newRunView(r)
		v.LastRun = &rv
	}
	return v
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
