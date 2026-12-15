package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/enroll"
)

func TestCreateToken(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie()
	tests := []struct {
		name       string
		body       any
		wantStatus int
		wantTTL    time.Duration
	}{
		{"defaults", map[string]any{}, http.StatusCreated, 24 * time.Hour},
		{"no body", nil, http.StatusCreated, 24 * time.Hour},
		{"explicit", map[string]any{"max_uses": 1000, "ttl": "720h"}, http.StatusCreated, 720 * time.Hour},
		{"shortest ttl", map[string]any{"ttl": "5m"}, http.StatusCreated, 5 * time.Minute},
		{"zero uses", map[string]any{"max_uses": 0}, http.StatusUnprocessableEntity, 0},
		{"too many uses", map[string]any{"max_uses": 1001}, http.StatusUnprocessableEntity, 0},
		{"ttl too short", map[string]any{"ttl": "4m59s"}, http.StatusUnprocessableEntity, 0},
		{"ttl too long", map[string]any{"ttl": "721h"}, http.StatusUnprocessableEntity, 0},
		{"ttl not a duration", map[string]any{"ttl": "tomorrow"}, http.StatusUnprocessableEntity, 0},
		{"unknown field", map[string]any{"uses": 3}, http.StatusUnprocessableEntity, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodPost, path: "/api/v1/agents/tokens", body: tt.body, cookie: adminC})
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
			if tt.wantStatus != http.StatusCreated {
				return
			}
			if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", cc)
			}
			got := decode[struct {
				Token     string    `json:"token"`
				ExpiresAt time.Time `json:"expires_at"`
			}](t, w)
			tok, err := enroll.Parse(got.Token)
			if err != nil {
				t.Fatalf("token %q: %v", got.Token, err)
			}
			if tok.CAPin != testPin {
				t.Errorf("CA pin = %x, want %x", tok.CAPin, testPin)
			}
			if !got.ExpiresAt.Equal(t0.Add(tt.wantTTL)) {
				t.Errorf("expires_at = %v, want %v", got.ExpiresAt, t0.Add(tt.wantTTL))
			}
		})
	}
}

func TestAgentsListAndRevoke(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	f.reg.setOnline(s.agent, true)
	adminC := f.adminCookie()
	type agent struct {
		ID         string     `json:"id"`
		Name       string     `json:"name"`
		Version    string     `json:"version"`
		Online     bool       `json:"online"`
		LastSeenAt *time.Time `json:"last_seen_at"`
		Revoked    bool       `json:"revoked"`
	}
	list := func() []agent {
		t.Helper()
		return decode[struct {
			Agents []agent `json:"agents"`
		}](t, f.do(request{method: http.MethodGet, path: "/api/v1/agents", cookie: adminC})).Agents
	}

	if got := list(); len(got) != 1 || got[0].ID != s.agent.String() || got[0].Name != "web" || !got[0].Online || got[0].Revoked {
		t.Fatalf("agents = %+v", got)
	}
	tests := []struct {
		name       string
		id         string
		wantStatus int
	}{
		{"revoke", s.agent.String(), http.StatusNoContent},
		{"revoke again", s.agent.String(), http.StatusNoContent},
		{"unknown agent", uuid.NewString(), http.StatusNotFound},
		{"malformed id", "web", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodDelete, path: "/api/v1/agents/" + tt.id, cookie: adminC})
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
		})
	}
	if got := list(); len(got) != 1 || !got[0].Revoked {
		t.Errorf("after revoke: agents = %+v", got)
	}
}

// Revoking an agent drops the notifications it still has queued.
func TestRevokeDropsQueuedNotifications(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	if _, err := f.db.Exec(`INSERT INTO notify_outbox (id, channel_id, dedupe_key, event_json, status, next_attempt_at, created_at)
		VALUES ('r1', ?, 'k1', ?, 'pending', 0, 0)`, s.channel.ID, `{"kind":"run_failed","agent_id":"`+s.agent.String()+`"}`); err != nil {
		t.Fatal(err)
	}
	if w := f.do(request{method: http.MethodDelete, path: "/api/v1/agents/" + s.agent.String(), cookie: f.adminCookie()}); w.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	var st string
	if err := f.db.QueryRow(`SELECT status FROM notify_outbox WHERE id = 'r1'`).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if st != "failed" {
		t.Fatalf("queued row status = %q, want failed", st)
	}
}

// Revoking a host can leave one active host with a name a config entry of
// encryption.agents matches, so every agent gets its policy again.
func TestRevokePushesAll(t *testing.T) {
	f := newFixture(t)
	web := f.enrollAgent("web")
	adminC := f.adminCookie()
	if w := f.do(request{method: http.MethodDelete, path: "/api/v1/agents/" + uuid.NewString(), cookie: adminC}); w.Code != http.StatusNotFound {
		t.Fatalf("unknown revoke: %d %s", w.Code, w.Body)
	}
	f.noPush("a refused revoke")
	if w := f.do(request{method: http.MethodDelete, path: "/api/v1/agents/" + web.String(), cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	if got := f.waitPush(); got != "all" {
		t.Fatalf("push after revoke = %q, want all", got)
	}
}
