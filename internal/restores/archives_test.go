package restores

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
)

// fakeCatalog lists targets and hands out their specs.
type fakeCatalog struct {
	targets []catalog.Target
	listErr error
}

func (c *fakeCatalog) ListTargets(context.Context) ([]catalog.Target, error) {
	return c.targets, c.listErr
}

func (c *fakeCatalog) TargetSpec(_ context.Context, id string) (*agentpb.TargetSpec, error) {
	for _, t := range c.targets {
		if t.ID == id {
			return &agentpb.TargetSpec{Id: id, Type: "s3"}, nil
		}
	}
	return nil, catalog.ErrNotFound
}

type listerEnv struct {
	*storeEnv
	lister  *Lister
	runs    *runs.Service
	targets map[string]*targetfake.Target
	key     runs.JobKey
}

func newListerEnv(t *testing.T) *listerEnv {
	t.Helper()
	se := newStoreEnv(t)
	if _, err := se.st.DB.Exec(`INSERT INTO agents (id, name, enrolled_at) VALUES (?, 'host-1', 1)`, se.agent.String()); err != nil {
		t.Fatal(err)
	}
	e := &listerEnv{
		storeEnv: se,
		runs:     &runs.Service{DB: se.st.DB, Now: se.clock.Now},
		targets:  map[string]*targetfake.Target{"t-a": targetfake.New("t-a"), "t-b": targetfake.New("t-b"), "t-c": targetfake.New("t-c")},
		key:      runs.JobKey{AgentID: se.agent, Job: "shop"},
	}
	cat := &fakeCatalog{targets: []catalog.Target{{ID: "t-b", Name: "beta"}, {ID: "t-a", Name: "alpha"}, {ID: "t-c", Name: "gamma"}}}
	e.lister = &Lister{
		Catalog: cat, Runs: e.runs, Store: se.st, Timeout: 30 * time.Second,
		Targets: func(spec *agentpb.TargetSpec) (target.Target, error) {
			if tg, ok := e.targets[spec.GetId()]; ok {
				return tg, nil
			}
			return nil, fmt.Errorf("no target %s", spec.GetId())
		},
	}
	return e
}

// archiveName is the name of the shop archive made at hh:00 on t0's day.
func archiveName(job string, hour int) string {
	return fmt.Sprintf("%s-20261210T%02d0000Z.tar.zst.age", job, hour)
}

func (e *listerEnv) seed(target, rel string, size int) string {
	key := e.agent.String() + "/" + rel
	e.targets[target].Seed(key, make([]byte, size), t0)
	return key
}

// storeRun stores a finished run that made archive name, with or without
// a manifest, uploaded to every target, and returns its id.
func (e *listerEnv) storeRun(t *testing.T, name string, st agentpb.Status, manifest string) string {
	t.Helper()
	return e.storeRunOn(t, name, st, manifest, "t-a", "t-b", "t-c", "s3-main")
}

// storeRunOn is storeRun with the upload reaching only targets, and the
// archive's digest "digest-<name>".
func (e *listerEnv) storeRunOn(t *testing.T, name string, st agentpb.Status, manifest string, targets ...string) string {
	t.Helper()
	id := uuid.NewString()
	var outcomes []*agentpb.TargetOutcome
	for _, tg := range targets {
		outcomes = append(outcomes, &agentpb.TargetOutcome{TargetId: tg, Uploaded: true})
	}
	_, err := e.runs.RunResult(context.Background(), e.agent, &agentpb.RunResult{
		RunId: id, Job: "shop", Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, Status: st,
		StartedAt: timestamppb.New(t0), FinishedAt: timestamppb.New(t0.Add(time.Minute)),
		ArchiveName: name, ManifestJson: []byte(manifest), ArchiveSha256: "digest-" + name, Targets: outcomes,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestListerMergesTargets(t *testing.T) {
	e := newListerEnv(t)
	e.targets["t-c"].SetErr("list", errors.New("connection refused"))
	old := e.seed("t-a", "shop/"+archiveName("shop", 1), 10)
	newA := e.seed("t-a", "shop/"+archiveName("shop", 2), 20)
	newB := e.seed("t-b", "shop/"+archiveName("shop", 2), 21)
	pre := e.seed("t-b", "shop/pre-restore/"+archiveName("shop", 3), 30)
	e.seed("t-a", "shop/"+archiveName("blog", 4), 1)                                 // a foreign job's file
	e.seed("t-a", "shop/notes.txt", 1)                                               // not an archive
	e.seed("t-a", "shop/nested/"+archiveName("shop", 5), 1)                          // nested elsewhere
	e.seed("t-b", "shop/pre-restore/"+archiveName("blog", 6), 1)                     // a foreign pre-restore
	e.seed("t-a", "shopping/"+archiveName("shopping", 7), 1)                         // another job's prefix
	e.targets["t-a"].Seed(uuid.NewString()+"/shop/"+archiveName("shop", 8), nil, t0) // another agent

	planted := e.seed("t-a", "shop/"+archiveName("shop", 0), 5)                                               // no run reported it
	runNew := e.storeRunOn(t, archiveName("shop", 2), agentpb.Status_STATUS_PARTIAL, `{"job":"shop"}`, "t-a") // not on t-b
	e.storeRunOn(t, archiveName("shop", 1), agentpb.Status_STATUS_OK, "", "t-a")                              // no manifest stored

	// The pre-restore archive is the safety backup of a finished restore.
	id := e.create(t)
	e.run(t, id)
	res := result(id, true, "")
	res.SafetyArchiveKey = pre
	if _, err := e.st.Finish(context.Background(), e.agent, res); err != nil {
		t.Fatal(err)
	}

	got, err := e.lister.List(context.Background(), e.key)
	if err != nil {
		t.Fatal(err)
	}
	want := []Archive{
		{Key: pre, TargetID: "t-b", TargetName: "beta", Name: archiveName("shop", 3), Kind: KindPreRestore,
			SizeBytes: 30, HasManifest: true, Verified: true},
		{Key: newA, TargetID: "t-a", TargetName: "alpha", Name: archiveName("shop", 2), Kind: KindBackup,
			SizeBytes: 20, RunID: runNew, HasManifest: true, Verified: true},
		{Key: newB, TargetID: "t-b", TargetName: "beta", Name: archiveName("shop", 2), Kind: KindBackup,
			SizeBytes: 21, RunID: runNew, HasManifest: true},
		{Key: old, TargetID: "t-a", TargetName: "alpha", Name: archiveName("shop", 1), Kind: KindBackup, SizeBytes: 10, Verified: true},
		{Key: planted, TargetID: "t-a", TargetName: "alpha", Name: archiveName("shop", 0), Kind: KindBackup, SizeBytes: 5},
	}
	for i, h := range []int{3, 2, 2, 1, 0} {
		want[i].CreatedAt = time.Date(2026, 12, 10, h, 0, 0, 0, time.UTC)
	}
	if len(got.Archives) != len(want) {
		t.Fatalf("archives = %+v\nwant %+v", got.Archives, want)
	}
	for i := range want {
		if got.Archives[i] != want[i] {
			t.Errorf("archive %d = %+v\nwant %+v", i, got.Archives[i], want[i])
		}
	}
	if len(got.TargetErrors) != 1 || got.TargetErrors[0].TargetID != "t-c" || got.TargetErrors[0].TargetName != "gamma" ||
		!strings.Contains(got.TargetErrors[0].Error, "connection refused") {
		t.Errorf("target errors = %+v, want gamma's list failure", got.TargetErrors)
	}
	for _, name := range []string{"t-a", "t-b", "t-c"} {
		if calls := e.targets[name].Calls(); len(calls) != 1 || calls[0] != "list "+e.agent.String()+"/shop/" {
			t.Errorf("%s calls = %v, want one list of the job's prefix", name, calls)
		}
	}
}

func TestListerTargetFailures(t *testing.T) {
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	tests := []struct {
		name    string
		target  func(*agentpb.TargetSpec) (target.Target, error)
		timeout time.Duration
		want    string
	}{
		{"unbuildable target", func(*agentpb.TargetSpec) (target.Target, error) {
			return nil, errors.New("type is not supported")
		}, time.Minute, "open target: type is not supported"},
		{"listing that times out", func(*agentpb.TargetSpec) (target.Target, error) {
			return &blockingTarget{Target: targetfake.New("t-a")}, nil
		}, time.Nanosecond, "list archives: context deadline exceeded"},
		{"target that ignores its context", func(*agentpb.TargetSpec) (target.Target, error) {
			return &blockingTarget{Target: targetfake.New("t-a"), stuck: stuck}, nil
		}, time.Nanosecond, "list archives: context deadline exceeded"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newListerEnv(t)
			e.lister.Catalog = &fakeCatalog{targets: []catalog.Target{{ID: "t-a", Name: "alpha"}}}
			e.lister.Targets, e.lister.Timeout = tc.target, tc.timeout
			got, err := e.lister.List(context.Background(), e.key)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Archives) != 0 || len(got.TargetErrors) != 1 || got.TargetErrors[0] != (TargetError{TargetID: "t-a", TargetName: "alpha", Error: tc.want}) {
				t.Errorf("listing = %+v, want alpha failing with %q", got, tc.want)
			}
		})
	}
}

func TestListerCatalogFailure(t *testing.T) {
	e := newListerEnv(t)
	e.lister.Catalog = &fakeCatalog{listErr: errors.New("db gone")}
	if _, err := e.lister.List(context.Background(), e.key); err == nil || !strings.Contains(err.Error(), "db gone") {
		t.Errorf("List with an unreadable catalogue = %v, want the error", err)
	}
}

// blockingTarget's List waits for its context, or, with stuck set, until
// stuck is closed.
type blockingTarget struct {
	*targetfake.Target
	stuck chan struct{}
}

func (b *blockingTarget) List(ctx context.Context, _ string) ([]target.ObjectInfo, error) {
	if b.stuck != nil {
		<-b.stuck
		return nil, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestManifestFor(t *testing.T) {
	ctx := context.Background()
	e := newListerEnv(t)
	e.storeRun(t, archiveName("shop", 2), agentpb.Status_STATUS_OK, `{"run":true}`)
	e.storeRun(t, archiveName("shop", 1), agentpb.Status_STATUS_OK, "")
	e.storeRun(t, archiveName("shop", 4), agentpb.Status_STATUS_FAILED, `{"failed":true}`)
	id := e.create(t)
	e.run(t, id)
	safety := e.agent.String() + "/shop/pre-restore/" + archiveName("shop", 3)
	res := result(id, true, "")
	res.SafetyArchiveKey = safety
	if _, err := e.st.Finish(ctx, e.agent, res); err != nil {
		t.Fatal(err)
	}
	prefix := e.agent.String() + "/shop/"
	tests := []struct {
		name    string
		key     string
		want    string
		wantErr error
	}{
		{"backup from the run history", prefix + archiveName("shop", 2), `{"run":true}`, nil},
		{"pre-restore from its restore", safety, `{"safety":true}`, nil},
		{"run without a manifest", prefix + archiveName("shop", 1), "", ErrNoManifest},
		{"failed run", prefix + archiveName("shop", 4), "", ErrNoManifest},
		{"unknown archive", prefix + archiveName("shop", 9), "", ErrNoManifest},
		{"another job's key", e.agent.String() + "/blog/" + archiveName("shop", 2), "", ErrNoManifest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.lister.ManifestFor(ctx, e.key, tc.key)
			if !errors.Is(err, tc.wantErr) || string(got) != tc.want {
				t.Errorf("ManifestFor = %q, %v; want %q, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
