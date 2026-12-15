package restores

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/runs"
)

func TestActive(t *testing.T) {
	ctx := context.Background()
	e := newStoreEnv(t)
	planned, running := e.createFor(t, e.agent, "blog"), e.createFor(t, e.agent, "wiki")
	e.plan(t, planned)
	e.run(t, running)
	tests := []struct {
		agent uuid.UUID
		job   string
		want  bool
	}{
		{e.agent, "blog", false},
		{e.agent, "wiki", true},
		{e.agent, "shop", false},
		{uuid.New(), "wiki", false},
	}
	for _, tc := range tests {
		if got, err := e.st.Active(ctx, tc.agent, tc.job); err != nil || got != tc.want {
			t.Errorf("Active(%s) = %v, %v; want %v", tc.job, got, err, tc.want)
		}
	}
}

func TestListOnlyStarted(t *testing.T) {
	ctx := context.Background()
	e := newStoreEnv(t)
	other := uuid.New()
	ids := map[string]uuid.UUID{}
	for i, name := range []string{"planning", "planned", "plan_failed", "running", "finished", "failed", "interrupted", "blog", "other"} {
		e.clock.Set(t0.Add(time.Duration(i) * time.Minute))
		switch name {
		case "blog":
			ids[name] = e.createFor(t, e.agent, "blog")
		case "other":
			ids[name] = e.createFor(t, other, "shop")
		default:
			ids[name] = e.create(t)
		}
	}
	e.clock.Set(t0.Add(10 * time.Minute))
	e.plan(t, ids["planned"])
	if err := e.st.SetPlanned(ctx, e.agent, planned(ids["plan_failed"], "nothing to restore")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"running", "finished", "failed", "interrupted", "blog"} {
		e.run(t, ids[name])
	}
	if err := e.st.SetPlanned(ctx, other, planned(ids["other"], "")); err != nil {
		t.Fatal(err)
	}
	if err := e.st.MarkRunning(ctx, ids["other"]); err != nil {
		t.Fatal(err)
	}
	for name, ok := range map[string]bool{"finished": true, "failed": false} {
		if _, err := e.st.Finish(ctx, e.agent, result(ids[name], ok, "")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.Interrupt(ctx, e.agent, []string{ids["running"].String(), ids["blog"].String(), ids["planning"].String()}, t0.Add(11*time.Minute)); err != nil {
		t.Fatal(err)
	}

	names := func(rs []Restore) []string {
		var out []string
		for _, r := range rs {
			for name, id := range ids {
				if id == r.ID {
					out = append(out, name)
				}
			}
		}
		return out
	}
	agent := e.agent
	tests := []struct {
		name string
		f    ListFilter
		want []string
	}{
		{"all", ListFilter{}, []string{"other", "blog", "interrupted", "failed", "finished", "running"}},
		{"agent and job", ListFilter{AgentID: &agent, Job: "shop"}, []string{"interrupted", "failed", "finished", "running"}},
		{"limit", ListFilter{AgentID: &agent, Limit: 2}, []string{"blog", "interrupted"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.st.List(ctx, tc.f)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(names(got), tc.want) {
				t.Errorf("List = %v, want %v", names(got), tc.want)
			}
		})
	}
}

func TestListLimits(t *testing.T) {
	e := newStoreEnv(t)
	for i := range 105 {
		e.clock.Set(t0.Add(time.Duration(i) * time.Second))
		e.run(t, e.create(t))
	}
	for _, tc := range []struct{ limit, want int }{{0, 20}, {5, 5}, {500, 100}} {
		got, err := e.st.List(context.Background(), ListFilter{Limit: tc.limit})
		if err != nil || len(got) != tc.want {
			t.Errorf("List(limit %d) = %d rows, %v; want %d", tc.limit, len(got), err, tc.want)
		}
	}
}

func TestGetUnknown(t *testing.T) {
	e := newStoreEnv(t)
	if _, err := e.st.Get(context.Background(), uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get = %v, want ErrNotFound", err)
	}
}

// TestScanNamesBadField: a stored id that is not a UUID is reported with the
// column it is in.
func TestScanNamesBadField(t *testing.T) {
	tests := []struct {
		column, update, want string
	}{
		{"source_agent_id", `UPDATE restores SET source_agent_id = 'bad' WHERE id = ?`, "parse source agent"},
		{"target_agent_id", `UPDATE restores SET target_agent_id = 'bad' WHERE id = ?`, "parse target agent"},
	}
	for _, tc := range tests {
		t.Run(tc.column, func(t *testing.T) {
			e := newStoreEnv(t)
			id := e.create(t)
			if _, err := e.st.DB.Exec(tc.update, id.String()); err != nil {
				t.Fatal(err)
			}
			_, err := e.st.Get(context.Background(), id)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Get = %v, want an error naming %q", err, tc.want)
			}
		})
	}
}

func TestSafetyManifest(t *testing.T) {
	ctx := context.Background()
	e := newStoreEnv(t)
	id := e.create(t)
	e.run(t, id)
	res := result(id, true, "")
	res.SafetyArchiveKey = e.safetyKey()
	if _, err := e.st.Finish(ctx, e.agent, res); err != nil {
		t.Fatal(err)
	}
	key := runs.JobKey{AgentID: e.agent, Job: "shop"}
	got, ok, err := e.st.SafetyManifest(ctx, key, e.safetyKey())
	if err != nil || !ok || string(got) != `{"safety":true}` {
		t.Errorf("SafetyManifest = %q, %v, %v; want the stored manifest", got, ok, err)
	}
	if _, ok, err := e.st.SafetyManifest(ctx, key, e.agent.String()+"/shop/pre-restore/other.tar.zst.age"); err != nil || ok {
		t.Errorf("SafetyManifest of an unknown key = %v, %v; want not found", ok, err)
	}
	if _, ok, err := e.st.SafetyManifest(ctx, runs.JobKey{AgentID: uuid.New(), Job: "shop"}, e.safetyKey()); err != nil || ok {
		t.Errorf("SafetyManifest for another agent = %v, %v; want not found", ok, err)
	}
	if _, ok, err := e.st.SafetyManifest(ctx, key, ""); err != nil || ok {
		t.Errorf("SafetyManifest of the empty key = %v, %v; want not found", ok, err)
	}
}
