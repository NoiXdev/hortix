package restores

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
)

// The fakes and the environment of the orchestrator tests.

// orchCatalog is the catalogue of the orchestrator tests: the jobs it
// knows, the target "s3-main" (unless gone) and whether a policy applies.
type orchCatalog struct {
	jobs       map[string]catalog.Job // "<agent>/<job>"
	noPolicy   bool
	targetGone bool // "s3-main" was deleted
}

func (c *orchCatalog) GetJob(_ context.Context, agentID uuid.UUID, job string) (catalog.Job, error) {
	if j, ok := c.jobs[agentID.String()+"/"+job]; ok {
		return j, nil
	}
	return catalog.Job{}, catalog.ErrNotFound
}

// AgentTargetSpec returns s3-main with an access key naming the agent, so a
// test sees whose login a message carries.
func (c *orchCatalog) AgentTargetSpec(_ context.Context, id string, agentID uuid.UUID) (*agentpb.TargetSpec, error) {
	if id != "s3-main" || c.targetGone {
		return nil, catalog.ErrNotFound
	}
	return &agentpb.TargetSpec{Id: id, Type: "s3", Name: "main", S3: &agentpb.S3Spec{AccessKey: "AK-" + agentID.String()}}, nil
}

func (c *orchCatalog) PolicyApplies(context.Context, catalog.Job) (bool, error) {
	return !c.noPolicy, nil
}

// errSendFailed is a push error that is neither offline nor a timeout: the
// transport failed the send.
var errSendFailed = errors.New("push to agent: transport is closing")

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
	unknown     string // an archive key the agent reported, whose manifest nobody knows
	planted     string // an archive key no run of the job reported
	main        *sealedTarget
	recipients  []age.Recipient // sealed to besides the hub key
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
	e.storeRun(t, archiveName("shop", 5), agentpb.Status_STATUS_OK, "") // reported, manifest unknown
	prefix := le.agent.String() + "/shop/"
	e.known, e.unknown = prefix+archiveName("shop", 2), prefix+archiveName("shop", 5)
	e.planted = prefix + archiveName("shop", 7)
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
	e.withSealedTarget(t)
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

// acks returns the restore ids of the pushed RestoreAcks.
func (e *orchEnv) acks() []string {
	var out []string
	for _, m := range e.push.sent() {
		if a := m.GetRestoreAck(); a != nil {
			out = append(out, a.GetRestoreId())
		}
	}
	return out
}
