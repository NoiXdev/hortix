package jobrun

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/retention"
	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
)

var testNow = time.Date(2026, 12, 8, 10, 11, 12, 0, time.UTC)

const agent = "agent-1"

type fixture struct {
	t   *testing.T
	f   *dockerxfake.Engine
	dir string
	r   *backup.Runner
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := dockerxfake.New(dockerx.Container{
		ID: "a1", Name: "shop-app", Image: "shop/app:1", Running: true,
		ComposeProject: "shop", ComposeService: "app", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "bind", Source: "/srv/data", Destination: "/data"}},
		Labels: map[string]string{
			"hortix.job": "shop", "hortix.paths": "/data", "hortix.post": "true",
		},
	})
	f.ExecFunc = func(string, []string, []string, io.Reader, io.Writer) (dockerx.ExecResult, error) {
		return dockerx.ExecResult{}, nil
	}
	f.CopyFromFunc = func(string, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(emptyTar())), nil
	}
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	r := backup.NewRunner(f, backup.Options{
		AgentID: agent, AgentName: "host-1", HortixVersion: "1.0.0", ScratchDir: dir,
		Recipients: []age.Recipient{id.Recipient()}, MinFreeBytes: 1,
		Now: func() time.Time { return testNow },
	})
	return &fixture{t: t, f: f, dir: dir, r: r}
}

// emptyTar mimics Docker's container archive stream: one directory named
// after the copied path's basename.
func emptyTar() []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: "data/", Mode: 0o755})
	_ = tw.Close()
	return buf.Bytes()
}

func (fx *fixture) job() discovery.Job {
	fx.t.Helper()
	jobs, err := discovery.Discover(context.Background(), fx.f)
	if err != nil || len(jobs) != 1 {
		fx.t.Fatalf("discover: %v %v", jobs, err)
	}
	return jobs[0]
}

func (fx *fixture) scratch() []string {
	fx.t.Helper()
	des, err := os.ReadDir(fx.dir)
	if err != nil {
		fx.t.Fatal(err)
	}
	var out []string
	for _, de := range des {
		if strings.HasSuffix(de.Name(), ".age") {
			out = append(out, de.Name())
		}
	}
	return out
}

var (
	policy      = retention.Policy{KeepLast: 1}
	archiveName = archive.Name("shop", testNow)
	archiveKey  = target.ArchiveKey(agent, "shop", archiveName)
)

func opts() ExecOptions {
	return ExecOptions{AgentID: agent, Now: func() time.Time { return testNow }}
}

func seedArchive(t *targetfake.Target, job string, at time.Time) string {
	key := target.ArchiveKey(agent, job, archive.Name(job, at))
	t.Seed(key, []byte("old"), at)
	return key
}

func TestExecuteUploadsToAllTargetsAndCleansUp(t *testing.T) {
	fx := newFixture(t)
	a, b := targetfake.New("a"), targetfake.New("b")
	out, err := Execute(context.Background(), fx.r, fx.job(), []target.Target{a, b}, policy, opts())
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, tg := range []*targetfake.Target{a, b} {
		data, ok := tg.Data(archiveKey)
		if !ok || int64(len(data)) != out.Backup.Size || out.Backup.Size == 0 {
			t.Fatalf("%s: stored=%v len=%d size=%d", tg.Name(), ok, len(data), out.Backup.Size)
		}
	}
	if len(out.Targets) != 2 || out.Targets[0].Target != "a" || out.Targets[1].Target != "b" ||
		!out.Targets[0].Uploaded || !out.Targets[1].Uploaded {
		t.Fatalf("targets = %+v", out.Targets)
	}
	if got := fx.scratch(); len(got) != 0 {
		t.Fatalf("local archive not removed: %v", got)
	}
	if out.Backup.ArchivePath != "" {
		t.Fatalf("ArchivePath = %q, want empty after removal", out.Backup.ArchivePath)
	}
}

func TestExecuteKeepLocal(t *testing.T) {
	fx := newFixture(t)
	o := opts()
	o.KeepLocal = true
	out, err := Execute(context.Background(), fx.r, fx.job(), []target.Target{targetfake.New("a")}, policy, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := fx.scratch(); !slices.Equal(got, []string{archiveName}) || out.Backup.ArchivePath != filepath.Join(fx.dir, archiveName) {
		t.Fatalf("scratch = %v, path = %q", got, out.Backup.ArchivePath)
	}
}

func TestExecutePartialUploadFailure(t *testing.T) {
	fx := newFixture(t)
	putErr := errors.New("connection reset")
	a, b := targetfake.New("a"), targetfake.New("b")
	b.SetErr("put", putErr)
	seedArchive(a, "shop", testNow.Add(-48*time.Hour))
	seedArchive(b, "shop", testNow.Add(-48*time.Hour))

	out, err := Execute(context.Background(), fx.r, fx.job(), []target.Target{a, b}, policy, opts())
	if err == nil || !strings.Contains(err.Error(), "1 of 2 targets failed") || !errors.Is(err, putErr) {
		t.Fatalf("err = %v", err)
	}
	if !out.Targets[0].Uploaded || out.Targets[0].Err != nil {
		t.Fatalf("a = %+v", out.Targets[0])
	}
	if out.Targets[1].Uploaded || !errors.Is(out.Targets[1].Err, putErr) {
		t.Fatalf("b = %+v", out.Targets[1])
	}
	// Retention ran on a only; b keeps its old archive.
	if len(a.Keys()) != 1 || len(b.Keys()) != 1 {
		t.Fatalf("keys a=%v b=%v", a.Keys(), b.Keys())
	}
	if slices.Contains(b.Calls(), "list "+agent+"/shop/") {
		t.Fatalf("retention ran on failed target: %v", b.Calls())
	}
	// Archive stays for a retry.
	if got := fx.scratch(); !slices.Equal(got, []string{archiveName}) || out.Backup.ArchivePath == "" {
		t.Fatalf("scratch = %v path = %q", got, out.Backup.ArchivePath)
	}
}

func TestExecuteRetentionFailureDoesNotStopOthers(t *testing.T) {
	fx := newFixture(t)
	listErr := errors.New("list denied")
	a, b := targetfake.New("a"), targetfake.New("b")
	a.SetErr("list", listErr)
	seedArchive(b, "shop", testNow.Add(-48*time.Hour))

	out, err := Execute(context.Background(), fx.r, fx.job(), []target.Target{a, b}, policy, opts())
	if !errors.Is(err, listErr) {
		t.Fatalf("err = %v", err)
	}
	if !out.Targets[0].Uploaded || !errors.Is(out.Targets[0].Err, listErr) {
		t.Fatalf("a = %+v", out.Targets[0])
	}
	if out.Targets[1].Err != nil || len(out.Targets[1].Deleted) != 1 || len(b.Keys()) != 1 {
		t.Fatalf("b = %+v keys %v", out.Targets[1], b.Keys())
	}
	// Uploads all succeeded, so the local archive is gone.
	if got := fx.scratch(); len(got) != 0 {
		t.Fatalf("scratch = %v", got)
	}
}

func TestExecuteBackupFailureSkipsUpload(t *testing.T) {
	fx := newFixture(t)
	copyErr := errors.New("copy broke")
	fx.f.CopyFromFunc = func(string, string) (io.ReadCloser, error) { return nil, copyErr }
	a := targetfake.New("a")
	out, err := Execute(context.Background(), fx.r, fx.job(), []target.Target{a}, policy, opts())
	if !errors.Is(err, copyErr) {
		t.Fatalf("err = %v", err)
	}
	if len(a.Calls()) != 0 || len(out.Targets) != 0 {
		t.Fatalf("calls = %v targets = %+v", a.Calls(), out.Targets)
	}
	if len(out.Backup.Steps) == 0 {
		t.Fatal("backup steps missing from Outcome")
	}
}

func TestExecuteNoTargetsKeepsArchive(t *testing.T) {
	fx := newFixture(t)
	out, err := Execute(context.Background(), fx.r, fx.job(), nil, policy, opts())
	if err != nil {
		t.Fatal(err)
	}
	if got := fx.scratch(); !slices.Equal(got, []string{archiveName}) || out.Backup.ArchivePath == "" {
		t.Fatalf("scratch = %v", got)
	}
}

func TestExecutePreRestore(t *testing.T) {
	fx := newFixture(t)
	a := targetfake.New("a")
	old := seedArchive(a, "shop", testNow.Add(-72*time.Hour))
	o := opts()
	o.PreRestore = true
	if _, err := Execute(context.Background(), fx.r, fx.job(), []target.Target{a}, policy, o); err != nil {
		t.Fatal(err)
	}
	want := []string{target.PreRestoreKey(agent, "shop", archiveName), old}
	if got := a.Keys(); !slices.Equal(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	for _, c := range a.Calls() {
		if strings.HasPrefix(c, "list") || strings.HasPrefix(c, "delete") {
			t.Fatalf("retention ran for a pre-restore upload: %v", a.Calls())
		}
	}
}

func TestExecuteReportsFailedStepsAsWarnings(t *testing.T) {
	fx := newFixture(t)
	fx.f.ExecFunc = func(string, []string, []string, io.Reader, io.Writer) (dockerx.ExecResult, error) {
		return dockerx.ExecResult{ExitCode: 1}, nil
	}
	out, err := Execute(context.Background(), fx.r, fx.job(), []target.Target{targetfake.New("a")}, policy, opts())
	if err != nil {
		t.Fatalf("a failed post hook must not fail the run: %v", err)
	}
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "post app") ||
		!strings.Contains(out.Warnings[0], "exited with code 1") {
		t.Fatalf("warnings = %q", out.Warnings)
	}
}

func TestApplyRetention(t *testing.T) {
	a := targetfake.New("a")
	day := func(n int) time.Time { return testNow.Add(-time.Duration(n) * 24 * time.Hour) }
	newest := seedArchive(a, "shop", day(1))
	old1 := seedArchive(a, "shop", day(2))
	old2 := seedArchive(a, "shop", day(3))
	// Not touched: different job sharing a name prefix, other agent, stray
	// objects, unparsable names, nested non-pre-restore paths.
	other := []string{
		target.ArchiveKey(agent, "shop", archive.Name("shop-eu", day(9))),
		target.ArchiveKey("agent-2", "shop", archive.Name("shop", day(9))),
		agent + "/shop/notes.txt",
		agent + "/shop/shop-garbage.tar.zst.age",
		agent + "/shop/sub/" + archive.Name("shop", day(9)),
		agent + "/shop/pre-restore/notes.txt",
		agent + "/shopping/" + archive.Name("shopping", day(9)),
	}
	for _, k := range other {
		a.Seed(k, []byte("x"), day(9))
	}
	// Pre-restore: ModTime is fresh but the archive time is old -> deleted;
	// a recent archive and one of another job are kept.
	preOld := target.PreRestoreKey(agent, "shop", archive.Name("shop", testNow.Add(-retention.PreRestoreTTL-time.Hour)))
	preNew := target.PreRestoreKey(agent, "shop", archive.Name("shop", testNow.Add(-time.Hour)))
	preOther := target.PreRestoreKey(agent, "shop", archive.Name("shop-eu", day(30)))
	a.Seed(preOld, []byte("x"), testNow)
	a.Seed(preNew, []byte("x"), day(30))
	a.Seed(preOther, []byte("x"), day(30))

	deleted, err := ApplyRetention(context.Background(), a, agent, "shop", retention.Policy{KeepLast: 1}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(deleted)
	want := []string{old1, old2, preOld}
	slices.Sort(want)
	if !reflect.DeepEqual(deleted, want) {
		t.Fatalf("deleted = %v, want %v", deleted, want)
	}
	left := a.Keys()
	for _, k := range append([]string{newest, preNew, preOther}, other...) {
		if !slices.Contains(left, k) {
			t.Errorf("%s was deleted", k)
		}
	}
	if len(left) != 3+len(other) {
		t.Fatalf("left = %v", left)
	}
}

func TestApplyRetentionErrors(t *testing.T) {
	ctx := context.Background()
	t.Run("list", func(t *testing.T) {
		a := targetfake.New("a")
		boom := errors.New("boom")
		a.SetErr("list", boom)
		if _, err := ApplyRetention(ctx, a, agent, "shop", policy, testNow); !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("delete continues and joins", func(t *testing.T) {
		a := targetfake.New("a")
		boom := errors.New("boom")
		seedArchive(a, "shop", testNow.Add(-24*time.Hour))
		seedArchive(a, "shop", testNow.Add(-48*time.Hour))
		seedArchive(a, "shop", testNow.Add(-72*time.Hour))
		a.SetErr("delete", boom)
		deleted, err := ApplyRetention(ctx, a, agent, "shop", policy, testNow)
		if !errors.Is(err, boom) || len(deleted) != 0 {
			t.Fatalf("deleted = %v err = %v", deleted, err)
		}
		deletes := 0
		for _, c := range a.Calls() {
			if strings.HasPrefix(c, "delete") {
				deletes++
			}
		}
		if deletes != 2 {
			t.Fatalf("delete attempts = %d, want 2", deletes)
		}
	})
}
