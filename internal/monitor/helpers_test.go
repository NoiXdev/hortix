package monitor

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/hub"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

// day is the test day; schedules fire at its hours (UTC).
var day = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

// at is the instant hh:mm on the test day.
func at(hh, mm int) time.Time {
	return day.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
}

// clock is a fake clock that is safe for concurrent use.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// fakeOnline is the registry: the agents with a live stream and since when.
type fakeOnline struct {
	mu    sync.Mutex
	since map[uuid.UUID]time.Time
}

func (o *fakeOnline) OnlineSince(id uuid.UUID) (time.Time, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	t, ok := o.since[id]
	return t, ok
}

func (o *fakeOnline) connect(id uuid.UUID, since time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.since[id] = since
}

func (o *fakeOnline) disconnect(id uuid.UUID) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.since, id)
}

// note is one call the recorder got: a JobOutcome (Status set) or an Emit
// (Dedupe set).
type note struct {
	Key    runs.JobKey
	Status runs.Status
	Event  notify.Event
	Dedupe string
}

// recorder is the notifier: it records every call; fail, while set, is
// returned by the next calls instead.
type recorder struct {
	mu    sync.Mutex
	notes []note
	fail  error
}

func (r *recorder) JobOutcome(_ context.Context, key runs.JobKey, st runs.Status, ev notify.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.notes = append(r.notes, note{Key: key, Status: st, Event: ev})
	return nil
}

func (r *recorder) Emit(_ context.Context, ev notify.Event, dedupe string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.notes = append(r.notes, note{Event: ev, Dedupe: dedupe})
	return nil
}

// take returns the calls since the last take.
func (r *recorder) take() []note {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.notes
	r.notes = nil
	return out
}

func (r *recorder) setFail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail = err
}

type fixture struct {
	t      *testing.T
	st     *store.Store
	db     *sql.DB
	clk    *clock
	cat    *catalog.Catalog
	enr    *enroll.Service
	runs   *runs.Service
	inv    *hub.Inventory
	online *fakeOnline
	rec    *recorder
	m      *Monitor
}

// newFixture returns a fixture whose clock and hub start are start.
func newFixture(t *testing.T, start time.Time) *fixture {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var key [32]byte
	key[0] = 6
	clk := &clock{t: start}
	f := &fixture{t: t, st: st, db: st.DB(), clk: clk, online: &fakeOnline{since: map[uuid.UUID]time.Time{}}, rec: &recorder{}}
	f.cat = catalog.New(f.db, secretbox.New(key), clk.Now)
	f.enr = enroll.New(f.db, clk.Now)
	f.runs = &runs.Service{DB: f.db, Now: clk.Now}
	f.inv = &hub.Inventory{DB: f.db, Now: clk.Now}
	f.restart()
	return f
}

// restart replaces the monitor with a new one started now, on the same
// database: a hub restart.
func (f *fixture) restart() {
	f.m = &Monitor{
		DB: f.db, Catalog: f.cat, Runs: f.runs, Enroll: f.enr, Online: f.online, Notify: f.rec,
		Now: f.clk.Now, Started: f.clk.Now(), Grace: func() time.Duration { return 30 * time.Minute }, Log: slog.New(slog.DiscardHandler),
	}
}

// agent enrolls an agent called name now, which reports jobs in UTC.
func (f *fixture) agent(name string, jobs ...string) uuid.UUID {
	f.t.Helper()
	id, err := f.enr.RegisterLocal(f.t.Context(), name)
	if err != nil {
		f.t.Fatal(err)
	}
	f.report(id, "UTC", jobs...)
	return id
}

// report stores an inventory of the agent with jobs, in zone.
func (f *fixture) report(id uuid.UUID, zone string, jobs ...string) {
	f.t.Helper()
	inv := &agentpb.Inventory{Timezone: zone}
	for _, j := range jobs {
		inv.Jobs = append(inv.Jobs, &agentpb.InventoryJob{Name: j})
	}
	if err := f.inv.Inventory(f.t.Context(), id, inv); err != nil {
		f.t.Fatal(err)
	}
}

// seen records a heartbeat of the agent at t.
func (f *fixture) seen(id uuid.UUID, t time.Time) {
	f.t.Helper()
	if err := f.inv.Seen(f.t.Context(), id, "", t); err != nil {
		f.t.Fatal(err)
	}
}

// policy creates a policy with the schedule and assigns it to the job.
func (f *fixture) policy(name, schedule string, agent uuid.UUID, jobs ...string) catalog.Policy {
	f.t.Helper()
	p, err := f.cat.CreatePolicy(f.t.Context(), catalog.Policy{Name: name, Schedule: schedule})
	if err != nil {
		f.t.Fatal(err)
	}
	for _, j := range jobs {
		if err := f.cat.AssignPolicy(f.t.Context(), agent, j, &p.ID); err != nil {
			f.t.Fatal(err)
		}
	}
	return p
}

// checkAt sets the clock to t and runs one check.
func (f *fixture) checkAt(t time.Time) {
	f.t.Helper()
	f.clk.set(t)
	if err := f.m.Check(f.t.Context()); err != nil {
		f.t.Fatalf("Check at %s: %v", t.Format("15:04:05"), err)
	}
}

// result reports a finished run of job that started at started.
func (f *fixture) result(agent uuid.UUID, job string, st agentpb.Status, started time.Time) {
	f.t.Helper()
	if _, err := f.runs.RunResult(f.t.Context(), agent, &agentpb.RunResult{
		RunId: uuid.NewString(), Job: job, Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, Status: st,
		StartedAt: timestamppb.New(started), FinishedAt: timestamppb.New(started.Add(time.Minute)),
	}); err != nil {
		f.t.Fatal(err)
	}
}

// missedRuns returns the missed runs of the job, newest first.
func (f *fixture) missedRuns(agent uuid.UUID, job string) []runs.Run {
	f.t.Helper()
	all, err := f.runs.List(f.t.Context(), runs.Filter{AgentID: &agent, Job: job, Limit: 500})
	if err != nil {
		f.t.Fatal(err)
	}
	var out []runs.Run
	for _, r := range all {
		if r.Status == runs.StatusMissed {
			out = append(out, r)
		}
	}
	return out
}

// watched returns the job's watch row: its expected slot, or false.
func (f *fixture) watched(agent uuid.UUID, job string) (time.Time, bool) {
	f.t.Helper()
	var ms int64
	err := f.db.QueryRow(`SELECT expected_at FROM job_watch WHERE agent_id = ? AND job = ?`, agent.String(), job).Scan(&ms)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return time.UnixMilli(ms).UTC(), true
}

// count returns the rows of a table.
func (f *fixture) count(table string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}
