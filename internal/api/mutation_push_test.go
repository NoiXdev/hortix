package api

import (
	"net/http"
	"testing"
	"time"
)

func TestMutationPushesPolicy(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	created := func(path string, body any) string {
		t.Helper()
		w := f.do(request{method: http.MethodPost, path: path, body: body, cookie: adminC})
		if w.Code != http.StatusCreated {
			t.Fatalf("POST %s: %d %s", path, w.Code, w.Body)
		}
		f.waitPush()
		return decode[idBody](t, w).ID
	}
	tid := created("/api/v1/targets", newTargetBody("push-target"))
	pid := created("/api/v1/policies", newPolicyBody("push-policy", tid))
	created("/api/v1/credentials", map[string]any{"id": "pushcred", "user": "u", "password": "pw-push-1"})

	tests := []struct {
		name string
		req  request
	}{
		{"update target", request{method: http.MethodPut, path: "/api/v1/targets/" + tid, body: newTargetBody("push-target-2")}},
		{"duplicate target", request{method: http.MethodPost, path: "/api/v1/targets/" + tid + "/duplicate", body: map[string]any{"name": "push-copy"}}},
		{"update policy", request{method: http.MethodPut, path: "/api/v1/policies/" + pid, body: newPolicyBody("push-policy-2", tid)}},
		{"duplicate policy", request{method: http.MethodPost, path: "/api/v1/policies/" + pid + "/duplicate", body: map[string]any{"name": "push-pcopy"}}},
		{"set default", request{method: http.MethodPost, path: "/api/v1/policies/" + pid + "/default"}},
		{"update credential", request{method: http.MethodPut, path: "/api/v1/credentials/pushcred", body: map[string]any{"user": "v"}}},
		{"delete credential", request{method: http.MethodDelete, path: "/api/v1/credentials/pushcred"}},
		{"delete policy", request{method: http.MethodDelete, path: "/api/v1/policies/" + s.policy.ID}},
		{"delete target", request{method: http.MethodDelete, path: "/api/v1/targets/" + s.target.ID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.req.cookie = adminC
			if w := f.do(tt.req); w.Code >= 300 {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if got := f.waitPush(); got != "all" {
				t.Errorf("push = %q, want all", got)
			}
		})
	}
	t.Run("refused mutation pushes nothing", func(t *testing.T) {
		w := f.do(request{method: http.MethodDelete, path: "/api/v1/targets/" + tid, cookie: adminC})
		if w.Code != http.StatusConflict {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		select {
		case c := <-f.pusher.calls:
			t.Fatalf("push %q after a refused mutation", c)
		case <-time.After(150 * time.Millisecond):
		}
	})
}
