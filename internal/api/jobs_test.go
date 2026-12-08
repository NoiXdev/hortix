package api

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/hubrpc"
)

func TestRunNowStatuses(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	jobPath := func(agent, job string) string { return "/api/v1/jobs/" + agent + "/" + job + "/run" }

	tests := []struct {
		name       string
		path       string
		online     bool
		pushErr    error
		wantStatus int
		wantDetail string
	}{
		{"accepted", jobPath(s.agent.String(), s.present), true, nil, http.StatusAccepted, ""},
		{"unknown job", jobPath(s.agent.String(), "ghost"), true, nil, http.StatusNotFound, "job not found"},
		{"job no longer present", jobPath(s.agent.String(), s.absent), true, nil, http.StatusNotFound, "job not found"},
		{"unknown agent", jobPath(uuid.NewString(), s.present), true, nil, http.StatusNotFound, "job not found"},
		{"malformed agent id", jobPath("web", s.present), true, nil, http.StatusNotFound, "job not found"},
		{"agent offline", jobPath(s.agent.String(), s.present), false, hubrpc.ErrAgentOffline, http.StatusConflict, "agent offline"},
		{"push timeout", jobPath(s.agent.String(), s.present), true, hubrpc.ErrPushTimeout, http.StatusGatewayTimeout, "agent did not accept the request in time"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f.reg.setOnline(s.agent, tt.online)
			f.reg.setPushErr(tt.pushErr)
			w := f.do(request{method: http.MethodPost, path: tt.path, cookie: adminC})
			if tt.wantStatus != http.StatusAccepted {
				wantProblem(t, w, tt.wantStatus, tt.wantDetail)
				return
			}
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d: %s", w.Code, w.Body)
			}
			got := decode[struct {
				RequestID string `json:"request_id"`
			}](t, w)
			m := f.reg.lastPush().GetRunJob()
			if got.RequestID == "" || m.GetRequestId() != got.RequestID || m.GetJob() != s.present {
				t.Errorf("request id %q, pushed %v", got.RequestID, m)
			}
		})
	}
	if n := len(f.auditRows("job.run")); n != 1 {
		t.Errorf("job.run audit rows = %d, want 1 (only the accepted request)", n)
	}
}

func TestAssignPolicy(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	path := "/api/v1/jobs/" + s.agent.String() + "/" + s.present

	tests := []struct {
		name       string
		path       string
		body       any
		wantStatus int
		wantPolicy *string
	}{
		{"assign", path, map[string]any{"policy_id": s.policy.ID}, http.StatusNoContent, &s.policy.ID},
		{"back to default", path, map[string]any{"policy_id": nil}, http.StatusNoContent, nil},
		{"unknown policy", path, map[string]any{"policy_id": "ghost"}, http.StatusNotFound, nil},
		{"unknown job", "/api/v1/jobs/" + s.agent.String() + "/ghost", map[string]any{"policy_id": nil}, http.StatusNotFound, nil},
		{"missing field", path, map[string]any{}, http.StatusUnprocessableEntity, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodPut, path: tt.path + "/policy", body: tt.body, cookie: adminC})
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
			if tt.wantStatus == http.StatusNoContent {
				if got := f.waitPush(); got != s.agent.String() {
					t.Errorf("pushed %q, want agent %s", got, s.agent)
				}
			}
			j := decode[jobBody](t, f.do(request{method: http.MethodGet, path: path, cookie: adminC}))
			switch {
			case tt.wantPolicy == nil && j.PolicyID != nil:
				t.Errorf("policy = %q, want default", *j.PolicyID)
			case tt.wantPolicy != nil && (j.PolicyID == nil || *j.PolicyID != *tt.wantPolicy):
				t.Errorf("policy = %v, want %q", j.PolicyID, *tt.wantPolicy)
			}
		})
	}
	select {
	case c := <-f.pusher.calls:
		t.Errorf("unexpected push %q after a failed assignment", c)
	default:
	}
}

func TestListJobs(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	viewerC := f.viewerCookie()

	w := f.do(request{method: http.MethodGet, path: "/api/v1/jobs", cookie: viewerC})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	got := decode[struct {
		Jobs []jobBody `json:"jobs"`
	}](t, w).Jobs
	tests := []struct {
		name         string
		present      bool
		lastRun      string
		problemCount int
	}{
		{"blog", false, "", 0},
		{"shop", true, s.run.String(), 1},
	}
	if len(got) != len(tests) {
		t.Fatalf("jobs = %+v, want %d", got, len(tests))
	}
	for i, tt := range tests {
		j := got[i]
		lastRun := ""
		if j.LastRun != nil {
			lastRun = j.LastRun.ID
		}
		if j.Name != tt.name || j.AgentID != s.agent.String() || j.AgentName != "web" || j.Present != tt.present ||
			lastRun != tt.lastRun || len(j.Problems) != tt.problemCount || j.PolicyID != nil {
			t.Errorf("jobs[%d] = %+v, want %s present %v last run %q problems %d", i, j, tt.name, tt.present, tt.lastRun, tt.problemCount)
		}
	}

	w = f.do(request{method: http.MethodGet, path: "/api/v1/jobs/" + s.agent.String() + "/" + s.present, cookie: viewerC})
	if j := decode[jobBody](t, w); len(j.Members) != 1 || j.Members[0].Credential != "dbcred" || j.Problems[0].Message != "path does not exist" {
		t.Errorf("job detail = %+v", j)
	}
	wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/jobs/" + s.agent.String() + "/ghost", cookie: viewerC}), http.StatusNotFound, "job not found")
}

// jobBody is a job as the API returns it.
type jobBody struct {
	AgentID   string  `json:"agent_id"`
	AgentName string  `json:"agent_name"`
	Name      string  `json:"name"`
	PolicyID  *string `json:"policy_id"`
	Present   bool    `json:"present"`
	LastRun   *struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"last_run"`
	Problems []struct {
		Message string `json:"message"`
	} `json:"problems"`
	Members []struct {
		Credential string `json:"credential"`
	} `json:"members"`
}
