package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/runs"
)

// TestHealthMissedIsFailed: a missed run rates its job failed until a
// newer run, and its view has status missed and a null result.
func TestHealthMissedIsFailed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	c := f.viewerCookie()
	agent := f.enrollAgent("web")
	f.report(agent, "UTC", &agentpb.InventoryJob{Name: "blog"})
	slot := t0.Add(-3 * time.Hour)
	f.finished(agent, "blog", agentpb.Status_STATUS_OK, slot.Add(-24*time.Hour), 100)
	missed, err := f.runs.RecordMissed(ctx, runs.JobKey{AgentID: agent, Job: "blog"}, slot)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.jobState(c, agent, "blog").Health; got != "failed" {
		t.Errorf("health after a missed run = %q, want failed", got)
	}

	w := f.do(request{method: http.MethodGet, path: "/api/v1/runs/" + missed.ID.String(), cookie: c})
	if w.Code != http.StatusOK {
		t.Fatalf("get missed run: %d: %s", w.Code, w.Body)
	}
	var run struct {
		Status     string          `json:"status"`
		Trigger    string          `json:"trigger"`
		StartedAt  time.Time       `json:"started_at"`
		FinishedAt *time.Time      `json:"finished_at"`
		Result     json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &run); err != nil {
		t.Fatal(err)
	}
	if run.Status != "missed" || run.Trigger != "schedule" || !run.StartedAt.Equal(slot) ||
		run.FinishedAt == nil || !run.FinishedAt.Equal(slot) || string(run.Result) != "null" {
		t.Errorf("missed run view = %+v (result %s)", run, run.Result)
	}

	// The late result of the slot is newer than its missed run.
	f.finished(agent, "blog", agentpb.Status_STATUS_OK, slot, 100)
	if got := f.jobState(c, agent, "blog").Health; got != "ok" {
		t.Errorf("health after the slot's late result = %q, want ok", got)
	}
}

// TestRunStatusEnumHasMissed: the API document lists missed as a run status.
func TestRunStatusEnumHasMissed(t *testing.T) {
	f := newFixture(t)
	w := f.do(request{method: http.MethodGet, path: "/api/openapi.json"})
	if w.Code != http.StatusOK {
		t.Fatalf("openapi.json: %d", w.Code)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Enum []string `json:"enum"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	s, ok := doc.Components.Schemas["RunView"]
	if !ok {
		t.Fatal("no RunView schema")
	}
	if enum := s.Properties["status"].Enum; !slices.Contains(enum, "missed") {
		t.Errorf("run status enum = %v, want missed in it", enum)
	}
}
