package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/hub"
)

// jobStateBody is the derived part of a job as the API returns it.
type jobStateBody struct {
	Name            string `json:"name"`
	EffectivePolicy *struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Schedule  string `json:"schedule"`
		IsDefault bool   `json:"is_default"`
	} `json:"effective_policy"`
	NextRunAt     *time.Time `json:"next_run_at"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	Health        string     `json:"health"`
}

// enrollAgent enrolls an agent called name.
func (f *fixture) enrollAgent(name string) uuid.UUID {
	f.t.Helper()
	ctx := context.Background()
	tok, err := f.enroll.CreateToken(ctx, 1, time.Hour, "test")
	if err != nil {
		f.t.Fatal(err)
	}
	id, err := f.enroll.Claim(ctx, tok, name)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

// report stores an inventory of the agent, reported in zone.
func (f *fixture) report(agent uuid.UUID, zone string, jobs ...*agentpb.InventoryJob) {
	f.t.Helper()
	inv := &hub.Inventory{DB: f.db, Now: f.clk.Now}
	if err := inv.Inventory(context.Background(), agent, &agentpb.Inventory{Jobs: jobs, Timezone: zone}); err != nil {
		f.t.Fatal(err)
	}
}

// finished stores a final run of job that started at started and finished a
// minute later.
func (f *fixture) finished(agent uuid.UUID, job string, st agentpb.Status, started time.Time, size int64, outcomes ...*agentpb.TargetOutcome) {
	f.t.Helper()
	if _, err := f.runs.RunResult(context.Background(), agent, &agentpb.RunResult{
		RunId: uuid.NewString(), Job: job, Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, Status: st,
		StartedAt: timestamppb.New(started), FinishedAt: timestamppb.New(started.Add(time.Minute)),
		SizeBytes: size, Targets: outcomes,
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) jobState(c *http.Cookie, agent uuid.UUID, job string) jobStateBody {
	f.t.Helper()
	w := f.do(request{method: http.MethodGet, path: "/api/v1/jobs/" + agent.String() + "/" + job, cookie: c})
	if w.Code != http.StatusOK {
		f.t.Fatalf("get job: status %d: %s", w.Code, w.Body)
	}
	return decode[jobStateBody](f.t, w)
}

func TestJobHealth(t *testing.T) {
	ok, partial, failed, busy := agentpb.Status_STATUS_OK, agentpb.Status_STATUS_PARTIAL, agentpb.Status_STATUS_FAILED, agentpb.Status_STATUS_SKIPPED_BUSY
	problem := []*agentpb.Problem{{Container: "blog-web-1", Label: "hortix.paths", Message: "path does not exist"}}
	tests := []struct {
		name        string
		runs        []agentpb.Status // oldest first, an hour apart
		running     bool             // a run started after them is still running
		problems    []*agentpb.Problem
		revoked     bool
		want        string
		lastSuccess int // index into runs of the newest success; -1: none
	}{
		{"no run yet", nil, false, nil, false, "unknown", -1},
		{"only a running run", nil, true, nil, false, "unknown", -1},
		{"revoked agent", []agentpb.Status{ok}, false, nil, true, "unknown", 0},
		{"last run failed", []agentpb.Status{ok, failed}, false, nil, false, "failed", 0},
		{"failed beats label problems", []agentpb.Status{failed}, false, problem, false, "failed", -1},
		{"last run partial", []agentpb.Status{ok, partial}, false, nil, false, "warning", 1},
		{"last run skipped busy", []agentpb.Status{ok, busy}, false, nil, false, "warning", 0},
		{"label problems", []agentpb.Status{ok}, false, problem, false, "warning", 0},
		{"last run ok", []agentpb.Status{failed, ok}, false, nil, false, "ok", 1},
		{"a running run does not hide the last final one", []agentpb.Status{ok}, true, nil, false, "ok", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.viewerCookie()
			agent := f.enrollAgent("web")
			f.report(agent, "UTC", &agentpb.InventoryJob{Name: "blog", Problems: tt.problems})
			start := t0.Add(-24 * time.Hour)
			for i, st := range tt.runs {
				f.finished(agent, "blog", st, start.Add(time.Duration(i)*time.Hour), 100)
			}
			if tt.running {
				if err := f.runs.RunStarted(context.Background(), agent, &agentpb.RunStarted{
					RunId: uuid.NewString(), Job: "blog", Trigger: agentpb.Trigger_TRIGGER_MANUAL, StartedAt: timestamppb.New(t0),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tt.revoked {
				if err := f.enroll.Revoke(context.Background(), agent); err != nil {
					t.Fatal(err)
				}
			}
			got := f.jobState(c, agent, "blog")
			if got.Health != tt.want {
				t.Errorf("health = %q, want %q", got.Health, tt.want)
			}
			switch {
			case tt.lastSuccess < 0 && got.LastSuccessAt != nil:
				t.Errorf("last_success_at = %s, want null", got.LastSuccessAt)
			case tt.lastSuccess >= 0:
				want := start.Add(time.Duration(tt.lastSuccess)*time.Hour + time.Minute)
				if got.LastSuccessAt == nil || !got.LastSuccessAt.Equal(want) {
					t.Errorf("last_success_at = %v, want %s", got.LastSuccessAt, want)
				}
			}
		})
	}
}

func TestJobNextRun(t *testing.T) {
	// t0 is 2026-12-08 10:00 UTC; Berlin is UTC+1 in December.
	tests := []struct {
		name        string
		zone        string
		assign      bool // assign "hourly" instead of using the default "nightly"
		noPolicy    bool
		job         string
		wantPolicy  string // "" for a null effective_policy
		wantDefault bool
		wantNext    *time.Time
	}{
		{"default policy", "Europe/Berlin", false, false, "blog", "nightly", true, ptr(time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC))},
		{"explicit assignment", "Europe/Berlin", true, false, "blog", "hourly", false, ptr(time.Date(2026, 12, 8, 10, 15, 0, 0, time.UTC))},
		{"zone in UTC", "UTC", false, false, "blog", "nightly", true, ptr(time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC))},
		{"unknown zone", "", false, false, "blog", "nightly", true, nil},
		{"invalid zone", "Mars/Base", false, false, "blog", "nightly", true, nil},
		{"absent job", "Europe/Berlin", false, false, "shop", "nightly", true, nil},
		{"no policy applies", "Europe/Berlin", false, true, "blog", "", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.viewerCookie()
			ctx := context.Background()
			agent := f.enrollAgent("web")
			f.report(agent, tt.zone, &agentpb.InventoryJob{Name: "blog"}, &agentpb.InventoryJob{Name: "shop"})
			f.clk.Add(time.Second)
			f.report(agent, tt.zone, &agentpb.InventoryJob{Name: "blog"}) // shop drops out
			if !tt.noPolicy {
				if _, err := f.cat.CreatePolicy(ctx, catalog.Policy{Name: "nightly", Schedule: "0 3 * * *"}); err != nil {
					t.Fatal(err)
				}
				hourly, err := f.cat.CreatePolicy(ctx, catalog.Policy{Name: "hourly", Schedule: "15 * * * *"})
				if err != nil {
					t.Fatal(err)
				}
				if tt.assign {
					if err := f.cat.AssignPolicy(ctx, agent, tt.job, &hourly.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			got := f.jobState(c, agent, tt.job)
			switch {
			case tt.wantPolicy == "" && got.EffectivePolicy != nil:
				t.Errorf("effective_policy = %+v, want null", *got.EffectivePolicy)
			case tt.wantPolicy != "" && (got.EffectivePolicy == nil || got.EffectivePolicy.Name != tt.wantPolicy ||
				got.EffectivePolicy.IsDefault != tt.wantDefault || got.EffectivePolicy.ID == "" || got.EffectivePolicy.Schedule == ""):
				t.Errorf("effective_policy = %+v, want %s (is_default %v)", got.EffectivePolicy, tt.wantPolicy, tt.wantDefault)
			}
			switch {
			case tt.wantNext == nil && got.NextRunAt != nil:
				t.Errorf("next_run_at = %s, want null", got.NextRunAt)
			case tt.wantNext != nil && (got.NextRunAt == nil || !got.NextRunAt.Equal(*tt.wantNext)):
				t.Errorf("next_run_at = %v, want %s", got.NextRunAt, tt.wantNext)
			}
		})
	}
}

// TestJobFieldsAlwaysPresent: the list and the detail carry every field,
// null or empty when unset, so the generated client types hold.
func TestJobFieldsAlwaysPresent(t *testing.T) {
	f := newFixture(t)
	c := f.viewerCookie()
	agent := f.enrollAgent("web")
	f.report(agent, "", &agentpb.InventoryJob{Name: "blog"})
	fields := []string{"members", "effective_policy", "next_run_at", "last_success_at", "health", "last_run"}
	for _, path := range []string{"/api/v1/jobs", "/api/v1/jobs/" + agent.String() + "/blog"} {
		w := f.do(request{method: http.MethodGet, path: path, cookie: c})
		var job map[string]json.RawMessage
		if path == "/api/v1/jobs" {
			jobs := decode[struct {
				Jobs []map[string]json.RawMessage `json:"jobs"`
			}](t, w).Jobs
			if len(jobs) != 1 {
				t.Fatalf("jobs = %v", jobs)
			}
			job = jobs[0]
		} else {
			job = decode[map[string]json.RawMessage](t, w)
		}
		for _, k := range fields {
			if _, ok := job[k]; !ok {
				t.Errorf("%s: field %q missing in %s", path, k, w.Body)
			}
		}
		if string(job["members"]) != "[]" {
			t.Errorf("%s: members = %s, want []", path, job["members"])
		}
		for _, k := range []string{"last_run", "effective_policy", "next_run_at", "last_success_at"} {
			if string(job[k]) != "null" {
				t.Errorf("%s: %s = %s, want null", path, k, job[k])
			}
		}
	}
}

// TestNullableFieldsTypedNullable: every view field the API can send as
// null is nullable in the OpenAPI document, and the shared views stay
// non-nullable where they are never null, so the generated client types
// hold.
func TestNullableFieldsTypedNullable(t *testing.T) {
	f := newFixture(t)
	w := f.do(request{method: http.MethodGet, path: "/api/openapi.json"})
	if w.Code != http.StatusOK {
		t.Fatalf("openapi.json: %d", w.Code)
	}
	type schema struct {
		Ref        string             `json:"$ref"`
		Type       any                `json:"type"`
		Properties map[string]*schema `json:"properties"`
	}
	doc := decode[struct {
		Components struct {
			Schemas map[string]*schema `json:"schemas"`
		} `json:"components"`
	}](t, w)
	schemas := doc.Components.Schemas
	// nullable resolves a $ref and reports whether the type admits null.
	nullable := func(s *schema) bool {
		if s.Ref != "" {
			s = schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")]
		}
		types, _ := s.Type.([]any)
		return slices.Contains(types, any("null"))
	}
	tests := []struct {
		view, field string
		want        bool
	}{
		{"JobView", "last_run", true},
		{"JobView", "effective_policy", true},
		{"JobView", "next_run_at", true},
		{"JobView", "last_success_at", true},
		{"JobView", "policy_id", true},
		{"RunView", "result", true},
		{"RunView", "finished_at", true},
		{"ListRunsOutputBody", "runs", true}, // arrays are nullable by default; the items are not
		{"PolicyView", "retention", false},
	}
	for _, tt := range tests {
		t.Run(tt.view+"."+tt.field, func(t *testing.T) {
			v, ok := schemas[tt.view]
			if !ok || v.Properties[tt.field] == nil {
				t.Fatalf("no schema for %s.%s", tt.view, tt.field)
			}
			if got := nullable(v.Properties[tt.field]); got != tt.want {
				t.Errorf("%s.%s nullable = %v, want %v", tt.view, tt.field, got, tt.want)
			}
		})
	}
	if nullable(&schema{Ref: "#/components/schemas/RunView"}) {
		t.Error("RunView is nullable; only the job's last_run may be null")
	}
}

func ptr[T any](v T) *T { return &v }
