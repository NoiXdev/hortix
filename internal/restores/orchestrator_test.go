package restores

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/delivery"
	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
)

// orchCatalog is the catalogue of the orchestrator tests: the jobs it
// knows, the target "s3-main" and whether a policy applies.
type orchCatalog struct {
	jobs     map[string]catalog.Job // "<agent>/<job>"
	noPolicy bool
}

func (c *orchCatalog) GetJob(_ context.Context, agentID uuid.UUID, job string) (catalog.Job, error) {
	if j, ok := c.jobs[agentID.String()+"/"+job]; ok {
		return j, nil
	}
	return catalog.Job{}, catalog.ErrNotFound
}

func (c *orchCatalog) TargetSpec(_ context.Context, id string) (*agentpb.TargetSpec, error) {
	if id != "s3-main" {
		return nil, catalog.ErrNotFound
	}
	return &agentpb.TargetSpec{Id: id, Type: "s3", Name: "main"}, nil
}

func (c *orchCatalog) PolicyApplies(context.Context, catalog.Job) (bool, error) {
	return !c.noPolicy, nil
}

// fakePush records every push and answers with err.
type fakePush struct {
	mu   sync.Mutex
	msgs []*agentpb.HubMessage
	err  error
}

func (p *fakePush) push(_ uuid.UUID, m *agentpb.HubMessage) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.msgs = append(p.msgs, m)
	return p.err
}

func (p *fakePush) sent() []*agentpb.HubMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*agentpb.HubMessage(nil), p.msgs...)
}

// fakeNotify records the emitted events with their dedupe keys.
type fakeNotify struct {
	mu   sync.Mutex
	evs  []notify.Event
	keys []string
}

func (n *fakeNotify) Emit(_ context.Context, ev notify.Event, key string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.evs, n.keys = append(n.evs, ev), append(n.keys, key)
	return nil
}

type orchEnv struct {
	*listerEnv
	o           *Orchestrator
	cat         *orchCatalog
	push        *fakePush
	notify      *fakeNotify
	online      bool
	running     bool
	hubKey      *age.X25519Identity // nil: the hub does not keep its key
	logs        *bytes.Buffer
	connectedAt time.Time
	known       string // an archive key whose manifest the run history knows
	unknown     string // an archive key whose manifest nobody knows
}

func newOrchEnv(t *testing.T) *orchEnv {
	t.Helper()
	le := newListerEnv(t)
	e := &orchEnv{
		listerEnv: le, push: &fakePush{}, notify: &fakeNotify{}, online: true, logs: &bytes.Buffer{},
		cat: &orchCatalog{jobs: map[string]catalog.Job{
			le.agent.String() + "/shop": {AgentID: le.agent, Name: "shop", Present: true},
		}},
	}
	e.storeRun(t, archiveName("shop", 2), agentpb.Status_STATUS_OK, `{"job":"shop"}`)
	prefix := le.agent.String() + "/shop/"
	e.known, e.unknown = prefix+archiveName("shop", 2), prefix+archiveName("shop", 5)
	e.o = &Orchestrator{
		Store: le.st, Lister: le.lister, Catalog: e.cat, Push: e.push.push,
		Online:  func(uuid.UUID) bool { return e.online },
		Running: func(context.Context, runs.JobKey) (bool, error) { return e.running, nil },
		HubKey: func(context.Context) (age.Identity, error) {
			if e.hubKey == nil {
				return nil, hubkey.ErrNotKept
			}
			return e.hubKey, nil
		},
		ConnectedAt: func(context.Context, uuid.UUID) (time.Time, bool) { return e.connectedAt, !e.connectedAt.IsZero() },
		Notify:      e.notify,
		Now:         le.clock.Now,
		Log:         slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	return e
}

func (e *orchEnv) request(archiveKey, key string) PlanRequest {
	return PlanRequest{
		SourceAgentID: e.agent, Job: "shop", ArchiveKey: archiveKey, TargetID: "s3-main", TargetAgentID: e.agent,
		Selection: Selection{All: true, IncludeGlobals: true}, Key: key, By: "admin",
	}
}

// planned plans a restore of the known archive and answers it as the
// agent would.
func (e *orchEnv) planned(t *testing.T) Restore {
	t.Helper()
	ctx := context.Background()
	r, err := e.o.Plan(ctx, e.request(e.known, ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.Planned(ctx, e.agent, planned(r.ID, "")); err != nil {
		t.Fatal(err)
	}
	return e.get(t, r.ID)
}

// started plans and starts a restore with the hub key.
func (e *orchEnv) started(t *testing.T) Restore {
	t.Helper()
	if e.hubKey == nil {
		e.hubKey = newIdentity(t)
	}
	r := e.planned(t)
	got, err := e.o.Start(context.Background(), r.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func newIdentity(t *testing.T) *age.X25519Identity {
	t.Helper()
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // the hub key is X25519 (spec 6.3)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// lastPlan returns the last pushed RestorePlan.
func (e *orchEnv) lastPlan(t *testing.T) *agentpb.RestorePlan {
	t.Helper()
	msgs := e.push.sent()
	for i := len(msgs) - 1; i >= 0; i-- {
		if p := msgs[i].GetRestorePlan(); p != nil {
			return p
		}
	}
	t.Fatal("no RestorePlan pushed")
	return nil
}

func (e *orchEnv) runs() []*agentpb.RestoreRun {
	var out []*agentpb.RestoreRun
	for _, m := range e.push.sent() {
		if r := m.GetRestoreRun(); r != nil {
			out = append(out, r)
		}
	}
	return out
}

func TestPlanPushesRestorePlan(t *testing.T) {
	e := newOrchEnv(t)
	e.hubKey = newIdentity(t) // kept, but a known manifest needs no identity
	r, err := e.o.Plan(context.Background(), e.request(e.known, ""))
	if err != nil {
		t.Fatal(err)
	}
	if r.State != StatePlanning || r.CreatedBy != "admin" || string(r.ManifestJSON) != `{"job":"shop"}` || r.TargetAgentID != e.agent {
		t.Errorf("row = %+v, want planning with the known manifest", r)
	}
	p := e.lastPlan(t)
	src := p.GetSource()
	if p.GetRestoreId() != r.ID.String() || p.GetJob() != "shop" || src.GetArchiveKey() != e.known ||
		src.GetTarget().GetId() != "s3-main" || string(src.GetManifestJson()) != `{"job":"shop"}` {
		t.Errorf("RestorePlan = %v", p)
	}
	if !p.GetSelection().GetAll() || !p.GetSelection().GetIncludeGlobals() {
		t.Errorf("selection = %v, want all with globals", p.GetSelection())
	}
	if len(p.GetIdentity()) != 0 {
		t.Error("RestorePlan carries an identity although the manifest is known")
	}
}

func TestPlanNeedsKeyWhenManifestUnknown(t *testing.T) {
	uploaded := newIdentity(t)
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		hubKept bool
		key     string
		want    func(hub *age.X25519Identity) string // the pushed identity
		wantErr error
	}{
		{"hub key not kept and no key", false, "", nil, ErrKeyRequired},
		{"uploaded key", false, "\n  " + uploaded.String() + "\n", func(*age.X25519Identity) string { return uploaded.String() }, nil},
		{"uploaded key file with a comment", false, "# created: today\n" + uploaded.String() + "\n",
			func(*age.X25519Identity) string { return "# created: today\n" + uploaded.String() }, nil},
		{"hub key kept", true, "", func(hub *age.X25519Identity) string { return hub.String() }, nil},
		{"uploaded key wins over the hub key", true, uploaded.String(), func(*age.X25519Identity) string { return uploaded.String() }, nil},
		{"post-quantum key file with CRLF line ends", false, "# created: today\r\n" + hybrid.String() + "\r\n",
			func(*age.X25519Identity) string { return "# created: today\n" + hybrid.String() }, nil},
		{"unreadable key", true, "AGE-SECRET-KEY-1NOPE", nil, ErrBadKey},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			if tc.hubKept {
				e.hubKey = newIdentity(t)
			}
			r, err := e.o.Plan(context.Background(), e.request(e.unknown, tc.key))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Plan = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				if len(e.push.sent()) != 0 {
					t.Error("pushed a RestorePlan for a refused request")
				}
				if active, _ := e.st.Active(context.Background(), e.agent, "shop"); active {
					t.Error("a refused request left an active restore")
				}
				return
			}
			p := e.lastPlan(t)
			if got := string(p.GetIdentity()); got != tc.want(e.hubKey) {
				t.Errorf("identity = %q, want %q", got, tc.want(e.hubKey))
			}
			if len(p.GetSource().GetManifestJson()) != 0 || len(r.ManifestJSON) != 0 {
				t.Error("a manifest was sent or stored for an unknown archive")
			}
		})
	}
}

func TestPlanChecks(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T, e *orchEnv, r *PlanRequest)
		wantErr   error
		wantField string
	}{
		{"target agent without the job", func(_ *testing.T, _ *orchEnv, r *PlanRequest) { r.TargetAgentID = uuid.New() }, nil, "target_agent"},
		{"revoked target agent", func(_ *testing.T, e *orchEnv, _ *PlanRequest) {
			e.cat.jobs[e.agent.String()+"/shop"] = catalog.Job{AgentID: e.agent, Name: "shop", Present: true, AgentRevoked: true}
		}, nil, "target_agent"},
		{"job gone from the target agent", func(_ *testing.T, e *orchEnv, _ *PlanRequest) {
			e.cat.jobs[e.agent.String()+"/shop"] = catalog.Job{AgentID: e.agent, Name: "shop"}
		}, nil, "target_agent"},
		{"archive of another job", func(_ *testing.T, e *orchEnv, r *PlanRequest) {
			r.ArchiveKey = e.agent.String() + "/blog/" + archiveName("blog", 2)
		}, nil, "archive_key"},
		{"unknown target", func(_ *testing.T, _ *orchEnv, r *PlanRequest) { r.TargetID = "nope" }, nil, "target_id"},
		{"agent offline", func(_ *testing.T, e *orchEnv, _ *PlanRequest) { e.online = false }, ErrAgentOffline, ""},
		{"restore already active", func(t *testing.T, e *orchEnv, _ *PlanRequest) { e.create(t) }, ErrBusy, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			req := e.request(e.known, "")
			tc.setup(t, e, &req)
			_, err := e.o.Plan(context.Background(), req)
			if tc.wantField != "" {
				var inv *InvalidError
				if !errors.As(err, &inv) || inv.Field != tc.wantField {
					t.Fatalf("Plan = %v, want an InvalidError on %s", err, tc.wantField)
				}
			} else if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Plan = %v, want %v", err, tc.wantErr)
			}
			if len(e.push.sent()) != 0 {
				t.Error("pushed a RestorePlan for a refused request")
			}
		})
	}
}

// TestPlanPushFails: a plan that never reached the agent ends plan_failed
// "agent offline"; one whose delivery is unknown stays planning.
func TestPlanPushFails(t *testing.T) {
	tests := []struct {
		name      string
		pushErr   error
		wantErr   error
		wantState State
	}{
		{"offline", delivery.ErrAgentOffline, ErrAgentOffline, StatePlanFailed},
		{"timeout", delivery.ErrPushTimeout, nil, StatePlanning},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			e.push.err = tc.pushErr
			_, err := e.o.Plan(context.Background(), e.request(e.known, ""))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Plan = %v, want %v", err, tc.wantErr)
			}
			r := e.get(t, uuid.MustParse(e.lastPlan(t).GetRestoreId()))
			if r.State != tc.wantState {
				t.Errorf("state = %s, want %s", r.State, tc.wantState)
			}
			if tc.wantState == StatePlanFailed && r.Error != "agent offline" {
				t.Errorf("error = %q, want agent offline", r.Error)
			}
		})
	}
}

// TestIdentityNeverStored: an uploaded key reaches the agent but no column
// of the restore's row and no log line.
func TestIdentityNeverStored(t *testing.T) {
	ctx := context.Background()
	e := newOrchEnv(t)
	key := newIdentity(t).String()
	r, err := e.o.Plan(ctx, e.request(e.unknown, key))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.Planned(ctx, e.agent, planned(r.ID, "")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.o.Start(ctx, r.ID, key); err != nil {
		t.Fatal(err)
	}
	if _, err := e.o.Start(ctx, r.ID, key); !errors.Is(err, ErrNotReady) || strings.Contains(err.Error(), key) {
		t.Fatalf("second Start = %v, want ErrNotReady without the key", err)
	}
	if _, err := e.o.Plan(ctx, e.request(e.unknown, key+"x")); !errors.Is(err, ErrBadKey) || strings.Contains(err.Error(), "AGE-SECRET") {
		t.Fatalf("Plan with a bad key = %v, want ErrBadKey without the key", err)
	}
	if runs := e.runs(); len(runs) != 1 || string(runs[0].GetIdentity()) != key || string(e.lastPlan(t).GetIdentity()) != key {
		t.Fatal("the uploaded key did not reach the agent")
	}

	rows, err := e.st.DB.Query(`SELECT * FROM restores`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	secret := strings.TrimPrefix(key, "AGE-SECRET-KEY-")
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for i, v := range vals {
			var s string
			switch v := v.(type) {
			case string:
				s = v
			case []byte:
				s = string(v)
			}
			if strings.Contains(strings.ToUpper(s), secret) {
				t.Errorf("column %s holds the key", cols[i])
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if e.logs.Len() == 0 {
		t.Fatal("nothing was logged; the log check proves nothing")
	}
	if strings.Contains(strings.ToUpper(e.logs.String()), secret) {
		t.Errorf("a log line holds the key:\n%s", e.logs)
	}
}

func TestHubKeyKept(t *testing.T) {
	e := newOrchEnv(t)
	if e.o.HubKeyKept(context.Background()) {
		t.Error("HubKeyKept = true without a kept key")
	}
	e.hubKey = newIdentity(t)
	if !e.o.HubKeyKept(context.Background()) {
		t.Error("HubKeyKept = false with a kept key")
	}
}
