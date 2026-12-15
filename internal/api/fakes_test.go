package api

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/restores"
	"github.com/noixdev/hortix/internal/runs"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeRegistry is a stream registry with settable online agents and push
// outcome.
type fakeRegistry struct {
	mu      sync.Mutex
	online  map[uuid.UUID]bool
	pushErr error
	pushed  []*agentpb.HubMessage
}

func (r *fakeRegistry) Online(id uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.online[id]
}

func (r *fakeRegistry) Push(_ uuid.UUID, m *agentpb.HubMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pushErr != nil {
		return r.pushErr
	}
	r.pushed = append(r.pushed, m)
	return nil
}

func (r *fakeRegistry) setOnline(id uuid.UUID, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.online[id] = on
}

func (r *fakeRegistry) setPushErr(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pushErr = err
}

func (r *fakeRegistry) lastPush() *agentpb.HubMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pushed) == 0 {
		return nil
	}
	return r.pushed[len(r.pushed)-1]
}

// fakePusher signals every push on its channel: an agent id, or "all".
type fakePusher struct{ calls chan string }

func (p *fakePusher) PushAgent(_ context.Context, id uuid.UUID) error {
	p.calls <- id.String()
	return nil
}

func (p *fakePusher) PushAll(context.Context) error {
	p.calls <- "all"
	return nil
}

// fakeKeyLog records the agents NameTaken and the names NameVacated ran for.
type fakeKeyLog struct {
	mu    sync.Mutex
	taken []uuid.UUID
	freed []string
}

func (k *fakeKeyLog) NameVacated(_ context.Context, name string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.freed = append(k.freed, name)
}

func (k *fakeKeyLog) vacated() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.freed...)
}

func (k *fakeKeyLog) NameTaken(_ context.Context, id uuid.UUID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.taken = append(k.taken, id)
}

func (k *fakeKeyLog) names() []uuid.UUID {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]uuid.UUID(nil), k.taken...)
}

// fakeHubKey reveals hubIdentity once, or never when it is not kept.
type fakeHubKey struct {
	mu      sync.Mutex
	shown   bool
	notKept bool
}

func (k *fakeHubKey) Recipients(context.Context) ([]string, error) {
	return []string{"age1hubrecipient", "age1extrarecipient"}, nil
}

func (k *fakeHubKey) RevealOnce(context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case k.notKept:
		return "", hubkey.ErrNotKept
	case k.shown:
		return "", hubkey.ErrAlreadyShown
	}
	k.shown = true
	return hubIdentity, nil
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// fakeSender is a notification sender whose error the test sets.
type fakeSender struct {
	mu    sync.Mutex
	err   error
	sends []notify.Message
}

func (s *fakeSender) Send(_ context.Context, _ catalog.Channel, _ notify.Secrets, msg notify.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sends = append(s.sends, msg)
	return s.err
}

func (s *fakeSender) setErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

func (s *fakeSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sends)
}

// fakeRestores is the restore service with stored rows and settable
// errors; it records what the API asked.
type fakeRestores struct {
	mu       sync.Mutex
	rows     map[uuid.UUID]restores.Restore
	listing  restores.Listing
	keyKept  bool
	planErr  error
	startErr error

	plans    []restores.PlanRequest
	starts   []string // "<id> <key>"
	filter   restores.ListFilter
	archived runs.JobKey
}

func newFakeRestores() *fakeRestores {
	return &fakeRestores{rows: map[uuid.UUID]restores.Restore{}, keyKept: true}
}

func (f *fakeRestores) Plan(_ context.Context, r restores.PlanRequest) (restores.Restore, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plans = append(f.plans, r)
	if f.planErr != nil {
		return restores.Restore{}, f.planErr
	}
	row := restores.Restore{
		ID: uuid.New(), SourceAgentID: r.SourceAgentID, Job: r.Job, TargetID: r.TargetID, ArchiveKey: r.ArchiveKey,
		TargetAgentID: r.TargetAgentID, Selection: r.Selection, State: restores.StatePlanning, CreatedBy: r.By, CreatedAt: t0,
	}
	f.rows[row.ID] = row
	return row, nil
}

func (f *fakeRestores) Start(_ context.Context, id uuid.UUID, key string) (restores.Restore, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, id.String()+" "+key)
	if f.startErr != nil {
		return restores.Restore{}, f.startErr
	}
	row, ok := f.rows[id]
	if !ok {
		return restores.Restore{}, restores.ErrNotFound
	}
	started := t0.Add(time.Minute)
	row.State, row.StartedAt = restores.StateRunning, &started
	f.rows[id] = row
	return row, nil
}

func (f *fakeRestores) HubKeyKept(context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keyKept
}

func (f *fakeRestores) Get(_ context.Context, id uuid.UUID) (restores.Restore, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok {
		return restores.Restore{}, restores.ErrNotFound
	}
	return row, nil
}

func (f *fakeRestores) List(_ context.Context, filter restores.ListFilter) ([]restores.Restore, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.filter = filter
	var out []restores.Restore
	for _, r := range f.rows {
		out = append(out, r)
	}
	return out, nil
}

func (f *fakeRestores) ListArchives(_ context.Context, key runs.JobKey) (restores.Listing, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.archived = key
	return f.listing, nil
}

// put stores a restore row.
func (f *fakeRestores) put(r restores.Restore) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows[r.ID] = r
}

func (f *fakeRestores) setErrs(plan, start error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.planErr, f.startErr = plan, start
}

func (f *fakeRestores) calls() (plans []restores.PlanRequest, starts []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.plans), slices.Clone(f.starts)
}
