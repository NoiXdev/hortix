package api

import (
	"context"
	"net/http"
	"testing"
)

func (r *fakeRegistry) pushCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pushed)
}

// Run-now needs a policy for the job: its assignment or the default. Without
// one the agent would only log the request, so the hub answers 409 and
// pushes nothing.
func TestRunNowNeedsPolicy(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	path := "/api/v1/jobs/" + s.agent.String() + "/" + s.present + "/run"
	f.reg.setOnline(s.agent, true)
	if _, err := f.db.Exec(`UPDATE policies SET is_default = 0`); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		assign     *string // the job's assignment; nil: the default
		wantStatus int
	}{
		{"no default and no assignment", nil, http.StatusConflict},
		{"assigned without a default", &s.policy.ID, http.StatusAccepted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := f.cat.AssignPolicy(context.Background(), s.agent, s.present, tt.assign); err != nil {
				t.Fatal(err)
			}
			before := f.reg.pushCount()
			w := f.do(request{method: http.MethodPost, path: path, cookie: adminC})
			if tt.wantStatus == http.StatusConflict {
				wantProblem(t, w, http.StatusConflict, "no policy applies to the job")
				if got := f.reg.pushCount(); got != before {
					t.Errorf("pushes = %d, want %d: nothing may be pushed", got, before)
				}
				return
			}
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
			if got := f.reg.pushCount(); got != before+1 {
				t.Errorf("pushes = %d, want %d", got, before+1)
			}
		})
	}
}
