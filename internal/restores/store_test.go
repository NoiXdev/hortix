package restores

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/store"
)

// t0 is the fixture's reference instant.
var t0 = time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)

// fakeClock is a settable clock.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

type storeEnv struct {
	st    *Store
	clock *fakeClock
	agent uuid.UUID // the target agent of new restores
}

func newStoreEnv(t *testing.T) *storeEnv {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clock := &fakeClock{now: t0}
	return &storeEnv{st: &Store{DB: db.DB(), Now: clock.Now}, clock: clock, agent: uuid.New()}
}

// create stores a planning restore of job "shop" for the env's agent and
// returns its id.
func (e *storeEnv) create(t *testing.T) uuid.UUID {
	t.Helper()
	return e.createFor(t, e.agent, "shop")
}

func (e *storeEnv) createFor(t *testing.T, agent uuid.UUID, job string) uuid.UUID {
	t.Helper()
	r := Restore{
		ID: uuid.New(), SourceAgentID: agent, Job: job, TargetID: "s3-main",
		ArchiveKey: agent.String() + "/" + job + "/" + job + "-20261210T020000Z.tar.zst.age", TargetAgentID: agent,
		Selection: Selection{All: true, IncludeGlobals: true}, State: StatePlanning, CreatedBy: "admin",
	}
	if err := e.st.Create(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func (e *storeEnv) get(t *testing.T, id uuid.UUID) Restore {
	t.Helper()
	r, err := e.st.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (e *storeEnv) plan(t *testing.T, id uuid.UUID) {
	t.Helper()
	if err := e.st.SetPlanned(context.Background(), e.agent, planned(id, "")); err != nil {
		t.Fatal(err)
	}
}

func (e *storeEnv) run(t *testing.T, id uuid.UUID) {
	t.Helper()
	e.plan(t, id)
	if err := e.st.MarkRunning(context.Background(), id); err != nil {
		t.Fatal(err)
	}
}

func planned(id uuid.UUID, errText string) *agentpb.RestorePlanned {
	return &agentpb.RestorePlanned{
		RestoreId: id.String(), ManifestJson: []byte(`{"job":"shop"}`),
		Lines: []string{"volume shop_data"}, Stop: []string{"shop-app"}, Unmapped: []string{"volume old"}, Error: errText,
	}
}

func progress(id uuid.UUID, stage, detail string, at time.Time) *agentpb.RestoreProgress {
	return &agentpb.RestoreProgress{RestoreId: id.String(), Stage: stage, Detail: detail, At: timestamppb.New(at)}
}

// safetyKey is a pre-restore archive key of the env's agent and job shop.
func (e *storeEnv) safetyKey() string {
	return e.agent.String() + "/shop/pre-restore/shop-20261210T030500Z.tar.zst.age"
}

func result(id uuid.UUID, ok bool, errText string) *agentpb.RestoreResult {
	return &agentpb.RestoreResult{
		RestoreId: id.String(), Ok: ok, Error: errText,
		SafetyArchiveKey: "a/shop/pre-restore/shop-20261210T030500Z.tar.zst.age", SafetyManifestJson: []byte(`{"safety":true}`),
		ContainersLeftStopped: !ok, StartedAt: timestamppb.New(t0.Add(time.Minute)), FinishedAt: timestamppb.New(t0.Add(3 * time.Minute)),
	}
}

func TestStoreLifecycle(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		check func(t *testing.T, e *storeEnv, id uuid.UUID)
	}{
		{"planning to planned", func(t *testing.T, e *storeEnv, id uuid.UUID) {
			e.clock.Set(t0.Add(time.Minute))
			e.plan(t, id)
			r := e.get(t, id)
			want := Plan{Lines: []string{"volume shop_data"}, Stop: []string{"shop-app"}, Unmapped: []string{"volume old"}}
			if r.State != StatePlanned || r.Plan == nil || !slices.Equal(r.Plan.Lines, want.Lines) ||
				!slices.Equal(r.Plan.Stop, want.Stop) || !slices.Equal(r.Plan.Unmapped, want.Unmapped) {
				t.Errorf("restore = %+v, want planned with %+v", r, want)
			}
			if string(r.ManifestJSON) != `{"job":"shop"}` || !r.UpdatedAt.Equal(t0.Add(time.Minute)) || !r.CreatedAt.Equal(t0) {
				t.Errorf("manifest %q, created %v, updated %v", r.ManifestJSON, r.CreatedAt, r.UpdatedAt)
			}
			if !r.Selection.All || !r.Selection.IncludeGlobals || r.CreatedBy != "admin" {
				t.Errorf("selection %+v, created by %q", r.Selection, r.CreatedBy)
			}
		}},
		{"planning to plan_failed", func(t *testing.T, e *storeEnv, id uuid.UUID) {
			if err := e.st.SetPlanned(ctx, e.agent, planned(id, "nothing to restore")); err != nil {
				t.Fatal(err)
			}
			if r := e.get(t, id); r.State != StatePlanFailed || r.Error != "nothing to restore" {
				t.Errorf("state %s error %q, want plan_failed with the agent's error", r.State, r.Error)
			}
			if err := e.st.MarkRunning(ctx, id); !errors.Is(err, ErrState) {
				t.Errorf("MarkRunning = %v, want ErrState", err)
			}
		}},
		{"planned to running is a compare-and-set", func(t *testing.T, e *storeEnv, id uuid.UUID) {
			if err := e.st.MarkRunning(ctx, id); !errors.Is(err, ErrState) {
				t.Errorf("MarkRunning while planning = %v, want ErrState", err)
			}
			e.plan(t, id)
			e.clock.Set(t0.Add(2 * time.Minute))
			if err := e.st.MarkRunning(ctx, id); err != nil {
				t.Fatalf("MarkRunning = %v", err)
			}
			if err := e.st.MarkRunning(ctx, id); !errors.Is(err, ErrState) {
				t.Errorf("second MarkRunning = %v, want ErrState", err)
			}
			r := e.get(t, id)
			if r.State != StateRunning || r.StartedAt == nil || !r.StartedAt.Equal(t0.Add(2*time.Minute)) {
				t.Errorf("restore = %+v, want running since the mark", r)
			}
			if err := e.st.MarkRunning(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
				t.Errorf("MarkRunning of an unknown id = %v, want ErrNotFound", err)
			}
		}},
		{"running reverts to planned", func(t *testing.T, e *storeEnv, id uuid.UUID) {
			e.run(t, id)
			if err := e.st.RevertToPlanned(ctx, id); err != nil {
				t.Fatal(err)
			}
			if r := e.get(t, id); r.State != StatePlanned || r.StartedAt != nil {
				t.Errorf("restore = %+v, want planned again", r)
			}
			if err := e.st.RevertToPlanned(ctx, id); !errors.Is(err, ErrState) {
				t.Errorf("RevertToPlanned of a planned restore = %v, want ErrState", err)
			}
		}},
		{"running to finished is New once", func(t *testing.T, e *storeEnv, id uuid.UUID) {
			e.run(t, id)
			res := result(id, true, "")
			res.SafetyArchiveKey = e.safetyKey()
			f, err := e.st.Finish(ctx, e.agent, res)
			if err != nil || !f.New || f.Restore.State != StateFinished {
				t.Fatalf("Finish = %+v, %v; want New finished", f, err)
			}
			r := f.Restore
			if r.SafetyArchiveKey != e.safetyKey() || string(r.SafetyManifestJSON) != `{"safety":true}` ||
				r.LeftStopped || r.FinishedAt == nil || !r.FinishedAt.Equal(t0.Add(3*time.Minute)) {
				t.Errorf("finished restore = %+v", r)
			}
			f, err = e.st.Finish(ctx, e.agent, result(id, false, "late duplicate"))
			if err != nil || f.New || f.Restore.State != StateFinished || f.Restore.Error != "" {
				t.Errorf("duplicate Finish = %+v, %v; want the stored finished row, not New", f, err)
			}
		}},
		{"running to failed", func(t *testing.T, e *storeEnv, id uuid.UUID) {
			e.run(t, id)
			f, err := e.st.Finish(ctx, e.agent, result(id, false, "restore volume shop_data: boom"))
			if err != nil || !f.New || f.Restore.State != StateFailed || f.Restore.Error != "restore volume shop_data: boom" || !f.Restore.LeftStopped {
				t.Errorf("Finish = %+v, %v; want New failed with containers left stopped", f, err)
			}
		}},
		{"a result before running changes nothing", func(t *testing.T, e *storeEnv, id uuid.UUID) {
			e.plan(t, id)
			if _, err := e.st.Finish(ctx, e.agent, result(id, true, "")); !errors.Is(err, ErrState) {
				t.Errorf("Finish of a planned restore = %v, want ErrState", err)
			}
			if r := e.get(t, id); r.State != StatePlanned {
				t.Errorf("state = %s, want planned", r.State)
			}
		}},
		{"progress is kept in order while running", func(t *testing.T, e *storeEnv, id uuid.UUID) {
			if err := e.st.AddProgress(ctx, e.agent, progress(id, "download", "", t0)); !errors.Is(err, ErrState) {
				t.Errorf("AddProgress while planning = %v, want ErrState", err)
			}
			e.run(t, id)
			stages := []Step{
				{Stage: "download", At: t0.Add(time.Minute)},
				{Stage: "verify", At: t0.Add(2 * time.Minute)},
				{Stage: "restore_entry", Detail: "volume shop_data", At: t0.Add(3 * time.Minute)},
			}
			for _, s := range stages {
				if err := e.st.AddProgress(ctx, e.agent, progress(id, s.Stage, s.Detail, s.At)); err != nil {
					t.Fatal(err)
				}
			}
			got := e.get(t, id).Steps
			if len(got) != len(stages) {
				t.Fatalf("steps = %+v, want %+v", got, stages)
			}
			for i := range stages {
				if got[i].Stage != stages[i].Stage || got[i].Detail != stages[i].Detail || !got[i].At.Equal(stages[i].At) {
					t.Errorf("step %d = %+v, want %+v", i, got[i], stages[i])
				}
			}
			if _, err := e.st.Finish(ctx, e.agent, result(id, true, "")); err != nil {
				t.Fatal(err)
			}
			if err := e.st.AddProgress(ctx, e.agent, progress(id, "start", "", t0)); !errors.Is(err, ErrState) {
				t.Errorf("AddProgress after the end = %v, want ErrState", err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newStoreEnv(t)
			tc.check(t, e, e.create(t))
		})
	}
}

func TestStoreForeignAgentIgnored(t *testing.T) {
	ctx := context.Background()
	e := newStoreEnv(t)
	foreign := uuid.New()
	planning, running := e.create(t), e.create(t)
	e.run(t, running)

	if err := e.st.SetPlanned(ctx, foreign, planned(planning, "")); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetPlanned from another agent = %v, want ErrNotFound", err)
	}
	if err := e.st.AddProgress(ctx, foreign, progress(running, "download", "", t0)); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddProgress from another agent = %v, want ErrNotFound", err)
	}
	if f, err := e.st.Finish(ctx, foreign, result(running, true, "")); !errors.Is(err, ErrNotFound) || f.New || f.Restore.ID != uuid.Nil {
		t.Errorf("Finish from another agent = %+v, %v; want ErrNotFound and no row", f, err)
	}
	if got, err := e.st.Interrupt(ctx, foreign, nil, t0.Add(time.Hour)); err != nil || len(got) != 0 {
		t.Errorf("Interrupt from another agent = %v, %v; want nothing", got, err)
	}
	if r := e.get(t, planning); r.State != StatePlanning || r.Plan != nil {
		t.Errorf("planning restore = %+v, want unchanged", r)
	}
	if r := e.get(t, running); r.State != StateRunning || len(r.Steps) != 0 {
		t.Errorf("running restore = %+v, want unchanged", r)
	}
	if err := e.st.SetPlanned(ctx, e.agent, &agentpb.RestorePlanned{RestoreId: "not-a-uuid"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetPlanned with a bad id = %v, want ErrNotFound", err)
	}
}

func TestPlanningExpires(t *testing.T) {
	ctx := context.Background()
	e := newStoreEnv(t)
	id := e.create(t)
	if active, err := e.st.Active(ctx, e.agent, "shop"); err != nil || !active {
		t.Fatalf("Active = %v, %v; want true while planning", active, err)
	}
	e.clock.Set(t0.Add(planningExpiry - time.Millisecond))
	if r := e.get(t, id); r.State != StatePlanning {
		t.Fatalf("state just before the expiry = %s, want planning", r.State)
	}
	e.clock.Set(t0.Add(planningExpiry))
	r := e.get(t, id)
	if r.State != StatePlanFailed || r.Error != "the host did not answer" {
		t.Errorf("expired restore = %s %q, want plan_failed: the host did not answer", r.State, r.Error)
	}
	if active, err := e.st.Active(ctx, e.agent, "shop"); err != nil || active {
		t.Errorf("Active = %v, %v; want false after the expiry", active, err)
	}
	if err := e.st.SetPlanned(ctx, e.agent, planned(id, "")); !errors.Is(err, ErrState) {
		t.Errorf("late SetPlanned = %v, want ErrState", err)
	}
	if got, err := e.st.Interrupt(ctx, e.agent, nil, e.clock.Now()); err != nil || len(got) != 0 {
		t.Errorf("Interrupt = %v, %v; an expired plan is not interrupted", got, err)
	}
	if r := e.get(t, id); r.State != StatePlanFailed {
		t.Errorf("state = %s, want plan_failed", r.State)
	}
}

// TestInterrupt: of the agent's unfinished restores, those it does not list
// and that were created (planning) or started (running) before it
// connected end: a running one is interrupted, a planning one plan_failed
// (a plan changes nothing). A restore planned or started on the new
// connection may be missing from the agent's report, which it took before
// that message arrived, so it is left alone.
func TestInterrupt(t *testing.T) {
	ctx := context.Background()
	e := newStoreEnv(t)
	planning, kept, lost, done, planned, lateStart, atConnect :=
		e.create(t), e.create(t), e.create(t), e.create(t), e.create(t), e.create(t), e.create(t)
	e.run(t, kept)
	e.run(t, lost)
	e.run(t, done)
	e.plan(t, planned)
	e.plan(t, lateStart)
	e.plan(t, atConnect)
	if _, err := e.st.Finish(ctx, e.agent, result(done, true, "")); err != nil {
		t.Fatal(err)
	}
	connectedAt := t0.Add(2 * time.Minute)
	e.clock.Set(connectedAt)
	if err := e.st.MarkRunning(ctx, atConnect); err != nil {
		t.Fatal(err)
	}
	e.clock.Set(t0.Add(3 * time.Minute))
	newPlan := e.create(t)
	if err := e.st.MarkRunning(ctx, lateStart); err != nil {
		t.Fatal(err)
	}
	e.clock.Set(t0.Add(5 * time.Minute))

	// done is listed although final: the listing leaves it untouched.
	got, err := e.st.Interrupt(ctx, e.agent, []string{kept.String(), done.String()}, connectedAt)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	for _, r := range got {
		ids = append(ids, r.ID)
		switch r.ID {
		case planning:
			if r.State != StatePlanFailed || r.Error != "the host disconnected while preparing the restore; nothing was changed" ||
				r.FinishedAt != nil || !r.UpdatedAt.Equal(t0.Add(5*time.Minute)) {
				t.Errorf("returned %+v, want plan_failed now with the disconnect error", r)
			}
		default:
			if r.State != StateInterrupted || r.Error != errInterrupted || r.FinishedAt == nil || !r.FinishedAt.Equal(t0.Add(5*time.Minute)) {
				t.Errorf("returned %+v, want interrupted now with the restart error", r)
			}
		}
	}
	slices.SortFunc(ids, compareUUID)
	want := []uuid.UUID{planning, lost}
	slices.SortFunc(want, compareUUID)
	if !slices.Equal(ids, want) {
		t.Errorf("interrupted %v, want %v", ids, want)
	}
	states := map[uuid.UUID]State{
		planning: StatePlanFailed, lost: StateInterrupted, kept: StateRunning, done: StateFinished, planned: StatePlanned,
		newPlan: StatePlanning, lateStart: StateRunning, atConnect: StateRunning,
	}
	for id, st := range states {
		if r := e.get(t, id); r.State != st {
			t.Errorf("%s is %s, want %s", id, r.State, st)
		}
	}
	if again, err := e.st.Interrupt(ctx, e.agent, []string{kept.String()}, connectedAt); err != nil || len(again) != 0 {
		t.Errorf("second Interrupt = %v, %v; want nothing new", again, err)
	}
}

func compareUUID(a, b uuid.UUID) int {
	switch as, bs := a.String(), b.String(); {
	case as < bs:
		return -1
	case as > bs:
		return 1
	}
	return 0
}
