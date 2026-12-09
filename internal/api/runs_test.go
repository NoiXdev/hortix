package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
)

// runsPage is the body of GET /runs.
type runsPage struct {
	Runs []struct {
		ID     string `json:"id"`
		Job    string `json:"job"`
		Status string `json:"status"`
	} `json:"runs"`
	NextCursor string `json:"next_cursor"`
}

func TestRunsPaging(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	viewerC := f.viewerCookie()
	add := func(id string, at time.Time, job string) string {
		t.Helper()
		if _, err := f.runs.RunResult(context.Background(), s.agent, &agentpb.RunResult{
			RunId: id, Job: job, Status: agentpb.Status_STATUS_OK, Trigger: agentpb.Trigger_TRIGGER_MANUAL,
			StartedAt: timestamppb.New(at), FinishedAt: timestamppb.New(at.Add(time.Second)),
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Three runs share one millisecond, so a page boundary falls inside the
	// tie.
	tieA := add("00000000-0000-4000-8000-00000000000a", t0, "shop")
	tieB := add("00000000-0000-4000-8000-00000000000b", t0, "shop")
	tieC := add("00000000-0000-4000-8000-00000000000c", t0, "blog")
	older := add(uuid.NewString(), t0.Add(-2*time.Hour), "shop")
	all := []string{tieA, tieB, tieC, s.run.String(), older}

	var got []string
	cursor := ""
	for page := 0; ; page++ {
		if page > len(all) {
			t.Fatal("paging does not end")
		}
		q := url.Values{"limit": {"2"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		w := f.do(request{method: http.MethodGet, path: "/api/v1/runs?" + q.Encode(), cookie: viewerC})
		if w.Code != http.StatusOK {
			t.Fatalf("page %d: %d %s", page, w.Code, w.Body)
		}
		p := decode[runsPage](t, w)
		for _, r := range p.Runs {
			got = append(got, r.ID)
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if !slices.Equal(got, all) {
		t.Errorf("paged runs = %v, want %v", got, all)
	}

	filtered := []struct {
		name  string
		query string
		want  []string
	}{
		{"by job", "job=blog", []string{tieC}},
		{"by agent", "agent=" + s.agent.String() + "&limit=1", []string{tieA}},
		{"other agent", "agent=" + uuid.NewString(), nil},
	}
	for _, tt := range filtered {
		t.Run(tt.name, func(t *testing.T) {
			p := decode[runsPage](t, f.do(request{method: http.MethodGet, path: "/api/v1/runs?" + tt.query, cookie: viewerC}))
			var ids []string
			for _, r := range p.Runs {
				ids = append(ids, r.ID)
			}
			if !slices.Equal(ids, tt.want) {
				t.Errorf("runs = %v, want %v", ids, tt.want)
			}
		})
	}
}

func TestRunsBadQuery(t *testing.T) {
	f := newFixture(t)
	viewerC := f.viewerCookie()
	b64 := base64.RawURLEncoding.EncodeToString
	tests := []struct {
		name  string
		query string
	}{
		{"limit zero", "limit=0"},
		{"limit too big", "limit=501"},
		{"limit not a number", "limit=ten"},
		{"agent not a uuid", "agent=web"},
		{"cursor not base64", "cursor=%25%25"},
		{"cursor without separator", "cursor=" + b64([]byte("12345"))},
		{"cursor bad time", "cursor=" + b64([]byte("soon:"+uuid.NewString()))},
		{"cursor bad id", "cursor=" + b64([]byte("12345:nope"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/runs?" + tt.query, cookie: viewerC}), http.StatusUnprocessableEntity, "")
		})
	}
}

func TestGetRun(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	viewerC := f.viewerCookie()

	w := f.do(request{method: http.MethodGet, path: "/api/v1/runs/" + s.run.String(), cookie: viewerC})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	got := decode[struct {
		ID      string `json:"id"`
		AgentID string `json:"agent_id"`
		Status  string `json:"status"`
		Result  *struct {
			Steps []struct {
				Name       string `json:"name"`
				DurationMS int64  `json:"duration_ms"`
			} `json:"steps"`
			Targets []struct {
				TargetID string `json:"target_id"`
				Uploaded bool   `json:"uploaded"`
			} `json:"targets"`
			Warnings []string       `json:"warnings"`
			Manifest map[string]any `json:"manifest"`
		} `json:"result"`
	}](t, w)
	if got.ID != s.run.String() || got.AgentID != s.agent.String() || got.Status != "ok" || got.Result == nil {
		t.Fatalf("run = %+v", got)
	}
	r := got.Result
	if len(r.Steps) != 1 || r.Steps[0].Name != "dump" || r.Steps[0].DurationMS != 1200 ||
		len(r.Targets) != 1 || r.Targets[0].TargetID != s.target.ID || !r.Targets[0].Uploaded ||
		!slices.Equal(r.Warnings, []string{"slow upload"}) || r.Manifest["job"] != "shop" {
		t.Errorf("result = %+v", r)
	}

	for _, id := range []string{uuid.NewString(), "nope"} {
		wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/runs/" + id, cookie: viewerC}), http.StatusNotFound, "run not found")
	}
}

// TestRunResultAlwaysPresent: result is null, not absent, in lists and for
// a running run, so the generated client type holds.
func TestRunResultAlwaysPresent(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	c := f.viewerCookie()
	running := uuid.New()
	if err := f.runs.RunStarted(context.Background(), s.agent, &agentpb.RunStarted{
		RunId: running.String(), Job: s.present, Trigger: agentpb.Trigger_TRIGGER_MANUAL, StartedAt: timestamppb.New(t0),
	}); err != nil {
		t.Fatal(err)
	}
	list := decode[struct {
		Runs []map[string]json.RawMessage `json:"runs"`
	}](t, f.do(request{method: http.MethodGet, path: "/api/v1/runs", cookie: c})).Runs
	one := decode[map[string]json.RawMessage](t, f.do(request{method: http.MethodGet, path: "/api/v1/runs/" + running.String(), cookie: c}))
	for i, r := range append(list, one) {
		if v, ok := r["result"]; !ok || string(v) != "null" {
			t.Errorf("run %d result = %s (present %v), want null", i, v, ok)
		}
	}
}
