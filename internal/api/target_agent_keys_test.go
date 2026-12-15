package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

type agentKeyResp struct {
	AgentID string `json:"agent_id"`
	Agent   string `json:"agent"`
}

func (f *fixture) agentKeys(t *testing.T, c *http.Cookie, targetID string) []agentKeyResp {
	t.Helper()
	return decode[struct {
		AgentKeys []agentKeyResp `json:"agent_keys"`
	}](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + targetID, cookie: c})).AgentKeys
}

// An admin gives an agent its own key for a target and removes it again.
// The key is write-only, every change is audited without it, and only that
// agent's policy is pushed.
func TestTargetAgentKeys(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC, viewerC := f.adminCookie(), f.viewerCookie()
	agent := s.agent.String()
	path := "/api/v1/targets/" + s.target.ID + "/agent-keys/" + agent
	const secret = "agent-secret-7c1d"

	if got := f.agentKeys(t, viewerC, s.target.ID); len(got) != 0 {
		t.Fatalf("agent keys before = %+v, want none", got)
	}
	w := f.do(request{method: http.MethodPut, path: path, body: map[string]any{"access_key": "AK-web", "secret_key": secret}, cookie: adminC})
	if w.Code != http.StatusNoContent {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if got := f.waitPush(); got != agent {
		t.Fatalf("push after put = %q, want the agent %s", got, agent)
	}
	got := f.agentKeys(t, viewerC, s.target.ID)
	if len(got) != 1 || got[0].AgentID != agent || got[0].Agent != "web" {
		t.Fatalf("agent keys = %+v, want web", got)
	}
	spec, err := f.cat.AgentTargetSpec(context.Background(), s.target.ID, s.agent)
	if err != nil || spec.GetS3().GetSecretKey() != secret {
		t.Fatalf("agent spec = %v, %v; want the agent's key", spec, err)
	}
	list := f.do(request{method: http.MethodGet, path: "/api/v1/targets", cookie: adminC})
	if strings.Contains(list.Body.String(), secret) || !strings.Contains(list.Body.String(), `"agent_keys":[{`) {
		t.Errorf("target list = %s, want agent keys without the secret", list.Body)
	}

	if w := f.do(request{method: http.MethodDelete, path: path, cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if got := f.waitPush(); got != agent {
		t.Fatalf("push after delete = %q, want the agent %s", got, agent)
	}
	for _, action := range []string{"target.agent_key.set", "target.agent_key.delete"} {
		rows := f.auditRows(action)
		if len(rows) != 1 || !strings.Contains(rows[0], agent) || strings.Contains(rows[0], secret) {
			t.Errorf("audit rows for %s = %q", action, rows)
		}
	}

	tests := []struct {
		name   string
		method string
		path   string
		body   map[string]any
		code   int
	}{
		{"delete twice", http.MethodDelete, path, nil, http.StatusNotFound},
		{"unknown target", http.MethodPut, "/api/v1/targets/nope/agent-keys/" + agent, map[string]any{"access_key": "a", "secret_key": "s"}, http.StatusNotFound},
		{"unknown agent", http.MethodPut, "/api/v1/targets/" + s.target.ID + "/agent-keys/00000000-0000-4000-8000-000000000001", map[string]any{"access_key": "a", "secret_key": "s"}, http.StatusNotFound},
		{"bad agent id", http.MethodPut, "/api/v1/targets/" + s.target.ID + "/agent-keys/nope", map[string]any{"access_key": "a", "secret_key": "s"}, http.StatusUnprocessableEntity},
		{"missing secret", http.MethodPut, path, map[string]any{"access_key": "a"}, http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if w := f.do(request{method: tt.method, path: tt.path, body: tt.body, cookie: adminC}); w.Code != tt.code {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.code, w.Body)
			}
		})
	}
}
