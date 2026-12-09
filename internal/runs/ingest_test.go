package runs

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

func countRows(t *testing.T, db *sql.DB, id string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM runs WHERE id = ?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRunResultIdempotent(t *testing.T) {
	id := uuid.NewString()
	first := result(id, "blog", agentpb.Status_STATUS_OK, t0)
	altered := result(id, "blog", agentpb.Status_STATUS_FAILED, t0.Add(time.Minute))
	altered.ArchiveName, altered.Error = "", "boom"
	tests := []struct {
		name       string
		deliveries []*agentpb.RunResult
	}{
		{"the same result twice", []*agentpb.RunResult{first, first}},
		{"a later copy never overwrites the stored result", []*agentpb.RunResult{first, altered}},
		{"three deliveries", []*agentpb.RunResult{first, first, first}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, db, logs := newService(t)
			a := addAgent(t, db)
			for i, r := range tc.deliveries {
				// nil means the hub acknowledges the delivery.
				if _, err := svc.RunResult(context.Background(), a, r); err != nil {
					t.Fatalf("delivery %d: RunResult = %v, want nil so it is acked", i+1, err)
				}
			}
			if n := countRows(t, db, id); n != 1 {
				t.Fatalf("%d rows for run %s, want 1", n, id)
			}
			run, res, err := svc.Get(context.Background(), uuid.MustParse(id))
			if err != nil {
				t.Fatal(err)
			}
			if run.Status != StatusOK || !proto.Equal(res, first) {
				t.Errorf("stored %s %v, want the first delivery", run.Status, res)
			}
			if strings.Contains(logs.String(), "level=") {
				t.Errorf("a duplicate delivery was logged:\n%s", logs.String())
			}
		})
	}
}

func TestRunStartedThenResult(t *testing.T) {
	id := uuid.NewString()
	done := result(id, "blog", agentpb.Status_STATUS_PARTIAL, t0)
	finished := t0.Add(90 * time.Second)
	final := Run{ID: uuid.MustParse(id), Job: "blog", Trigger: TriggerSchedule, Status: StatusPartial,
		StartedAt: t0, FinishedAt: &finished, ArchiveName: done.GetArchiveName(), SizeBytes: 4096, ReceivedAt: received}
	runningRun := Run{ID: uuid.MustParse(id), Job: "blog", Trigger: TriggerSchedule, Status: StatusRunning,
		StartedAt: t0, ReceivedAt: received}
	tests := []struct {
		name       string
		msgs       []proto.Message
		want       Run
		wantResult *agentpb.RunResult
	}{
		{"start then result", []proto.Message{started(id, "blog", t0), done}, final, done},
		{"a start after its result is ignored", []proto.Message{done, started(id, "blog", t0.Add(time.Hour))}, final, done},
		{"start only", []proto.Message{started(id, "blog", t0)}, runningRun, nil},
		{"a second start keeps the first", []proto.Message{started(id, "blog", t0), started(id, "blog", t0.Add(time.Hour))}, runningRun, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, db, _ := newService(t)
			a := addAgent(t, db)
			for _, m := range tc.msgs {
				switch m := m.(type) {
				case *agentpb.RunStarted:
					mustStarted(t, svc, a, m)
				case *agentpb.RunResult:
					mustResult(t, svc, a, m)
				}
			}
			if n := countRows(t, db, id); n != 1 {
				t.Fatalf("%d rows, want 1", n)
			}
			got, res, err := svc.Get(context.Background(), uuid.MustParse(id))
			if err != nil {
				t.Fatal(err)
			}
			want := tc.want
			want.AgentID = a
			assertRun(t, got, want)
			if !proto.Equal(res, tc.wantResult) {
				t.Errorf("result = %v, want %v", res, tc.wantResult)
			}
		})
	}
}

func TestRunIngestAnomalies(t *testing.T) {
	id := uuid.NewString()
	tests := []struct {
		name string
		// ingest delivers the messages; other is a second agent.
		ingest     func(t *testing.T, svc *Service, a, other uuid.UUID)
		wantRows   int
		wantStatus Status
		wantTrig   Trigger
		wantAgent  string // "a" or "other"
		wantWarn   string // "" means nothing may be logged
	}{
		{
			name: "result with a run id that is not a UUID",
			ingest: func(t *testing.T, svc *Service, a, _ uuid.UUID) {
				mustResult(t, svc, a, result("not-a-uuid", "blog", agentpb.Status_STATUS_OK, t0))
			},
			wantWarn: "not-a-uuid",
		},
		{
			name: "start with a run id that is not a UUID",
			ingest: func(t *testing.T, svc *Service, a, _ uuid.UUID) {
				mustStarted(t, svc, a, started("../etc", "blog", t0))
			},
			wantWarn: "../etc",
		},
		{
			name: "unspecified status is stored as failed",
			ingest: func(t *testing.T, svc *Service, a, _ uuid.UUID) {
				mustResult(t, svc, a, result(id, "blog", agentpb.Status_STATUS_UNSPECIFIED, t0))
			},
			wantRows: 1, wantStatus: StatusFailed, wantTrig: TriggerSchedule, wantAgent: "a", wantWarn: id,
		},
		{
			name: "unspecified trigger is stored as schedule",
			ingest: func(t *testing.T, svc *Service, a, _ uuid.UUID) {
				r := result(id, "blog", agentpb.Status_STATUS_OK, t0)
				r.Trigger = agentpb.Trigger_TRIGGER_UNSPECIFIED
				mustResult(t, svc, a, r)
			},
			wantRows: 1, wantStatus: StatusOK, wantTrig: TriggerSchedule, wantAgent: "a", wantWarn: id,
		},
		{
			name: "unspecified trigger of a start",
			ingest: func(t *testing.T, svc *Service, a, _ uuid.UUID) {
				m := started(id, "blog", t0)
				m.Trigger = agentpb.Trigger_TRIGGER_UNSPECIFIED
				mustStarted(t, svc, a, m)
			},
			wantRows: 1, wantStatus: StatusRunning, wantTrig: TriggerSchedule, wantAgent: "a", wantWarn: id,
		},
		{
			name: "manual trigger",
			ingest: func(t *testing.T, svc *Service, a, _ uuid.UUID) {
				r := result(id, "blog", agentpb.Status_STATUS_OK, t0)
				r.Trigger = agentpb.Trigger_TRIGGER_MANUAL
				mustResult(t, svc, a, r)
			},
			wantRows: 1, wantStatus: StatusOK, wantTrig: TriggerManual, wantAgent: "a",
		},
		{
			name: "another agent's result never overwrites a final run",
			ingest: func(t *testing.T, svc *Service, a, other uuid.UUID) {
				mustResult(t, svc, a, result(id, "blog", agentpb.Status_STATUS_OK, t0))
				mustResult(t, svc, other, result(id, "evil", agentpb.Status_STATUS_FAILED, t0))
			},
			wantRows: 1, wantStatus: StatusOK, wantTrig: TriggerSchedule, wantAgent: "a", wantWarn: id,
		},
		{
			name: "another agent's result never completes a running run",
			ingest: func(t *testing.T, svc *Service, a, other uuid.UUID) {
				mustStarted(t, svc, a, started(id, "blog", t0))
				mustResult(t, svc, other, result(id, "evil", agentpb.Status_STATUS_FAILED, t0))
			},
			wantRows: 1, wantStatus: StatusRunning, wantTrig: TriggerSchedule, wantAgent: "a", wantWarn: id,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, db, logs := newService(t)
			a, other := addAgent(t, db), addAgent(t, db)
			tc.ingest(t, svc, a, other)
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM runs`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != tc.wantRows {
				t.Fatalf("%d rows, want %d", n, tc.wantRows)
			}
			if tc.wantRows > 0 {
				run, _, err := svc.Get(context.Background(), uuid.MustParse(id))
				if err != nil {
					t.Fatal(err)
				}
				wantAgent := map[string]uuid.UUID{"a": a, "other": other}[tc.wantAgent]
				if run.Status != tc.wantStatus || run.Trigger != tc.wantTrig || run.AgentID != wantAgent || run.Job != "blog" {
					t.Errorf("run = %s %s agent %s job %s, want %s %s agent %s job blog", run.Status, run.Trigger, run.AgentID, run.Job, tc.wantStatus, tc.wantTrig, wantAgent)
				}
			}
			logged := logs.String()
			if tc.wantWarn == "" {
				if logged != "" {
					t.Errorf("unexpected log:\n%s", logged)
				}
				return
			}
			if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, tc.wantWarn) || !strings.Contains(logged, "agent_id=") {
				t.Errorf("no warning naming %q and the agent:\n%s", tc.wantWarn, logged)
			}
		})
	}
}

func TestRunResultReportsNew(t *testing.T) {
	ctx := context.Background()
	svc, db, _ := newService(t)
	a, other := addAgent(t, db), addAgent(t, db)
	ids := map[string]string{}
	id := func(name string) string {
		if ids[name] == "" {
			ids[name] = uuid.NewString()
		}
		return ids[name]
	}
	failed := result(id("failed"), "blog", agentpb.Status_STATUS_FAILED, t0.Add(2*time.Hour))
	failed.Error = "dump: exit status 1"

	// Each step delivers msg as agent (a unless other is set) and checks
	// what RunResult reports; previous names the wanted Previous run, ""
	// for none.
	steps := []struct {
		name     string
		start    *agentpb.RunStarted
		msg      *agentpb.RunResult
		other    bool
		wantNew  bool
		previous string
	}{
		{name: "the job's first final run has no previous run",
			msg: result(id("first"), "blog", agentpb.Status_STATUS_OK, t0), wantNew: true},
		{name: "a duplicate is not new",
			msg: result(id("first"), "blog", agentpb.Status_STATUS_OK, t0)},
		{name: "another job's run is not a previous run",
			msg: result(id("wiki"), "wiki", agentpb.Status_STATUS_OK, t0.Add(time.Hour)), wantNew: true},
		{name: "a run that completes its running start is new",
			start: started(id("failed"), "blog", t0.Add(2*time.Hour)), msg: failed, wantNew: true, previous: "first"},
		{name: "the same result again is not new",
			msg: failed},
		{name: "a run reported late gets the newest final run that started before it",
			msg: result(id("late"), "blog", agentpb.Status_STATUS_PARTIAL, t0.Add(time.Hour)), wantNew: true, previous: "first"},
		{name: "a running run is never the previous run",
			start: started(id("running"), "blog", t0.Add(3*time.Hour)),
			msg:   result(id("next"), "blog", agentpb.Status_STATUS_OK, t0.Add(4*time.Hour)), wantNew: true, previous: "failed"},
		{name: "another agent's result for a known run id is not new",
			msg: result(id("next"), "blog", agentpb.Status_STATUS_FAILED, t0.Add(4*time.Hour)), other: true},
		{name: "a run id that is not a UUID is not new",
			msg: result("not-a-uuid", "blog", agentpb.Status_STATUS_FAILED, t0.Add(5*time.Hour))},
	}
	for _, st := range steps {
		agent := a
		if st.other {
			agent = other
		}
		if st.start != nil {
			mustStarted(t, svc, agent, st.start)
		}
		got, err := svc.RunResult(ctx, agent, st.msg)
		if err != nil {
			t.Fatalf("%s: RunResult = %v", st.name, err)
		}
		if got.New != st.wantNew {
			t.Fatalf("%s: New = %v, want %v", st.name, got.New, st.wantNew)
		}
		if !st.wantNew {
			if got.Run.ID != uuid.Nil || got.Previous != nil || got.Error != "" {
				t.Errorf("%s: a result that is not new reports %+v", st.name, got)
			}
			continue
		}
		stored, _, err := svc.Get(ctx, uuid.MustParse(st.msg.GetRunId()))
		if err != nil {
			t.Fatal(err)
		}
		assertRun(t, got.Run, stored)
		if got.Run.AgentID != a || got.Run.Status == StatusRunning {
			t.Errorf("%s: run = %+v, want a's final run", st.name, got.Run)
		}
		if got.Error != st.msg.GetError() {
			t.Errorf("%s: Error = %q, want %q", st.name, got.Error, st.msg.GetError())
		}
		switch {
		case st.previous == "" && got.Previous != nil:
			t.Errorf("%s: Previous = %s, want none", st.name, got.Previous.ID)
		case st.previous != "" && got.Previous == nil:
			t.Errorf("%s: no Previous, want %s", st.name, st.previous)
		case st.previous != "":
			want, _, err := svc.Get(ctx, uuid.MustParse(id(st.previous)))
			if err != nil {
				t.Fatal(err)
			}
			assertRun(t, *got.Previous, want)
		}
	}
}

func TestRunResultReportsSuperseded(t *testing.T) {
	ctx := context.Background()
	svc, db, _ := newService(t)
	a := addAgent(t, db)
	steps := []struct {
		name       string
		start      *agentpb.RunStarted
		missed     time.Time // when set, a missed run of blog is recorded at it first
		msg        *agentpb.RunResult
		superseded bool
	}{
		{name: "the newest run",
			msg: result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, t0.Add(2*time.Hour))},
		{name: "a run that started before a stored final run", superseded: true,
			msg: result(uuid.NewString(), "blog", agentpb.Status_STATUS_FAILED, t0.Add(time.Hour))},
		{name: "another job's newer run does not count",
			msg: result(uuid.NewString(), "wiki", agentpb.Status_STATUS_FAILED, t0)},
		{name: "a newer running run does not count",
			start: started(uuid.NewString(), "blog", t0.Add(5*time.Hour)),
			msg:   result(uuid.NewString(), "blog", agentpb.Status_STATUS_PARTIAL, t0.Add(4*time.Hour))},
		{name: "a skipped_busy run is not superseded by older runs",
			msg: result(uuid.NewString(), "blog", agentpb.Status_STATUS_SKIPPED_BUSY, t0.Add(7*time.Hour))},
		{name: "a newer skipped_busy run does not count: it overlapped this run",
			msg: result(uuid.NewString(), "blog", agentpb.Status_STATUS_FAILED, t0.Add(6*time.Hour))},
		{name: "a missed run of the same slot does not count",
			missed: t0.Add(8 * time.Hour),
			msg:    result(uuid.NewString(), "blog", agentpb.Status_STATUS_FAILED, t0.Add(8*time.Hour))},
		{name: "a newer missed run counts", superseded: true,
			msg: result(uuid.NewString(), "blog", agentpb.Status_STATUS_OK, t0.Add(7*time.Hour+30*time.Minute))},
	}
	for _, st := range steps {
		if !st.missed.IsZero() {
			recordMissed(t, db, a, "blog", st.missed)
		}
		if st.start != nil {
			mustStarted(t, svc, a, st.start)
		}
		got, err := svc.RunResult(ctx, a, st.msg)
		if err != nil {
			t.Fatalf("%s: RunResult = %v", st.name, err)
		}
		if !got.New || got.Superseded != st.superseded {
			t.Errorf("%s: New %v, Superseded %v, want new and superseded %v", st.name, got.New, got.Superseded, st.superseded)
		}
	}
}

// TestRunResultLookupFailures: once the result is stored, a failed read
// is logged and never fails the stream.
func TestRunResultLookupFailures(t *testing.T) {
	ctx := context.Background()
	t.Run("the stored run cannot be read: not new", func(t *testing.T) {
		svc, db, logs := newService(t)
		a := addAgent(t, db)
		// The trigger leaves a value the run's scan cannot read.
		if _, err := db.Exec(`CREATE TRIGGER garble AFTER INSERT ON runs BEGIN
			UPDATE runs SET received_at = 'not-a-time' WHERE id = NEW.id; END`); err != nil {
			t.Fatal(err)
		}
		id := uuid.NewString()
		got, err := svc.RunResult(ctx, a, result(id, "blog", agentpb.Status_STATUS_FAILED, t0))
		if err != nil {
			t.Fatalf("RunResult = %v, want nil so the result is acked", err)
		}
		if got.New || got.Run.ID != uuid.Nil {
			t.Errorf("reported %+v, want not new", got)
		}
		if n := countRows(t, db, id); n != 1 {
			t.Errorf("%d rows, want the result stored", n)
		}
		if l := logs.String(); !strings.Contains(l, "level=WARN") || !strings.Contains(l, id) {
			t.Errorf("no warning naming the run:\n%s", l)
		}
	})
	t.Run("the hub drains: the reads are cut, logged and not new", func(t *testing.T) {
		svc, db, logs := newService(t)
		drain, cut := context.WithCancel(context.Background())
		cut()
		svc.Drain = drain
		a := addAgent(t, db)
		id := uuid.NewString()
		got, err := svc.RunResult(ctx, a, result(id, "blog", agentpb.Status_STATUS_FAILED, t0))
		if err != nil {
			t.Fatalf("RunResult = %v, want nil so the result is acked", err)
		}
		if got.New {
			t.Errorf("reported %+v, want not new", got)
		}
		if n := countRows(t, db, id); n != 1 {
			t.Errorf("%d rows, want the result stored", n)
		}
		if l := logs.String(); !strings.Contains(l, "level=WARN") || !strings.Contains(l, id) {
			t.Errorf("no warning naming the run:\n%s", l)
		}
	})
	t.Run("the previous run cannot be read: new without it", func(t *testing.T) {
		svc, db, logs := newService(t)
		a := addAgent(t, db)
		if _, err := db.Exec(`INSERT INTO runs (id, agent_id, job, "trigger", status, started_at, received_at)
			VALUES ('bogus', ?, 'blog', 'schedule', 'ok', ?, ?)`, a.String(), t0.Add(-time.Hour).UnixMilli(), t0.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		id := uuid.NewString()
		got, err := svc.RunResult(ctx, a, result(id, "blog", agentpb.Status_STATUS_FAILED, t0))
		if err != nil {
			t.Fatalf("RunResult = %v, want nil so the result is acked", err)
		}
		if !got.New || got.Run.ID.String() != id || got.Previous != nil {
			t.Errorf("reported %+v, want the new run without a previous one", got)
		}
		if l := logs.String(); !strings.Contains(l, "level=WARN") || !strings.Contains(l, id) {
			t.Errorf("no warning naming the run:\n%s", l)
		}
	})
}

// recordMissed stores a missed run of job at slot, as the hub's monitor
// does. The id sorts before every other, so an id tie-break would rank it
// newest at an equal start.
func recordMissed(t *testing.T, db *sql.DB, agent uuid.UUID, job string, slot time.Time) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO runs (id, agent_id, job, "trigger", status, started_at, finished_at, received_at)
		VALUES ('00000000-0000-0000-0000-000000000000', ?, ?, 'schedule', 'missed', ?, ?, ?)`,
		agent.String(), job, slot.UnixMilli(), slot.UnixMilli(), slot.UnixMilli()); err != nil {
		t.Fatal(err)
	}
}
