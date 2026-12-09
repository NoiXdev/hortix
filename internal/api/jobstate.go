package api

import (
	"context"
	"time"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/schedule"
)

// Job health values.
const (
	healthOK      = "ok"
	healthWarning = "warning"
	healthFailed  = "failed"
	healthUnknown = "unknown"
)

// effectivePolicyView is the policy that applies to a job; the job view's
// field is null when none applies.
type effectivePolicyView struct {
	_         struct{} `nullable:"true"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Schedule  string   `json:"schedule" doc:"A cron expression"`
	IsDefault bool     `json:"is_default" doc:"The job has no assigned policy and uses the default policy"`
}

// RunView is runView under an exported name: huma merges only exported
// embedded fields into the parent schema, and lastRunView needs that.
type RunView = runView

// lastRunView is a job's last run; the job view's field is null when the job
// has none. It is a schema of its own so that runView stays non-nullable in
// the run list; on the wire it is a runView.
type lastRunView struct {
	_ struct{} `nullable:"true"`
	RunView
}

// jobState holds what a job's view is derived from, besides the job itself.
type jobState struct {
	now      time.Time
	policies []catalog.Policy
	last     map[runs.JobKey]runs.Run
	success  map[runs.JobKey]time.Time
}

// jobState loads the policies and the last runs and successes of every job.
func (s *server) jobState(ctx context.Context) (jobState, error) {
	ps, err := s.d.Catalog.ListPolicies(ctx)
	if err != nil {
		return jobState{}, err
	}
	last, err := s.d.Runs.LastPerJob(ctx)
	if err != nil {
		return jobState{}, err
	}
	success, err := s.d.Runs.LastSuccessPerJob(ctx)
	if err != nil {
		return jobState{}, err
	}
	return jobState{now: s.d.Now(), policies: ps, last: last, success: success}, nil
}

// view builds the job's view: its last run, last success, health, effective
// policy and next run, and its members.
func (st jobState) view(j catalog.Job) jobView {
	key := runs.JobKey{AgentID: j.AgentID, Job: j.Name}
	v := jobView{
		AgentID: j.AgentID.String(), AgentName: j.AgentName, Name: j.Name, PolicyID: j.PolicyID,
		Present: j.Present, FirstSeen: j.FirstSeen, LastSeen: j.LastSeen,
		Problems: problemViews(j.Inventory.GetProblems()), Members: memberViews(j),
	}
	last, hasLast := st.last[key]
	if hasLast {
		v.LastRun = &lastRunView{RunView: newRunView(last)}
	}
	if at, ok := st.success[key]; ok {
		v.LastSuccessAt = &at
	}
	var lastFinal *runs.Run
	if hasLast && last.Status != runs.StatusRunning {
		lastFinal = &last
	}
	v.Health = health(lastFinal, j.AgentRevoked, len(v.Problems) > 0)
	if p, viaDefault, ok := j.EffectivePolicy(st.policies); ok {
		v.EffectivePolicy = &effectivePolicyView{ID: p.ID, Name: p.Name, Schedule: p.Schedule, IsDefault: viaDefault}
		v.NextRunAt = st.nextRun(j, p)
	}
	return v
}

// nextRun is when the agent runs the job next under policy p, computed in
// the zone the agent reported; nil when the job will not run (absent, or a
// revoked agent) or the zone is unknown or invalid here.
func (st jobState) nextRun(j catalog.Job, p catalog.Policy) *time.Time {
	if !j.Present || j.AgentRevoked || j.AgentTimezone == "" {
		return nil
	}
	next, err := schedule.Next(p.Schedule, j.AgentTimezone, st.now)
	if err != nil {
		return nil
	}
	return &next
}

// health rates a job by its last final run (nil: none yet):
//
//   - unknown: no final run yet, or the agent is revoked;
//   - failed: the last final run failed or was missed;
//   - warning: the last final run is partial or skipped_busy, or the job has
//     label problems;
//   - ok: otherwise.
func health(lastFinal *runs.Run, revoked, problems bool) string {
	switch {
	case lastFinal == nil || revoked:
		return healthUnknown
	case lastFinal.Status == runs.StatusFailed, lastFinal.Status == runs.StatusMissed:
		return healthFailed
	case lastFinal.Status == runs.StatusPartial, lastFinal.Status == runs.StatusSkippedBusy, problems:
		return healthWarning
	}
	return healthOK
}

func memberViews(j catalog.Job) []memberView {
	out := make([]memberView, 0, len(j.Inventory.GetMembers()))
	for _, m := range j.Inventory.GetMembers() {
		out = append(out, memberView{
			Service: m.GetService(), Container: m.GetContainer(), What: nonNil(m.GetWhat()), Credential: m.GetCredential(),
		})
	}
	return out
}
