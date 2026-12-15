package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
)

var execNow = time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)

const execAgent = "agent-1"

type startCall struct {
	runID, job string
	trigger    agentpb.Trigger
	at         time.Time
}

type execFixture struct {
	t       *testing.T
	eng     *dockerxfake.Engine
	targets map[string]*targetfake.Target
	ex      *Executor
	starts  []startCall
}

func appContainer() dockerx.Container {
	return dockerx.Container{
		ID: "a1", Name: "shop-app", Image: "shop/app:1", Running: true,
		ComposeProject: "shop", ComposeService: "app", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "bind", Source: "/srv/data", Destination: "/data"}},
		Labels: map[string]string{"hortix.job": "shop", "hortix.paths": "/data"},
	}
}

func dataTar() []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: "data/", Mode: 0o755})
	_ = tw.Close()
	return buf.Bytes()
}

func newExecFixture(t *testing.T, cs ...dockerx.Container) *execFixture {
	t.Helper()
	if len(cs) == 0 {
		cs = []dockerx.Container{appContainer()}
	}
	eng := dockerxfake.New(cs...)
	eng.ExecFunc = func(string, []string, []string, io.Reader, io.Writer) (dockerx.ExecResult, error) {
		return dockerx.ExecResult{}, nil
	}
	eng.CopyFromFunc = func(string, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(dataTar())), nil
	}
	fx := &execFixture{t: t, eng: eng, targets: map[string]*targetfake.Target{
		"a": targetfake.New("a"), "b": targetfake.New("b"),
	}}
	fx.ex = &Executor{
		Engine: eng, ScratchDir: t.TempDir(), AgentID: execAgent, AgentName: "host-1", Version: "1.2.3",
		Targets: func(spec *agentpb.TargetSpec) (target.Target, error) {
			if tg, ok := fx.targets[spec.GetId()]; ok {
				return tg, nil
			}
			return nil, fmt.Errorf("unsupported target %s", spec.GetId())
		},
		Now: func() time.Time { return execNow },
		OnStart: func(runID, job string, trigger agentpb.Trigger, at time.Time) {
			fx.starts = append(fx.starts, startCall{runID, job, trigger, at})
		},
	}
	return fx
}

func (fx *execFixture) job() discovery.Job {
	fx.t.Helper()
	jobs, err := discovery.Discover(context.Background(), fx.eng)
	if err != nil || len(jobs) != 1 {
		fx.t.Fatalf("discover: %v %v", jobs, err)
	}
	return jobs[0]
}

func recipient(t *testing.T) string {
	t.Helper()
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id.Recipient().String()
}

func x25519Recipient(t *testing.T) string {
	t.Helper()
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // X25519 is the default recipient kind and must keep working
	if err != nil {
		t.Fatal(err)
	}
	return id.Recipient().String()
}

func execPolicy(t *testing.T, targetIDs ...string) (*agentpb.PolicySpec, *agentpb.EffectivePolicy) {
	t.Helper()
	pol := &agentpb.PolicySpec{Id: "nightly", Schedule: "0 3 * * *", TargetIds: targetIDs, KeepLast: 1}
	p := &agentpb.EffectivePolicy{
		Recipients:      []string{recipient(t)},
		DefaultPolicyId: "nightly",
		Policies:        []*agentpb.PolicySpec{pol},
		Targets: []*agentpb.TargetSpec{
			{Id: "a", Type: "s3"}, {Id: "b", Type: "s3"}, {Id: "broken", Type: "s3"},
		},
	}
	return pol, p
}

func seedOld(tg *targetfake.Target, job string) string {
	at := execNow.Add(-72 * time.Hour)
	key := target.ArchiveKey(execAgent, job, archive.Name(job, at))
	tg.Seed(key, []byte("old"), at)
	return key
}

func TestExecutorStatusMapping(t *testing.T) {
	commented := x25519Recipient(t)
	tests := []struct {
		name         string
		targets      []string
		setup        func(fx *execFixture, p *agentpb.EffectivePolicy)
		want         agentpb.Status
		wantUploaded []bool
		wantTargetOK []bool // TargetOutcome.error empty
		wantErr      string // substring of RunResult.error; "" means empty
		wantWarning  string
		wantStarted  bool
		wantArchive  bool
		// wantRecipients is the manifest's recipient list; nil means the
		// policy's.
		wantRecipients []string
	}{
		{
			name: "all targets ok", targets: []string{"a", "b"},
			want: agentpb.Status_STATUS_OK, wantUploaded: []bool{true, true}, wantTargetOK: []bool{true, true},
			wantStarted: true, wantArchive: true,
		},
		{
			name: "one of two targets failed", targets: []string{"a", "b"},
			setup: func(fx *execFixture, _ *agentpb.EffectivePolicy) {
				fx.targets["b"].SetErr("put", errors.New("bucket gone"))
			},
			want: agentpb.Status_STATUS_PARTIAL, wantUploaded: []bool{true, false}, wantTargetOK: []bool{true, false},
			wantErr: "1 of 2 targets failed", wantStarted: true, wantArchive: true,
		},
		{
			name: "every target failed", targets: []string{"a", "b"},
			setup: func(fx *execFixture, _ *agentpb.EffectivePolicy) {
				fx.targets["a"].SetErr("put", errors.New("bucket gone"))
				fx.targets["b"].SetErr("put", errors.New("bucket gone"))
			},
			want: agentpb.Status_STATUS_FAILED, wantUploaded: []bool{false, false}, wantTargetOK: []bool{false, false},
			wantErr: "2 of 2 targets failed", wantStarted: true,
		},
		{
			name: "retention failed after upload is ok", targets: []string{"a", "b"},
			setup: func(fx *execFixture, _ *agentpb.EffectivePolicy) {
				fx.targets["b"].SetErr("list", errors.New("list denied"))
			},
			want: agentpb.Status_STATUS_OK, wantUploaded: []bool{true, true}, wantTargetOK: []bool{true, false},
			wantWarning: "list denied", wantStarted: true, wantArchive: true,
		},
		{
			name: "backup failed", targets: []string{"a", "b"},
			setup: func(fx *execFixture, _ *agentpb.EffectivePolicy) {
				fx.eng.CopyFromFunc = func(string, string) (io.ReadCloser, error) { return nil, errors.New("daemon gone") }
			},
			want: agentpb.Status_STATUS_FAILED, wantErr: "daemon gone", wantStarted: true,
		},
		{
			name: "x25519 recipient", targets: []string{"a"},
			setup: func(_ *execFixture, p *agentpb.EffectivePolicy) { p.Recipients = []string{x25519Recipient(t)} },
			want:  agentpb.Status_STATUS_OK, wantUploaded: []bool{true}, wantTargetOK: []bool{true},
			wantStarted: true, wantArchive: true,
		},
		{
			name: "comment line in recipients", targets: []string{"a"},
			setup: func(_ *execFixture, p *agentpb.EffectivePolicy) {
				p.Recipients = []string{"# the hub", commented, ""}
			},
			want: agentpb.Status_STATUS_OK, wantUploaded: []bool{true}, wantTargetOK: []bool{true},
			wantStarted: true, wantArchive: true, wantRecipients: []string{commented},
		},
		{
			name: "no recipients", targets: []string{"a"},
			setup: func(_ *execFixture, p *agentpb.EffectivePolicy) { p.Recipients = nil },
			want:  agentpb.Status_STATUS_FAILED, wantErr: "no encryption recipients", wantStarted: true,
		},
		{
			name: "invalid recipient", targets: []string{"a"},
			setup: func(_ *execFixture, p *agentpb.EffectivePolicy) { p.Recipients = []string{"age1nope"} },
			want:  agentpb.Status_STATUS_FAILED, wantErr: "parse recipients", wantStarted: true,
		},
		{
			name: "target not in policy", targets: []string{"a", "missing"},
			want: agentpb.Status_STATUS_FAILED, wantErr: "target missing is not in the effective policy", wantStarted: true,
		},
		{
			name: "target cannot be built", targets: []string{"broken"},
			want: agentpb.Status_STATUS_FAILED, wantErr: "create target broken: unsupported target broken", wantStarted: true,
		},
		{
			name: "no targets", targets: nil,
			want: agentpb.Status_STATUS_FAILED, wantErr: "policy nightly has no targets", wantStarted: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newExecFixture(t)
			pol, p := execPolicy(t, tt.targets...)
			if tt.setup != nil {
				tt.setup(fx, p)
			}
			r := fx.ex.Run(context.Background(), fx.job(), pol, p, agentpb.Trigger_TRIGGER_SCHEDULE)

			if r.GetStatus() != tt.want {
				t.Fatalf("status = %v, want %v (error %q)", r.GetStatus(), tt.want, r.GetError())
			}
			if u, err := uuid.Parse(r.GetRunId()); err != nil || u.Version() != 4 || u.String() != r.GetRunId() {
				t.Fatalf("run id %q is not a canonical UUIDv4", r.GetRunId())
			}
			if r.GetJob() != "shop" || r.GetTrigger() != agentpb.Trigger_TRIGGER_SCHEDULE {
				t.Fatalf("job/trigger = %q/%v", r.GetJob(), r.GetTrigger())
			}
			if !r.GetStartedAt().AsTime().Equal(execNow) || !r.GetFinishedAt().AsTime().Equal(execNow) {
				t.Fatalf("started/finished = %v/%v", r.GetStartedAt(), r.GetFinishedAt())
			}
			if tt.wantErr == "" && r.GetError() != "" || !strings.Contains(r.GetError(), tt.wantErr) {
				t.Fatalf("error = %q, want %q", r.GetError(), tt.wantErr)
			}
			var uploaded, targetOK []bool
			for i, to := range r.GetTargets() {
				if to.GetTargetId() != tt.targets[i] {
					t.Fatalf("target %d id = %q, want %q", i, to.GetTargetId(), tt.targets[i])
				}
				uploaded = append(uploaded, to.GetUploaded())
				targetOK = append(targetOK, to.GetError() == "")
			}
			if !slices.Equal(uploaded, tt.wantUploaded) || !slices.Equal(targetOK, tt.wantTargetOK) {
				t.Fatalf("targets uploaded=%v ok=%v, want %v %v (%v)", uploaded, targetOK, tt.wantUploaded, tt.wantTargetOK, r.GetTargets())
			}
			if tt.wantWarning != "" && !slices.ContainsFunc(r.GetWarnings(), func(w string) bool { return strings.Contains(w, tt.wantWarning) }) {
				t.Fatalf("warnings = %q, want one containing %q", r.GetWarnings(), tt.wantWarning)
			}
			if got := r.GetArchiveName() != "" && r.GetSizeBytes() > 0 && len(r.GetManifestJson()) > 0 && len(r.GetArchiveSha256()) == 64; got != tt.wantArchive {
				t.Fatalf("archive=%q size=%d manifest=%d bytes, want archive %v", r.GetArchiveName(), r.GetSizeBytes(), len(r.GetManifestJson()), tt.wantArchive)
			}
			if tt.wantArchive {
				if len(r.GetSteps()) == 0 || r.GetSteps()[0].GetName() == "" {
					t.Fatalf("steps = %v", r.GetSteps())
				}
				if !bytes.Contains(r.GetManifestJson(), []byte("shop")) {
					t.Fatalf("manifest json = %s", r.GetManifestJson())
				}
				want := tt.wantRecipients
				if want == nil {
					want = p.GetRecipients()
				}
				var m archive.Manifest
				if err := json.Unmarshal(r.GetManifestJson(), &m); err != nil || !slices.Equal(m.Recipients, want) {
					t.Fatalf("manifest recipients = %v (%v), want %v", m.Recipients, err, want)
				}
			}
			wantStarts := []startCall(nil)
			if tt.wantStarted {
				wantStarts = []startCall{{r.GetRunId(), "shop", agentpb.Trigger_TRIGGER_SCHEDULE, execNow}}
			}
			if !slices.Equal(fx.starts, wantStarts) {
				t.Fatalf("OnStart calls = %v, want %v", fx.starts, wantStarts)
			}
			// The lock is released: the next run is not busy.
			if l, err := backup.LockJob(fx.ex.ScratchDir, "shop"); err != nil {
				t.Fatalf("lock still held after Run: %v", err)
			} else {
				_ = l.Unlock()
			}
		})
	}
}

func TestBusyJobSkipped(t *testing.T) {
	tests := []struct {
		name    string
		trigger agentpb.Trigger
	}{
		{name: "scheduled", trigger: agentpb.Trigger_TRIGGER_SCHEDULE},
		{name: "manual", trigger: agentpb.Trigger_TRIGGER_MANUAL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newExecFixture(t)
			job := fx.job()
			fx.eng.Calls = nil
			lock, err := backup.LockJob(fx.ex.ScratchDir, "shop")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = lock.Unlock() }()
			pol, p := execPolicy(t, "a")

			r := fx.ex.Run(context.Background(), job, pol, p, tt.trigger)

			if r.GetStatus() != agentpb.Status_STATUS_SKIPPED_BUSY || r.GetTrigger() != tt.trigger || r.GetJob() != "shop" {
				t.Fatalf("result = %v, want SKIPPED_BUSY", r)
			}
			if !r.GetStartedAt().AsTime().Equal(execNow) || !r.GetFinishedAt().AsTime().Equal(execNow) {
				t.Fatalf("started/finished = %v/%v", r.GetStartedAt(), r.GetFinishedAt())
			}
			if _, err := uuid.Parse(r.GetRunId()); err != nil {
				t.Fatalf("run id %q: %v", r.GetRunId(), err)
			}
			if len(fx.starts) != 0 {
				t.Fatalf("OnStart called for a skipped run: %v", fx.starts)
			}
			if calls := fx.eng.CallLog(); len(calls) != 0 {
				t.Fatalf("engine used by a skipped run: %v", calls)
			}
			if keys := fx.targets["a"].Keys(); len(keys) != 0 {
				t.Fatalf("target written by a skipped run: %v", keys)
			}
		})
	}
}

func TestProblemsSkipRetention(t *testing.T) {
	problems := []discovery.Problem{{Container: "shop-app", Label: "hortix.volumes", Message: "volume x not mounted"}}
	tests := []struct {
		name        string
		problems    []discovery.Problem
		wantOldKept bool
	}{
		{name: "problems skip retention", problems: problems, wantOldKept: true},
		{name: "no problems apply retention", problems: nil, wantOldKept: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newExecFixture(t)
			old := seedOld(fx.targets["a"], "shop")
			job := fx.job()
			job.Problems = tt.problems
			pol, p := execPolicy(t, "a")

			r := fx.ex.Run(context.Background(), job, pol, p, agentpb.Trigger_TRIGGER_SCHEDULE)

			if r.GetStatus() != agentpb.Status_STATUS_OK {
				t.Fatalf("status = %v (%s)", r.GetStatus(), r.GetError())
			}
			if kept := slices.Contains(fx.targets["a"].Keys(), old); kept != tt.wantOldKept {
				t.Fatalf("old archive kept = %v, want %v (keys %v)", kept, tt.wantOldKept, fx.targets["a"].Keys())
			}
			wantDeleted := int32(1)
			if tt.wantOldKept {
				wantDeleted = 0
			}
			if got := r.GetTargets()[0].GetDeletedCount(); got != wantDeleted {
				t.Fatalf("deleted_count = %d, want %d", got, wantDeleted)
			}
			if len(r.GetProblems()) != len(tt.problems) {
				t.Fatalf("problems = %v, want %v", r.GetProblems(), tt.problems)
			}
			for i, pr := range r.GetProblems() {
				want := tt.problems[i]
				if pr.GetContainer() != want.Container || pr.GetLabel() != want.Label || pr.GetMessage() != want.Message {
					t.Fatalf("problem %d = %v, want %+v", i, pr, want)
				}
			}
		})
	}
}

func TestExecutorRemovesLocalArchive(t *testing.T) {
	tests := []struct {
		name   string
		failed []string // targets whose upload fails
		want   agentpb.Status
	}{
		{name: "all targets ok", want: agentpb.Status_STATUS_OK},
		{name: "one of two targets failed", failed: []string{"b"}, want: agentpb.Status_STATUS_PARTIAL},
		{name: "every target failed", failed: []string{"a", "b"}, want: agentpb.Status_STATUS_FAILED},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newExecFixture(t)
			for _, id := range tt.failed {
				fx.targets[id].SetErr("put", errors.New("bucket gone"))
			}
			pol, p := execPolicy(t, "a", "b")

			r := fx.ex.Run(context.Background(), fx.job(), pol, p, agentpb.Trigger_TRIGGER_SCHEDULE)

			if r.GetStatus() != tt.want {
				t.Fatalf("status = %v, want %v (%s)", r.GetStatus(), tt.want, r.GetError())
			}
			entries, err := os.ReadDir(fx.ex.ScratchDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if !strings.HasSuffix(e.Name(), ".lock") {
					t.Fatalf("scratch dir keeps %q after a %v run; want only lock files", e.Name(), tt.want)
				}
			}
		})
	}
}
