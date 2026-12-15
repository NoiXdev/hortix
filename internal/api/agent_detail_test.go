package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/hub"
)

type agentDetail struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Online     bool       `json:"online"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	Revoked    bool       `json:"revoked"`
	CreatedAt  time.Time  `json:"created_at"`
	Timezone   string     `json:"timezone"`
	Orphans    []struct {
		Container string `json:"container"`
		Label     string `json:"label"`
		Message   string `json:"message"`
	} `json:"orphans"`
}

func TestGetAgent(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	inv := &hub.Inventory{DB: f.db, Now: f.clk.Now}
	f.clk.Add(time.Second)
	err := inv.Inventory(context.Background(), s.agent, &agentpb.Inventory{
		Timezone: "Europe/Berlin",
		Jobs:     []*agentpb.InventoryJob{{Name: "shop"}},
		Orphans:  []*agentpb.Problem{{Container: "stray-1", Label: "hortix.paths", Message: "no job"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	adminC := f.adminCookie()
	get := func(id string) *agentDetail {
		t.Helper()
		w := f.do(request{method: http.MethodGet, path: "/api/v1/agents/" + id, cookie: adminC})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", w.Code, w.Body)
		}
		d := decode[agentDetail](t, w)
		return &d
	}

	for _, online := range []bool{true, false} {
		f.reg.setOnline(s.agent, online)
		d := get(s.agent.String())
		if d.Online != online || d.Name != "web" || d.Timezone != "Europe/Berlin" || d.Revoked {
			t.Errorf("online=%v: detail = %+v", online, d)
		}
		if !d.CreatedAt.Equal(t0) {
			t.Errorf("created_at = %v, want %v", d.CreatedAt, t0)
		}
		if len(d.Orphans) != 1 || d.Orphans[0].Container != "stray-1" || d.Orphans[0].Message != "no job" {
			t.Errorf("orphans = %+v", d.Orphans)
		}
	}

	for _, id := range []string{uuid.NewString(), "web"} {
		if w := f.do(request{method: http.MethodGet, path: "/api/v1/agents/" + id, cookie: adminC}); w.Code != http.StatusNotFound {
			t.Errorf("id %q: status = %d, want 404", id, w.Code)
		}
	}
	if w := f.do(request{method: http.MethodGet, path: "/api/v1/agents/" + s.agent.String(), cookie: f.viewerCookie()}); w.Code != http.StatusOK {
		t.Errorf("viewer status = %d, want 200", w.Code)
	}
}

func TestGetAgentWithoutOrphans(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	w := f.do(request{method: http.MethodGet, path: "/api/v1/agents/" + s.agent.String(), cookie: f.adminCookie()})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"orphans":[]`) {
		t.Errorf("body = %s, want an empty orphans array", w.Body)
	}
}

func TestRenameAgent(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	url := "/api/v1/agents/" + s.agent.String()
	name := func() string {
		t.Helper()
		return decode[agentDetail](t, f.do(request{method: http.MethodGet, path: url, cookie: adminC})).Name
	}
	tests := []struct {
		name       string
		path       string
		body       any
		cookie     *http.Cookie
		wantStatus int
		wantName   string
	}{
		{"viewer", url, map[string]any{"name": "x"}, f.viewerCookie(), http.StatusForbidden, "web"},
		{"bad name", url, map[string]any{"name": ""}, adminC, http.StatusUnprocessableEntity, "web"},
		{"control char", url, map[string]any{"name": "a\u202eb"}, adminC, http.StatusUnprocessableEntity, "web"},
		{"unknown", "/api/v1/agents/" + uuid.NewString(), map[string]any{"name": "x"}, adminC, http.StatusNotFound, "web"},
		{"ok", url, map[string]any{"name": "web-2"}, adminC, http.StatusNoContent, "web-2"},
		{"revoked", url, map[string]any{"name": "web-3"}, nil, http.StatusConflict, "web-2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "revoked" {
				if err := f.enroll.Revoke(context.Background(), s.agent); err != nil {
					t.Fatal(err)
				}
				tt.cookie = adminC
			}
			w := f.do(request{method: http.MethodPut, path: tt.path, body: tt.body, cookie: tt.cookie})
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
			if tt.name == "revoked" && !strings.Contains(w.Body.String(), "revoked") {
				t.Errorf("409 detail unclear: %s", w.Body)
			}
			if got := name(); got != tt.wantName {
				t.Errorf("name = %q, want %q", got, tt.wantName)
			}
		})
	}
	rows := f.auditRows("agent.rename")
	if len(rows) != 1 || !strings.HasPrefix(rows[0], "admin agent.rename "+s.agent.String()+" ") {
		t.Errorf("audit rows = %q, want one rename row", rows)
	}
	// Only the successful rename logs how config keys now match.
	if got := f.keyLog.names(); len(got) != 1 || got[0] != s.agent {
		t.Errorf("key log ran for %v, want only %s", got, s.agent)
	}
	// ... and for the name the host gave up (web), once.
	if got := f.keyLog.vacated(); len(got) != 1 || got[0] != "web" {
		t.Errorf("key log vacated %v, want only [web]", got)
	}
}

// Renaming a host to its own name vacates nothing.
func TestRenameAgentToSameNameVacatesNothing(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	w := f.do(request{method: http.MethodPut, path: "/api/v1/agents/" + s.agent.String(),
		body: map[string]any{"name": "web"}, cookie: f.adminCookie()})
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if got := f.keyLog.vacated(); len(got) != 0 {
		t.Errorf("key log vacated %v, want nothing", got)
	}
}

func TestJobsFilterByAgent(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	count := func(query string) int {
		t.Helper()
		w := f.do(request{method: http.MethodGet, path: "/api/v1/jobs" + query, cookie: adminC})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", w.Code, w.Body)
		}
		return len(decode[struct {
			Jobs []struct{ Name string } `json:"jobs"`
		}](t, w).Jobs)
	}
	if got := count(""); got != 2 {
		t.Errorf("unfiltered jobs = %d, want 2", got)
	}
	if got := count("?agent=" + s.agent.String()); got != 2 {
		t.Errorf("own agent jobs = %d, want 2", got)
	}
	if got := count("?agent=" + strings.ToUpper(s.agent.String())); got != 2 {
		t.Errorf("uppercase agent jobs = %d, want 2", got)
	}
	if w := f.do(request{method: http.MethodGet, path: "/api/v1/jobs?agent=web", cookie: adminC}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("malformed agent status = %d, want 422", w.Code)
	}
	if got := count("?agent=" + uuid.NewString()); got != 0 {
		t.Errorf("other agent jobs = %d, want 0", got)
	}
}

func TestTokenIncludesHubURL(t *testing.T) {
	tests := []struct{ name, hubURL string }{
		{"set", "hub.example:8443"},
		{"unset", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, withHubURL(tt.hubURL))
			w := f.do(request{method: http.MethodPost, path: "/api/v1/agents/tokens", body: map[string]any{}, cookie: f.adminCookie()})
			if w.Code != http.StatusCreated {
				t.Fatalf("status = %d: %s", w.Code, w.Body)
			}
			got := decode[struct {
				HubURL *string `json:"hub_url"`
			}](t, w)
			if got.HubURL == nil || *got.HubURL != tt.hubURL {
				t.Errorf("hub_url = %v, want %q", got.HubURL, tt.hubURL)
			}
		})
	}
}

// A rename can change which hosts a config entry of encryption.agents
// matches, for the renamed host and for its namesakes, so every agent gets
// its policy again. A refused rename pushes nothing.
func TestRenamePushesAll(t *testing.T) {
	f := newFixture(t)
	web := f.enrollAgent("web")
	adminC := f.adminCookie()
	path := "/api/v1/agents/" + web.String()
	if w := f.do(request{method: http.MethodPut, path: path, body: map[string]any{"name": ""}, cookie: adminC}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad rename: %d %s", w.Code, w.Body)
	}
	f.noPush("a refused rename")
	if w := f.do(request{method: http.MethodPut, path: path, body: map[string]any{"name": "shop"}, cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("rename: %d %s", w.Code, w.Body)
	}
	if got := f.waitPush(); got != "all" {
		t.Fatalf("push after rename = %q, want all", got)
	}
}
