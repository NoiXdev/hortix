package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/metrics"
)

type emptySource struct{}

func (emptySource) Health(context.Context) (metrics.Snapshot, error) { return metrics.Snapshot{}, nil }

func (emptySource) Snapshot(context.Context) (metrics.Snapshot, error) {
	return metrics.Snapshot{}, nil
}

func metricsOption(token string) option {
	return func(d *Deps) {
		tok := func() string { return token }
		d.Metrics = metrics.Handler(metrics.New(emptySource{}, "v"), tok, nil)
		d.Health = metrics.HealthHandler(emptySource{}, tok, nil)
	}
}

func TestMetricsNotServedAsSPA(t *testing.T) {
	f := newFixture(t, metricsOption(""))
	for _, p := range []string{"/metrics", "/health"} {
		w := f.do(request{method: http.MethodGet, path: p})
		if w.Code != http.StatusNotFound || strings.Contains(strings.ToLower(w.Body.String()), "<html") {
			t.Errorf("GET %s = %d %q, want a 404 that is not the SPA", p, w.Code, w.Body)
		}
	}
}

// A scraper sends the bearer token and no Origin or Sec-Fetch-Site; the
// cross-origin protection must let it through.
func TestMetricsScrapeThroughTheRouter(t *testing.T) {
	f := newFixture(t, metricsOption("tok"))
	hdr := map[string]string{"Authorization": "Bearer tok"}
	w := f.do(request{method: http.MethodGet, path: "/metrics", header: hdr})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "hortix_build_info") {
		t.Errorf("GET /metrics = %d %q", w.Code, w.Body)
	}
	w = f.do(request{method: http.MethodGet, path: "/health", header: hdr})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Errorf("GET /health = %d %q", w.Code, w.Body)
	}
	if w := f.do(request{method: http.MethodGet, path: "/metrics"}); w.Code != http.StatusUnauthorized {
		t.Errorf("GET /metrics without a token = %d, want 401", w.Code)
	}
}
