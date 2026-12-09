package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

type fakeSource struct {
	snap Snapshot
	err  error
}

func (f fakeSource) Snapshot(context.Context) (Snapshot, error) { return f.snap, f.err }
func (f fakeSource) Health(context.Context) (Snapshot, error)   { return f.snap, f.err }

func tok(s string) Token { return func() string { return s } }

func fixedSnapshot() Snapshot {
	return Snapshot{
		Agents: []Agent{{ID: "a1", Name: "web", Up: true}, {ID: "a2", Name: "db", Up: false}},
		Jobs: []Job{
			{AgentID: "a1", Agent: "web", Name: "blog", Health: "ok",
				LastRun: time.Unix(1700000100, 0), LastSuccess: time.Unix(1700000100, 0)},
			{AgentID: "a2", Agent: "db", Name: "pg", Health: "failed", LastRun: time.Unix(1700000200, 0)},
			{AgentID: "a2", Agent: "db", Name: "fresh", Health: "unknown"},
		},
		Targets:              []Target{{ID: "t1", Name: "s3", LatestSize: 4096}},
		NotificationsPending: 2,
		NotificationsFailed:  1,
	}
}

func TestMetricsExposition(t *testing.T) {
	reg := New(fakeSource{snap: fixedSnapshot()}, "v1.2.3")
	const want = `
# HELP hortix_agent_up Whether the agent has a live connection to the hub (1) or not (0).
# TYPE hortix_agent_up gauge
hortix_agent_up{agent="db",agent_id="a2"} 0
hortix_agent_up{agent="web",agent_id="a1"} 1
# HELP hortix_build_info The hub's version.
# TYPE hortix_build_info gauge
hortix_build_info{version="v1.2.3"} 1
# HELP hortix_job_health The job's health: 1 for its current health value, labelled health.
# TYPE hortix_job_health gauge
hortix_job_health{agent="db",agent_id="a2",health="failed",job="pg"} 1
hortix_job_health{agent="db",agent_id="a2",health="unknown",job="fresh"} 1
hortix_job_health{agent="web",agent_id="a1",health="ok",job="blog"} 1
# HELP hortix_job_last_run_timestamp_seconds When the job's last run started, in Unix seconds.
# TYPE hortix_job_last_run_timestamp_seconds gauge
hortix_job_last_run_timestamp_seconds{agent="db",agent_id="a2",job="pg"} 1.7000002e+09
hortix_job_last_run_timestamp_seconds{agent="web",agent_id="a1",job="blog"} 1.7000001e+09
# HELP hortix_job_last_success_timestamp_seconds When the job's last successful run finished, in Unix seconds; absent before the first success.
# TYPE hortix_job_last_success_timestamp_seconds gauge
hortix_job_last_success_timestamp_seconds{agent="web",agent_id="a1",job="blog"} 1.7000001e+09
# HELP hortix_notifications Notification deliveries in the outbox by status (pending, failed).
# TYPE hortix_notifications gauge
hortix_notifications{status="failed"} 1
hortix_notifications{status="pending"} 2
# HELP hortix_target_latest_size_bytes The size of the latest backups on the target.
# TYPE hortix_target_latest_size_bytes gauge
hortix_target_latest_size_bytes{target="s3",target_id="t1"} 4096
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want)); err != nil {
		t.Fatal(err)
	}
}

func TestMetricsSourceErrorIs500(t *testing.T) {
	reg := New(fakeSource{err: errors.New("db down")}, "v")
	w := httptest.NewRecorder()
	var logs bytes.Buffer
	Handler(reg, tok("tok"), slog.New(slog.NewTextHandler(&logs, nil))).ServeHTTP(w, authed("/metrics", "tok"))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("status = %d body = %q, want a generic 500", w.Code, w.Body)
	}
	if !strings.Contains(logs.String(), "db down") {
		t.Errorf("log = %q, want the source error", logs.String())
	}
}

func authed(path, token string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func TestMetricsAuth(t *testing.T) {
	reg := New(fakeSource{snap: fixedSnapshot()}, "v")
	tests := []struct {
		name       string
		configured string
		header     string
		want       int
	}{
		{"no token configured", "", "Bearer anything", http.StatusNotFound},
		{"lower-case scheme", "s3cret", "bearer s3cret", http.StatusOK},
		{"empty token sent", "s3cret", "Bearer ", http.StatusUnauthorized},
		{"missing header", "s3cret", "", http.StatusUnauthorized},
		{"wrong token", "s3cret", "Bearer nope", http.StatusUnauthorized},
		{"wrong scheme", "s3cret", "Basic s3cret", http.StatusUnauthorized},
		{"right token", "s3cret", "Bearer s3cret", http.StatusOK},
	}
	for _, tt := range tests {
		for name, h := range map[string]http.Handler{
			"metrics": Handler(reg, tok(tt.configured), nil),
			"health":  HealthHandler(fakeSource{snap: Snapshot{}}, tok(tt.configured), nil),
		} {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				r := httptest.NewRequest(http.MethodGet, "/x", nil)
				if tt.header != "" {
					r.Header.Set("Authorization", tt.header)
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != tt.want {
					t.Fatalf("status = %d, want %d", w.Code, tt.want)
				}
				if tt.want == http.StatusUnauthorized && w.Header().Get("WWW-Authenticate") == "" {
					t.Error("401 without WWW-Authenticate")
				}
				if tt.want == http.StatusOK && name == "metrics" && !strings.Contains(w.Body.String(), "hortix_build_info") {
					t.Errorf("body = %q", w.Body)
				}
			})
		}
	}
}

func TestHealth(t *testing.T) {
	up := Agent{ID: "a", Name: "web", Up: true}
	tests := []struct {
		name string
		snap Snapshot
		code int
		want healthBody
	}{
		{"ok", Snapshot{Agents: []Agent{up}, Jobs: []Job{{Health: "ok"}, {Health: "warning"}, {Health: "unknown"}}},
			http.StatusOK, healthBody{Status: "ok", Jobs: map[string]int{"ok": 1, "warning": 1, "failed": 0, "unknown": 1}}},
		{"old failures and a brief disconnect", Snapshot{Agents: []Agent{{ID: "c", Name: "x"}}, NotificationsFailed: 9},
			http.StatusOK, healthBody{Status: "ok", Jobs: map[string]int{"ok": 0, "warning": 0, "failed": 0, "unknown": 0}}},
		{"failed job", Snapshot{Agents: []Agent{up}, Jobs: []Job{{Health: "failed"}}},
			http.StatusServiceUnavailable, healthBody{Status: "degraded", Jobs: map[string]int{"ok": 0, "warning": 0, "failed": 1, "unknown": 0}}},
		{"offline agent", Snapshot{Agents: []Agent{up, {ID: "b", Name: "db", Offline: true}}},
			http.StatusServiceUnavailable, healthBody{Status: "degraded", AgentsOffline: 1, Jobs: map[string]int{"ok": 0, "warning": 0, "failed": 0, "unknown": 0}}},
		{"failed notification", Snapshot{NotificationsFailed: 9, NotificationsFailedRecent: 3, NotificationsPending: 5},
			http.StatusServiceUnavailable, healthBody{Status: "degraded", NotificationsFailed: 3, Jobs: map[string]int{"ok": 0, "warning": 0, "failed": 0, "unknown": 0}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			HealthHandler(fakeSource{snap: tt.snap}, tok("tok"), nil).ServeHTTP(w, authed("/health", "tok"))
			if w.Code != tt.code {
				t.Fatalf("status = %d, want %d (%s)", w.Code, tt.code, w.Body)
			}
			var got healthBody
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Status != tt.want.Status || got.AgentsOffline != tt.want.AgentsOffline ||
				got.NotificationsFailed != tt.want.NotificationsFailed || len(got.Jobs) != 4 {
				t.Fatalf("body = %+v, want %+v", got, tt.want)
			}
			for k, v := range tt.want.Jobs {
				if got.Jobs[k] != v {
					t.Errorf("jobs[%s] = %d, want %d", k, got.Jobs[k], v)
				}
			}
		})
	}
}

func TestHealthSourceError(t *testing.T) {
	w := httptest.NewRecorder()
	HealthHandler(fakeSource{err: errors.New("db down")}, tok("tok"), nil).ServeHTTP(w, authed("/health", "tok"))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("status = %d body = %q, want a generic 500", w.Code, w.Body)
	}
}
