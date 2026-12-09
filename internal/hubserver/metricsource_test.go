package hubserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricsSourceAndHandlers(t *testing.T) {
	ctx := t.Context()
	f := testConfig(t)
	st, box, err := OpenStore(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	h := newHub(f, withDefaults(Deps{Now: func() time.Time { return now }, Version: "9.9.9"}), st, box)
	if _, err := h.apply(ctx, f); err != nil {
		t.Fatal(err)
	}
	agent, err := h.enroll.RegisterLocal(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := metricsSource{h}.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Agents) != 1 || snap.Agents[0].ID != agent.String() || snap.Agents[0].Up {
		t.Fatalf("agents = %+v, want the one enrolled agent, offline", snap.Agents)
	}
	if snap.NotificationsPending != 0 || snap.NotificationsFailed != 0 {
		t.Errorf("notifications = %d/%d, want 0/0", snap.NotificationsPending, snap.NotificationsFailed)
	}

	metricsH, healthH := h.metricsHandlers("tok")
	get := func(h http.Handler, tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := get(metricsH, "tok"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `hortix_build_info{version="9.9.9"} 1`) ||
		!strings.Contains(w.Body.String(), `hortix_agent_up{agent="web"`) {
		t.Errorf("metrics = %d %q", w.Code, w.Body)
	}
	if w := get(healthH, "tok"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"agents_offline":1`) {
		t.Errorf("health = %d %q, want 503 for the offline agent", w.Code, w.Body)
	}
	off, _ := h.metricsHandlers("")
	if w := get(off, "tok"); w.Code != http.StatusNotFound {
		t.Errorf("metrics without a configured token = %d, want 404", w.Code)
	}
}
