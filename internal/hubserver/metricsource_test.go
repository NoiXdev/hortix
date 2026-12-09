package hubserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/config"
)

// metricsFixture is a hub with a webhook channel and one enrolled agent, whose
// clock the test moves.
type metricsFixture struct {
	t     *testing.T
	h     *hubProc
	now   time.Time
	start time.Time
}

func newMetricsFixture(t *testing.T) *metricsFixture {
	t.Helper()
	ctx := t.Context()
	f := testConfig(t)
	f.Hub.MetricsToken = "tok"
	f.Notifications = []config.Channel{{ID: "hook", Type: "webhook",
		Webhook: &config.Webhook{URL: "https://hooks.invalid/x", SigningSecret: "ss"}}}
	st, box, err := OpenStore(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mf := &metricsFixture{t: t, now: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	mf.start = mf.now
	mf.h = newHub(f, withDefaults(Deps{Now: func() time.Time { return mf.now }, Version: "9.9.9"}), st, box)
	if _, err := mf.h.apply(ctx, f); err != nil {
		t.Fatal(err)
	}
	if _, err := mf.h.enroll.RegisterLocal(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	return mf
}

func (f *metricsFixture) get(h http.Handler, tok string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	if tok != "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestMetricsSourceAndHandlers(t *testing.T) {
	f := newMetricsFixture(t)
	metricsH, _ := f.h.metricsHandlers(f.start)
	w := f.get(metricsH, "tok")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `hortix_build_info{version="9.9.9"} 1`) ||
		!strings.Contains(w.Body.String(), `hortix_agent_up{agent="web"`) ||
		!strings.Contains(w.Body.String(), `hortix_notifications{status="failed"} 0`) {
		t.Errorf("metrics = %d %q", w.Code, w.Body)
	}
	if w := f.get(metricsH, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("metrics without a token = %d, want 401", w.Code)
	}
}

func TestHealthAgentOfflineRule(t *testing.T) {
	f := newMetricsFixture(t)
	_, healthH := f.h.metricsHandlers(f.start)
	// The agent is not connected, but only for a minute: no flapping.
	f.now = f.start.Add(time.Minute)
	if w := f.get(healthH, "tok"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"agents_offline":0`) {
		t.Errorf("disconnected 1 min: %d %q, want 200", w.Code, w.Body)
	}
	f.now = f.start.Add(6 * time.Minute)
	if w := f.get(healthH, "tok"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"agents_offline":1`) {
		t.Errorf("disconnected 6 min: %d %q, want 503", w.Code, w.Body)
	}
	// agent_up stays the live flag, whatever the grace.
	metricsH, _ := f.h.metricsHandlers(f.start)
	if w := f.get(metricsH, "tok"); !strings.Contains(w.Body.String(), `hortix_agent_up{agent="web",agent_id=`) ||
		!strings.Contains(w.Body.String(), "} 0\n") {
		t.Errorf("agent_up = %q", w.Body)
	}
}

func TestHealthHubRestartFloorsOfflineTime(t *testing.T) {
	f := newMetricsFixture(t)
	// The agent was last heard of 2 h ago; the hub started a minute ago.
	f.now = f.start.Add(2 * time.Hour)
	started := f.now
	_, healthH := f.h.metricsHandlers(started)
	f.now = started.Add(time.Minute)
	if w := f.get(healthH, "tok"); w.Code != http.StatusOK {
		t.Errorf("hub up 1 min: %d %q, want 200", w.Code, w.Body)
	}
	f.now = started.Add(6 * time.Minute)
	if w := f.get(healthH, "tok"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("hub up 6 min: %d %q, want 503", w.Code, w.Body)
	}
}

func TestHealthFailedNotificationWindow(t *testing.T) {
	f := newMetricsFixture(t)
	f.now = f.start.Add(30 * time.Hour)
	_, healthH := f.h.metricsHandlers(f.now) // hub just started: agents are not offline
	insert := func(key string, attempt time.Time) {
		t.Helper()
		if _, err := f.h.st.DB().Exec(`INSERT INTO notify_outbox (id, channel_id, dedupe_key, event_json, status, attempts,
			next_attempt_at, last_error, created_at, last_attempt_at)
			SELECT ?, id, ?, '{}', 'failed', 6, ?, 'boom', ?, ? FROM notification_channels`,
			key, key, attempt.UnixMilli(), attempt.UnixMilli(), attempt.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	insert("old", f.now.Add(-25*time.Hour))
	if w := f.get(healthH, "tok"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"notifications_failed":0`) {
		t.Errorf("failure 25 h old: %d %q, want 200", w.Code, w.Body)
	}
	insert("recent", f.now.Add(-time.Hour))
	if w := f.get(healthH, "tok"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"notifications_failed":1`) {
		t.Errorf("failure 1 h old: %d %q, want 503 and 1", w.Code, w.Body)
	}
	// The gauge keeps the running total.
	metricsH, _ := f.h.metricsHandlers(f.now)
	if w := f.get(metricsH, "tok"); !strings.Contains(w.Body.String(), `hortix_notifications{status="failed"} 2`) {
		t.Errorf("metrics = %q, want the total of 2 failed", w.Body)
	}
}

func TestMetricsTokenRotatesOnReload(t *testing.T) {
	f := newMetricsFixture(t)
	metricsH, healthH := f.h.metricsHandlers(f.start)
	next := *f.h.cfg.Load()
	next.Hub.MetricsToken = "rotated"
	f.h.cfg.Store(&next)
	for name, h := range map[string]http.Handler{"metrics": metricsH, "health": healthH} {
		if w := f.get(h, "tok"); w.Code != http.StatusUnauthorized {
			t.Errorf("%s with the old token = %d, want 401", name, w.Code)
		}
		if w := f.get(h, "rotated"); w.Code == http.StatusUnauthorized || w.Code == http.StatusNotFound {
			t.Errorf("%s with the new token = %d", name, w.Code)
		}
	}
	next.Hub.MetricsToken = ""
	f.h.cfg.Store(&next)
	if w := f.get(metricsH, "rotated"); w.Code != http.StatusNotFound {
		t.Errorf("metrics with the token removed = %d, want 404", w.Code)
	}
}
