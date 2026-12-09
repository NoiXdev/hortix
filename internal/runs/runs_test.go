package runs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/hubrpc"
	"github.com/noixdev/hortix/internal/store"
)

// t0 is the fixture's reference instant.
var t0 = time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)

// received is the instant the test service stores as received_at.
var received = time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newService returns a Service on a fresh hub database and its log.
func newService(t *testing.T) (*Service, *sql.DB, *syncBuf) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	buf := &syncBuf{}
	svc := &Service{DB: st.DB(), Now: func() time.Time { return received }, Log: slog.New(slog.NewTextHandler(buf, nil))}
	return svc, st.DB(), buf
}

func addAgent(t *testing.T, db *sql.DB) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.Exec(`INSERT INTO agents (id, name, enrolled_at) VALUES (?, 'a', 1)`, id.String()); err != nil {
		t.Fatal(err)
	}
	return id
}

func result(id, job string, st agentpb.Status, started time.Time) *agentpb.RunResult {
	return &agentpb.RunResult{
		RunId: id, Job: job, Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, Status: st,
		StartedAt: timestamppb.New(started), FinishedAt: timestamppb.New(started.Add(90 * time.Second)),
		ArchiveName: job + "-20261208T030000Z.tar.zst.age", SizeBytes: 4096,
		Steps: []*agentpb.Step{{Name: "dump", Ok: true, DurationMs: 12}},
	}
}

func started(id, job string, at time.Time) *agentpb.RunStarted {
	return &agentpb.RunStarted{RunId: id, Job: job, Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, StartedAt: timestamppb.New(at)}
}

func mustResult(t *testing.T, svc *Service, agent uuid.UUID, r *agentpb.RunResult) {
	t.Helper()
	if _, err := svc.RunResult(context.Background(), agent, r); err != nil {
		t.Fatal(err)
	}
}

func mustStarted(t *testing.T, svc *Service, agent uuid.UUID, m *agentpb.RunStarted) {
	t.Helper()
	if err := svc.RunStarted(context.Background(), agent, m); err != nil {
		t.Fatal(err)
	}
}

func TestLastPerJob(t *testing.T) {
	svc, db, _ := newService(t)
	a, b := addAgent(t, db), addAgent(t, db)
	ids := map[string]string{}
	for _, name := range []string{"a-blog-ok", "a-blog-failed", "a-blog-running", "a-shop-running", "b-blog-ok", "a-wiki-ok", "a-wiki-busy"} {
		ids[name] = uuid.NewString()
	}
	mustResult(t, svc, a, result(ids["a-blog-ok"], "blog", agentpb.Status_STATUS_OK, t0.Add(-2*time.Hour)))
	mustResult(t, svc, a, result(ids["a-blog-failed"], "blog", agentpb.Status_STATUS_FAILED, t0.Add(-time.Hour)))
	mustStarted(t, svc, a, started(ids["a-blog-running"], "blog", t0))
	mustStarted(t, svc, a, started(ids["a-shop-running"], "shop", t0))
	mustResult(t, svc, b, result(ids["b-blog-ok"], "blog", agentpb.Status_STATUS_OK, t0.Add(-3*time.Hour)))
	mustResult(t, svc, a, result(ids["a-wiki-ok"], "wiki", agentpb.Status_STATUS_OK, t0))
	mustResult(t, svc, a, result(ids["a-wiki-busy"], "wiki", agentpb.Status_STATUS_SKIPPED_BUSY, t0.Add(time.Minute)))

	got, err := svc.LastPerJob(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		key    JobKey
		run    string
		status Status
	}{
		{"newest final beats a newer running run", JobKey{a, "blog"}, "a-blog-failed", StatusFailed},
		{"running counts when there is no final run", JobKey{a, "shop"}, "a-shop-running", StatusRunning},
		{"jobs of other agents are separate", JobKey{b, "blog"}, "b-blog-ok", StatusOK},
		{"skipped_busy is final", JobKey{a, "wiki"}, "a-wiki-busy", StatusSkippedBusy},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := got[tc.key]
			if !ok {
				t.Fatalf("no run for %v", tc.key)
			}
			if r.ID.String() != ids[tc.run] || r.Status != tc.status || r.AgentID != tc.key.AgentID || r.Job != tc.key.Job {
				t.Errorf("run = %s %s %s/%s, want %s (%s) %s", r.ID, r.Status, r.AgentID, r.Job, tc.run, ids[tc.run], tc.status)
			}
		})
	}
	if len(got) != len(tests) {
		t.Errorf("LastPerJob has %d entries, want %d", len(got), len(tests))
	}
}

// insertRuns stores n final runs of job, one per minute before t0, directly.
func insertRuns(t *testing.T, db *sql.DB, agent uuid.UUID, job string, n int) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		at := t0.Add(-time.Duration(i+1) * time.Minute).UnixMilli()
		if _, err := tx.Exec(`INSERT INTO runs (id, agent_id, job, "trigger", status, started_at, finished_at, received_at)
			VALUES (?, ?, ?, 'schedule', 'ok', ?, ?, ?)`, uuid.NewString(), agent.String(), job, at, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestListFilters(t *testing.T) {
	svc, db, _ := newService(t)
	a, b := addAgent(t, db), addAgent(t, db)
	// Two runs share started_at: ties are ordered by id.
	tieLow, tieHigh := "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	mustResult(t, svc, a, result(tieHigh, "blog", agentpb.Status_STATUS_OK, t0))
	mustResult(t, svc, a, result(tieLow, "blog", agentpb.Status_STATUS_OK, t0))
	older := uuid.NewString()
	mustResult(t, svc, a, result(older, "blog", agentpb.Status_STATUS_PARTIAL, t0.Add(-time.Hour)))
	shop := uuid.NewString()
	mustStarted(t, svc, a, started(shop, "shop", t0.Add(time.Hour)))
	other := uuid.NewString()
	mustResult(t, svc, b, result(other, "blog", agentpb.Status_STATUS_FAILED, t0.Add(-30*time.Minute)))

	tests := []struct {
		name string
		f    Filter
		want []string
	}{
		{"everything newest first", Filter{}, []string{shop, tieLow, tieHigh, other, older}},
		{"one agent", Filter{AgentID: &a}, []string{shop, tieLow, tieHigh, older}},
		{"one job of every agent", Filter{Job: "blog"}, []string{tieLow, tieHigh, other, older}},
		{"agent and job", Filter{AgentID: &b, Job: "blog"}, []string{other}},
		{"before is exclusive", Filter{Before: t0}, []string{other, older}},
		{"cursor resumes inside a tie", Filter{Before: t0, BeforeID: uuid.MustParse(tieLow)}, []string{tieHigh, other, older}},
		{"cursor after the last tie", Filter{Before: t0, BeforeID: uuid.MustParse(tieHigh)}, []string{other, older}},
		{"cursor without tie", Filter{Before: t0.Add(time.Hour), BeforeID: uuid.MustParse(shop)}, []string{tieLow, tieHigh, other, older}},
		{"limit", Filter{Limit: 2}, []string{shop, tieLow}},
		{"no match", Filter{Job: "wiki"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := svc.List(context.Background(), tc.f)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, r := range got {
				ids = append(ids, r.ID.String())
			}
			if fmt.Sprint(ids) != fmt.Sprint(tc.want) {
				t.Errorf("List = %v, want %v", ids, tc.want)
			}
		})
	}
}

func TestListLimits(t *testing.T) {
	svc, db, _ := newService(t)
	a := addAgent(t, db)
	insertRuns(t, db, a, "bulk", 520)
	tests := []struct {
		name  string
		limit int
		want  int
	}{
		{"default", 0, 50},
		{"negative means default", -1, 50},
		{"explicit", 7, 7},
		{"capped", 1000, 500},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := svc.List(context.Background(), Filter{Limit: tc.limit})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want {
				t.Errorf("List(limit %d) returned %d runs, want %d", tc.limit, len(got), tc.want)
			}
		})
	}
}

func TestGet(t *testing.T) {
	svc, db, _ := newService(t)
	a := addAgent(t, db)
	done := result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, t0)
	done.Trigger = agentpb.Trigger_TRIGGER_MANUAL
	mustResult(t, svc, a, done)
	running := uuid.NewString()
	mustStarted(t, svc, a, started(running, "shop", t0))
	finished := t0.Add(90 * time.Second)

	tests := []struct {
		name    string
		id      string
		want    Run
		result  *agentpb.RunResult
		wantErr error
	}{
		{"final run with its result", done.GetRunId(), Run{
			ID: uuid.MustParse(done.GetRunId()), AgentID: a, Job: "blog", Trigger: TriggerManual, Status: StatusOK,
			StartedAt: t0, FinishedAt: &finished, ArchiveName: done.GetArchiveName(), SizeBytes: 4096, ReceivedAt: received,
		}, done, nil},
		{"running run has no result", running, Run{
			ID: uuid.MustParse(running), AgentID: a, Job: "shop", Trigger: TriggerSchedule, Status: StatusRunning,
			StartedAt: t0, ReceivedAt: received,
		}, nil, nil},
		{"unknown id", uuid.NewString(), Run{}, nil, ErrNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, res, err := svc.Get(context.Background(), uuid.MustParse(tc.id))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Get err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			assertRun(t, got, tc.want)
			if !proto.Equal(res, tc.result) {
				t.Errorf("result = %v, want %v", res, tc.result)
			}
		})
	}
}

func assertRun(t *testing.T, got, want Run) {
	t.Helper()
	sameFinish := (got.FinishedAt == nil) == (want.FinishedAt == nil) &&
		(got.FinishedAt == nil || got.FinishedAt.Equal(*want.FinishedAt))
	g, w := got, want
	g.FinishedAt, w.FinishedAt = nil, nil
	if !sameFinish || g.ID != w.ID || g.AgentID != w.AgentID || g.Job != w.Job || g.Trigger != w.Trigger ||
		g.Status != w.Status || !g.StartedAt.Equal(w.StartedAt) || g.ArchiveName != w.ArchiveName ||
		g.SizeBytes != w.SizeBytes || !g.ReceivedAt.Equal(w.ReceivedAt) {
		t.Errorf("run = %+v (finished %v), want %+v (finished %v)", got, got.FinishedAt, want, want.FinishedAt)
	}
}

func TestRunNowOffline(t *testing.T) {
	id, err := RunNow(hubrpc.NewRegistry(time.Now), uuid.New(), "blog")
	if !errors.Is(err, hubrpc.ErrAgentOffline) {
		t.Fatalf("RunNow = %v, want ErrAgentOffline", err)
	}
	if id != "" {
		t.Errorf("request id %q for a request that was not sent", id)
	}
}

// fakePusher records the pushed message and answers with err.
type fakePusher struct {
	err   error
	agent uuid.UUID
	msg   *agentpb.HubMessage
}

func (f *fakePusher) Push(agentID uuid.UUID, m *agentpb.HubMessage) error {
	f.agent, f.msg = agentID, m
	return f.err
}

func TestRunNowDelivery(t *testing.T) {
	tests := []struct {
		name    string
		pushErr error
	}{
		{"delivered", nil},
		{"delivery unknown", hubrpc.ErrPushTimeout},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakePusher{err: tc.pushErr}
			agent := uuid.New()
			id, err := RunNow(p, agent, "blog")
			if err != tc.pushErr { // unchanged, not merely wrapping it
				t.Fatalf("RunNow err = %v, want %v unchanged", err, tc.pushErr)
			}
			if p.agent != agent || p.msg.GetRunJob().GetJob() != "blog" {
				t.Fatalf("pushed %v to %s", p.msg, p.agent)
			}
			sent := p.msg.GetRunJob().GetRequestId()
			if u, perr := uuid.Parse(sent); perr != nil || u.Version() != 4 || u.String() != sent {
				t.Fatalf("request id %q is not a canonical UUIDv4", sent)
			}
			want := sent
			if tc.pushErr != nil {
				want = ""
			}
			if id != want {
				t.Errorf("request id = %q, want %q", id, want)
			}
		})
	}
}
