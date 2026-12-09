package metrics

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/noixdev/hortix/internal/runs"
)

// Handler serves reg in the Prometheus text format. It answers 404 while
// token is empty (the endpoint is off) and 401 without the bearer token.
func Handler(reg *prometheus.Registry, token string) http.Handler {
	return guard(token, promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		ErrorLog: promLogger{},
	}))
}

// promLogger drops promhttp's error log; the 500 it answers carries the
// failure, and the message could name internals.
type promLogger struct{}

func (promLogger) Println(...any) {}

type healthBody struct {
	Status              string         `json:"status"`
	AgentsOffline       int            `json:"agents_offline"`
	Jobs                map[string]int `json:"jobs"`
	NotificationsFailed int            `json:"notifications_failed"`
}

// HealthHandler serves the health document: 200 when everything is fine,
// 503 when a job is failed, an agent is offline or a notification failed.
// Like Handler it is off without a token and needs the bearer token.
func HealthHandler(src Source, token string) http.Handler {
	return guard(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		snap, err := src.Snapshot(r.Context())
		if err != nil {
			slog.ErrorContext(r.Context(), "health snapshot", "error", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		body := healthBody{
			Status: "ok", NotificationsFailed: snap.NotificationsFailed,
			Jobs: map[string]int{runs.HealthOK: 0, runs.HealthWarning: 0, runs.HealthFailed: 0, runs.HealthUnknown: 0},
		}
		for _, a := range snap.Agents {
			if !a.Up {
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

// guard answers 404 while token is empty and 401 unless the request carries
// "Authorization: Bearer <token>", compared in constant time.
func guard(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			http.NotFound(w, r)
			return
		}
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="hortix"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
