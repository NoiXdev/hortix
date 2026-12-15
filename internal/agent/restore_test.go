package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/restore"
	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
)

const restoreJob = "app"

var restoreArchiveKey = target.ArchiveKey(execAgent, restoreJob, archive.Name(restoreJob, execNow.Add(-time.Hour)))

func webContainer() dockerx.Container {
	return dockerx.Container{
		ID: "w1", Name: "app-web", Image: "app/web:1", Running: true,
		ComposeProject: "app", ComposeService: "web", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "bind", Source: "/srv/data", Destination: "/data"}},
		Labels: map[string]string{"hortix.job": restoreJob, "hortix.paths": "/data"},
	}
}

func dataEntry() archive.Entry {
	return archive.Entry{Kind: archive.KindPath, Service: "web", Name: "/data", Path: archive.PathPath("web", "/data")}
}

func cacheEntry() archive.Entry {
	return archive.Entry{Kind: archive.KindVolume, Service: "cache", Name: "redis", Path: archive.VolumePath("cache", "redis"), MountDestination: "/redis"}
}

type restoreFixture struct {
	t       *testing.T
	eng     *dockerxfake.Engine
	key     *age.HybridIdentity
	store   *targetfake.Target
	scratch string
	policy  *agentpb.EffectivePolicy
	h       *RestoreHandler
	logs    bytes.Buffer
	m       archive.Manifest
}

// newRestoreFixture writes an archive of job with entries to the fake
// target and wires a handler with a policy whose default sends backups there.
func newRestoreFixture(t *testing.T, job string, entries ...archive.Entry) *restoreFixture {
	t.Helper()
	if len(entries) == 0 {
		entries = []archive.Entry{dataEntry()}
	}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	eng := dockerxfake.New(webContainer())
	eng.CopyFromFunc = func(string, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(dataTar())), nil
	}
	eng.RunHelperFunc = func(h dockerx.HelperSpec) (dockerx.ExecResult, error) {
		_, _ = io.Copy(io.Discard, h.Stdin)
		return dockerx.ExecResult{}, nil
	}
	fx := &restoreFixture{t: t, eng: eng, key: key, store: targetfake.New("store"), scratch: t.TempDir()}
	fx.m = fx.writeArchive(job, entries)
	fx.policy = &agentpb.EffectivePolicy{
		Recipients:      []string{key.Recipient().String()},
		DefaultPolicyId: "nightly",
		Policies:        []*agentpb.PolicySpec{{Id: "nightly", Schedule: "0 3 * * *", TargetIds: []string{"store"}, KeepLast: 1}},
		Targets:         []*agentpb.TargetSpec{{Id: "store", Type: "s3"}},
	}
	fx.h = &RestoreHandler{
		Engine: eng, ScratchDir: fx.scratch, AgentID: execAgent, HelperImage: "noixdev/hortix:test",
		Targets: func(spec *agentpb.TargetSpec) (target.Target, error) {
			if spec.GetId() == "store" {
				return fx.store, nil
			}
			return nil, fmt.Errorf("unsupported target %s", spec.GetId())
		},
		Discover: func(ctx context.Context) ([]discovery.Job, error) { return discovery.Discover(ctx, eng) },
		Policy:   func() *agentpb.EffectivePolicy { return fx.policy },
		Now:      func() time.Time { return execNow },
		Log:      slog.New(slog.NewTextHandler(&fx.logs, nil)),
	}
	t.Cleanup(func() {
		if strings.Contains(fx.logs.String(), fx.key.String()) {
			t.Errorf("identity logged: %s", fx.logs.String())
		}
	})
	return fx
}

func (fx *restoreFixture) writeArchive(job string, entries []archive.Entry) archive.Manifest {
	t := fx.t
	t.Helper()
	var buf bytes.Buffer
	w, err := archive.NewWriter(&buf, []age.Recipient{fx.key.Recipient()})
	if err != nil {
		t.Fatal(err)
	}
	w.SpoolDir = t.TempDir()
	m := archive.Manifest{Job: job, AgentID: execAgent, AgentName: "host-1", HortixVersion: "1.2.3", CreatedAt: execNow.Add(-time.Hour)}
	for _, e := range entries {
		out, err := w.AddTree(e, bytes.NewReader(treeTar(t)), nil)
		if err != nil {
			t.Fatal(err)
		}
		m.Entries = append(m.Entries, out)
	}
	if err := w.Close(m); err != nil {
		t.Fatal(err)
	}
	fx.store.Seed(restoreArchiveKey, buf.Bytes(), execNow.Add(-time.Hour))
	m.Format = archive.FormatVersion
	return m
}

func treeTar(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range []*tar.Header{
		{Typeflag: tar.TypeDir, Name: "root/", Mode: 0o755},
		{Typeflag: tar.TypeReg, Name: "root/a.txt", Mode: 0o644, Size: 1},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tw.Write([]byte("A")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (fx *restoreFixture) source(withManifest bool) *agentpb.RestoreSource {
	s := &agentpb.RestoreSource{Target: &agentpb.TargetSpec{Id: "store", Type: "s3"}, ArchiveKey: restoreArchiveKey}
	if withManifest {
		raw, err := json.Marshal(fx.m)
		if err != nil {
			fx.t.Fatal(err)
		}
		s.ManifestJson = raw
	}
	return s
}

// fileKey is the file key of the seeded archive, as the hub sends it.
func (fx *restoreFixture) fileKey() []byte {
	data, ok := fx.store.Data(restoreArchiveKey)
	if !ok {
		fx.t.Fatal("no archive seeded")
	}
	k, err := archive.FileKey(bytes.NewReader(data), fx.key)
	if err != nil {
		fx.t.Fatal(err)
	}
	return k
}

func (fx *restoreFixture) planMsg(withManifest bool) *agentpb.RestorePlan {
	return &agentpb.RestorePlan{
		RestoreId: "r-1", Job: restoreJob, Source: fx.source(withManifest),
		Selection: &agentpb.RestoreSelection{All: true}, FileKey: fx.fileKey(),
	}
}

func (fx *restoreFixture) runMsg() *agentpb.RestoreRun {
	return &agentpb.RestoreRun{
		RestoreId: "r-1", Job: restoreJob, Source: fx.source(false),
		Selection: &agentpb.RestoreSelection{All: true}, FileKey: fx.fileKey(),
	}
}

// downloads lists the archives left in the scratch dir.
func (fx *restoreFixture) downloads() []string {
	fx.t.Helper()
	des, err := os.ReadDir(fx.scratch)
	if err != nil {
		fx.t.Fatal(err)
	}
	var out []string
	for _, de := range des {
		if strings.HasSuffix(de.Name(), ".age") || strings.HasPrefix(de.Name(), backup.DownloadPrefix) {
			out = append(out, de.Name())
		}
	}
	return out
}

func (fx *restoreFixture) gets() int {
	n := 0
	for _, c := range fx.store.Calls() {
		if strings.HasPrefix(c, "get ") {
			n++
		}
	}
	return n
}

func (fx *restoreFixture) touched() []string {
	var out []string
	for _, c := range fx.eng.CallLog() {
		if strings.HasPrefix(c, "stop") || strings.HasPrefix(c, "start") || strings.HasPrefix(c, "helper") {
			out = append(out, c)
		}
	}
	return out
}

func (fx *restoreFixture) wantPlanLines(t *testing.T, m archive.Manifest, sel restore.Selection) []string {
	t.Helper()
	jobs, err := discovery.Discover(context.Background(), fx.eng)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(jobs, func(j discovery.Job) bool { return j.Name == restoreJob })
	p, err := restore.BuildPlan(m, jobs[i], sel)
	if err != nil {
		t.Fatal(err)
	}
	return restore.Describe(p)
}

func TestPlanFromHubManifest(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob)
	got := fx.h.Plan(context.Background(), fx.planMsg(true))
	if got.GetError() != "" {
		t.Fatalf("error = %s", got.GetError())
	}
	if want := fx.wantPlanLines(t, fx.m, restore.Selection{All: true}); !slices.Equal(got.GetLines(), want) {
		t.Errorf("lines = %v\nwant    %v", got.GetLines(), want)
	}
	if got.GetRestoreId() != "r-1" || !slices.Equal(got.GetStop(), []string{"app-web"}) || len(got.GetUnmapped()) != 0 {
		t.Errorf("planned = %+v", got)
	}
	if len(got.GetManifestJson()) == 0 {
		t.Error("manifest_json is empty")
	}
	if n := fx.gets(); n != 0 {
		t.Errorf("downloaded %d times, want none", n)
	}
}

func TestPlanReadsManifestWithKey(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob)
	got := fx.h.Plan(context.Background(), fx.planMsg(false))
	if got.GetError() != "" {
		t.Fatalf("error = %s", got.GetError())
	}
	if fx.gets() != 1 {
		t.Errorf("target calls = %v, want one get", fx.store.Calls())
	}
	var m archive.Manifest
	if err := json.Unmarshal(got.GetManifestJson(), &m); err != nil {
		t.Fatalf("manifest_json: %v", err)
	}
	if m.Job != restoreJob || len(m.Entries) != 1 || m.Entries[0].Path != dataEntry().Path {
		t.Errorf("manifest = %+v", m)
	}
	if want := fx.wantPlanLines(t, fx.m, restore.Selection{All: true}); !slices.Equal(got.GetLines(), want) {
		t.Errorf("lines = %v\nwant    %v", got.GetLines(), want)
	}
	if d := fx.downloads(); len(d) != 0 {
		t.Errorf("downloads left: %v", d)
	}
}

func TestPlanBadKey(t *testing.T) {
	for _, identity := range []string{"AGE-SECRET-KEY-NOT-A-KEY", ""} {
		t.Run(fmt.Sprintf("%q", identity), func(t *testing.T) {
			fx := newRestoreFixture(t, restoreJob)
			msg := fx.planMsg(false)
			msg.FileKey = []byte(identity)
			got := fx.h.Plan(context.Background(), msg)
			if got.GetError() != "the key could not be read" {
				t.Fatalf("error = %q", got.GetError())
			}
			if identity != "" && strings.Contains(got.GetError(), identity) || strings.Contains(fx.logs.String(), "NOT-A-KEY") {
				t.Errorf("identity echoed: %q / %s", got.GetError(), fx.logs.String())
			}
			if len(got.GetLines()) != 0 || len(got.GetManifestJson()) != 0 {
				t.Errorf("planned = %+v", got)
			}
			if fx.gets() != 0 {
				t.Errorf("downloaded with a bad key: %v", fx.store.Calls())
			}
		})
	}
}

// TestPlanWrongKey: the file key of another archive opens nothing here.
func TestPlanWrongKey(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob)
	msg := fx.planMsg(false)
	msg.FileKey = bytes.Repeat([]byte{7}, archive.FileKeySize)
	got := fx.h.Plan(context.Background(), msg)
	if got.GetError() == "" || strings.Contains(got.GetError(), string(msg.FileKey)) {
		t.Fatalf("error = %q", got.GetError())
	}
	if d := fx.downloads(); len(d) != 0 {
		t.Errorf("downloads left: %v", d)
	}
}

func TestPlanUnmapped(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob, dataEntry(), cacheEntry())
	got := fx.h.Plan(context.Background(), fx.planMsg(false))
	if got.GetError() != "" {
		t.Fatalf("error = %s", got.GetError())
	}
	if !slices.Equal(got.GetUnmapped(), []string{cacheEntry().Path}) {
		t.Errorf("unmapped = %v", got.GetUnmapped())
	}
	if !slices.ContainsFunc(got.GetLines(), func(l string) bool { return strings.Contains(l, "will skip") }) {
		t.Errorf("lines = %v", got.GetLines())
	}
}

func TestPlanNothingMaps(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob, cacheEntry())
	got := fx.h.Plan(context.Background(), fx.planMsg(true))
	if !strings.Contains(got.GetError(), "nothing to restore") {
		t.Fatalf("error = %q", got.GetError())
	}
	if len(got.GetLines()) != 0 || len(got.GetUnmapped()) != 0 || len(got.GetManifestJson()) != 0 {
		t.Errorf("planned = %+v", got)
	}
}

func TestPlanFailures(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(fx *restoreFixture, m *agentpb.RestorePlan)
		wantErr string
	}{
		{
			name:    "job missing",
			mutate:  func(_ *restoreFixture, m *agentpb.RestorePlan) { m.Job = "ghost" },
			wantErr: "job ghost not found on this host",
		},
		{
			name: "archive of another job",
			mutate: func(fx *restoreFixture, m *agentpb.RestorePlan) {
				fx.m.Job = "other"
				m.Source = fx.source(true)
			},
			wantErr: `archive belongs to job "other", not "app"`,
		},
		{
			name:    "archive missing",
			mutate:  func(_ *restoreFixture, m *agentpb.RestorePlan) { m.Source.ArchiveKey = "agent-1/app/gone.tar.zst.age" },
			wantErr: "not found",
		},
		{
			name:    "archive differs from the recorded digest",
			mutate:  func(_ *restoreFixture, m *agentpb.RestorePlan) { m.Source.ArchiveSha256 = strings.Repeat("0", 64) },
			wantErr: "archive does not match the digest the hub recorded for it",
		},
		{
			name:    "archive made by another agent",
			mutate:  func(_ *restoreFixture, m *agentpb.RestorePlan) { m.Source.SourceAgentId = "agent-2" },
			wantErr: `archive was made by agent "agent-1", not by agent-2`,
		},
		{
			name: "known manifest of another agent",
			mutate: func(fx *restoreFixture, m *agentpb.RestorePlan) {
				m.Source = fx.source(true)
				m.Source.SourceAgentId = "agent-2"
			},
			wantErr: `archive was made by agent "agent-1", not by agent-2`,
		},
		{
			name: "discovery fails",
			mutate: func(fx *restoreFixture, _ *agentpb.RestorePlan) {
				fx.eng.Err["list"] = errors.New("daemon gone")
			},
			wantErr: "daemon gone",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newRestoreFixture(t, restoreJob)
			msg := fx.planMsg(false)
			tt.mutate(fx, msg)
			got := fx.h.Plan(context.Background(), msg)
			if !strings.Contains(got.GetError(), tt.wantErr) {
				t.Fatalf("error = %q, want %q", got.GetError(), tt.wantErr)
			}
			if len(got.GetLines()) != 0 {
				t.Errorf("lines = %v", got.GetLines())
			}
			if d := fx.downloads(); len(d) != 0 {
				t.Errorf("downloads left: %v", d)
			}
		})
	}
}
