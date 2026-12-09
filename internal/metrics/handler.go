package metrics

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"

	"github.com/noixdev/hortix/internal/runs"
)

// Token returns the current bearer token; "" means the endpoints are off.
// It is called on every request, so a rotated token applies at once.
type Token func() string

// Handler serves reg in the Prometheus text format. It answers 404 while the
// token is empty (the endpoint is off) and 401 without the bearer token. A
// failed scrape is logged to log (nil discards) and answered with a generic
// 500.
func Handler(reg *prometheus.Registry, token Token, log *slog.Logger) http.Handler {
	log = orDiscard(log)
	return guard(token, promhttp.HandlerFor(quietGatherer{reg: reg, log: log}, promhttp.HandlerOpts{}))
}

// quietGatherer logs a gather error and hands promhttp a generic one, so the
// scraper never sees what failed inside the hub.
type quietGatherer struct {
	reg *prometheus.Registry
	log *slog.Logger
}

func (g quietGatherer) Gather() ([]*dto.MetricFamily, error) {
	mfs, err := g.reg.Gather()
	if err != nil {
		g.log.Error("metrics scrape", "error", err)
		return nil, errors.New("scrape failed")
	}
	return mfs, nil
}

func orDiscard(log *slog.Logger) *slog.Logger {
	if log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return log
}

type healthBody struct {
	Status              string         `json:"status"`
	AgentsOffline       int            `json:"agents_offline"`
	Jobs                map[string]int `json:"jobs"`
	NotificationsFailed int            `json:"notifications_failed"`
}

// HealthHandler serves the health document: 200 when everything is fine,
// 503 when a job is failed, an agent is offline (the monitor's rule, not the
// live connection flag) or a delivery failed for good in the last 24 h.
// Like Handler it is off without a token and needs the bearer token; a
// failing source is logged to log (nil discards) and answered generically.
func HealthHandler(src Source, token Token, log *slog.Logger) http.Handler {
	log = orDiscard(log)
	return guard(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		snap, err := src.Health(r.Context())
		if err != nil {
			log.ErrorContext(r.Context(), "health snapshot", "error", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		body := healthBody{
			Status: "ok", NotificationsFailed: snap.NotificationsFailedRecent,
			Jobs: map[string]int{runs.HealthOK: 0, runs.HealthWarning: 0, runs.HealthFailed: 0, runs.HealthUnknown: 0},
		}
		for _, a := range snap.Agents {
			if a.Offline {
				body.AgentsOffline++
			}
		}
		for _, j := range snap.Jobs {
			body.Jobs[j.Health]++
		}
		code := http.StatusOK
		if body.Jobs[runs.HealthFailed] > 0 || body.AgentsOffline > 0 || body.NotificationsFailed > 0 {
			body.Status, code = "degraded", http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}))
}

// guard answers 404 while the token is empty and 401 unless the request
// carries "Authorization: Bearer <token>". The SHA-256 digests are compared
// in constant time, so neither content nor length leaks.
func guard(token Token, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := token()
		if want == "" {
			http.NotFound(w, r)
			return
		}
		scheme, got, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		wd, gd := sha256.Sum256([]byte(want)), sha256.Sum256([]byte(got))
		if !ok || !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(wd[:], gd[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="hortix"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
