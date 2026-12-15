package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
)

// dbPassword has spaces, quotes and a dollar sign on purpose.
const dbPassword = `s3cr et"pa's$word` //nolint:gosec // test secret

const appSecret = "APP_KEY=base64:app-env-secret-value" //nolint:gosec // test secret

var testNow = time.Date(2026, 12, 8, 10, 11, 12, 0, time.UTC)

func newKey(t *testing.T) *age.HybridIdentity {
	t.Helper()
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func dbContainer() dockerx.Container {
	return dockerx.Container{
		ID: "d1", Name: "shop-db", Image: "mariadb:11", Running: true,
		ComposeProject: "shop", ComposeService: "db", ComposeNumber: 1,
		Env: []string{"MYSQL_ROOT_PASSWORD=" + dbPassword},
		Labels: map[string]string{
			"hortix.job": "shop", "hortix.db": "mysql", "hortix.db.databases": "shop",
		},
	}
}

func appContainer() dockerx.Container {
	return dockerx.Container{
		ID: "a1", Name: "shop-app", Image: "shop/app:1", Running: true,
		ComposeProject: "shop", ComposeService: "app", ComposeNumber: 1,
		Env: []string{appSecret},
		Mounts: []dockerx.Mount{
			{Type: "volume", Name: "shop_uploads", Destination: "/var/www/uploads"},
			{Type: "bind", Source: "/srv/storage", Destination: "/var/www/storage"},
		},
		Labels: map[string]string{
			"hortix.job": "shop", "hortix.volumes": "uploads", "hortix.paths": "/var/www/storage",
			"hortix.stop": "true", "hortix.pre": "php artisan down", "hortix.post": "php artisan up",
		},
	}
}

// workerContainer is a second stopping member, sorted after "app".
func workerContainer() dockerx.Container {
	return dockerx.Container{
		ID: "w1", Name: "shop-worker", Image: "shop/app:1", Running: true,
		ComposeProject: "shop", ComposeService: "worker", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "volume", Name: "shop_queue", Destination: "/queue"}},
		Labels: map[string]string{"hortix.job": "shop", "hortix.volumes": "queue", "hortix.stop": "true"},
	}
}

// dockerTar builds a stream like Docker's container archive endpoint: the
// first component is the basename of the copied path.
func dockerTar(t *testing.T, root string, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: root + "/", Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		body := files[n]
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: root + "/" + n, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// scriptExec answers the mysql/postgres dumper commands and accepts hooks.
func scriptExec(id string, cmd, _ []string, _ io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
	switch cmd[0] {
	case "mariadb-dump", "pg_dump":
		_, _ = fmt.Fprintf(stdout, "-- dump of %s in %s\n", cmd[len(cmd)-1], id)
	case "pg_dumpall":
		_, _ = io.WriteString(stdout, "CREATE ROLE shop;\n")
	}
	return dockerx.ExecResult{}, nil
}

type fixture struct {
	t   *testing.T
	f   *dockerxfake.Engine
	eng dockerx.Engine // f, or a wrapper around it
	dir string
	id  *age.HybridIdentity
}

func newFixture(t *testing.T, cs ...dockerx.Container) *fixture {
	t.Helper()
	f := dockerxfake.New(cs...)
	f.ExecFunc = scriptExec
	f.CopyFromFunc = func(_, p string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(dockerTar(t, filepath.Base(p), map[string][]byte{"a.txt": []byte("content of " + p)}))), nil
	}
	return &fixture{t: t, f: f, eng: f, dir: t.TempDir(), id: newKey(t)}
}

// job discovers the "shop" job and clears the discovery calls from the log.
func (fx *fixture) job() discovery.Job {
	fx.t.Helper()
	jobs, err := discovery.Discover(context.Background(), fx.f)
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.f.Calls = nil
	for _, j := range jobs {
		if j.Name == "shop" {
			return j
		}
	}
	fx.t.Fatal("job shop not discovered")
	return discovery.Job{}
}

func (fx *fixture) runner() *Runner {
	r := NewRunner(fx.eng, Options{
		AgentID: "agent-1", AgentName: "host-1", HortixVersion: "1.2.3", ScratchDir: fx.dir,
		Recipients:     []age.Recipient{fx.id.Recipient()},
		RecipientLines: []string{fx.id.Recipient().String(), "age1second"},
		Now:            func() time.Time { return testNow },
	})
	r.freeBytes = func(string) (uint64, error) { return 100 << 30, nil }
	return r
}

// scratchFiles lists the scratch directory without the job lock file.
func (fx *fixture) scratchFiles() []string {
	fx.t.Helper()
	des, err := os.ReadDir(fx.dir)
	if err != nil {
		fx.t.Fatal(err)
	}
	var out []string
	for _, de := range des {
		if de.Name() != "shop.lock" {
			out = append(out, de.Name())
		}
	}
	return out
}

func (fx *fixture) execsIn(id string) []dockerxfake.ExecCall {
	var out []dockerxfake.ExecCall
	for _, e := range fx.f.ExecLog() {
		if e.ID == id {
			out = append(out, e)
		}
	}
	return out
}

func indexOf(calls []string, call string) int { return slices.Index(calls, call) }

func step(res Result, name string) (StepResult, bool) {
	for _, s := range res.Steps {
		if s.Name == name {
			return s, true
		}
	}
	return StepResult{}, false
}

func TestRunHappyPath(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	res, err := fx.runner().Run(context.Background(), fx.job())
	if err != nil {
		t.Fatalf("Run: %v (steps %+v)", err, res.Steps)
	}

	wantCalls := []string{
		"exec shop-app",                  // pre hook
		"exec shop-db",                   // probe for mariadb-dump
		"exec shop-db",                   // dump shop
		"list",                           // live state check before the stop
		"stop shop-app",                  //
		"copy shop-app /var/www/uploads", // volume uploads
		"copy shop-app /var/www/storage", // path
		"start shop-app",                 //
		"exec shop-app",                  // post hook
	}
	if got := fx.f.CallLog(); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("calls =\n%q\nwant\n%q", got, wantCalls)
	}
	hooks := fx.execsIn("a1")
	wantPre := dockerxfake.ExecCall{ID: "a1", Cmd: []string{"sh", "-c", "php artisan down"}, Env: []string{"HORTIX_JOB=shop"}}
	wantPost := dockerxfake.ExecCall{ID: "a1", Cmd: []string{"sh", "-c", "php artisan up"}, Env: []string{"HORTIX_JOB=shop", "HORTIX_STATUS=success"}}
	if len(hooks) != 2 || !reflect.DeepEqual(hooks[0], wantPre) || !reflect.DeepEqual(hooks[1], wantPost) {
		t.Fatalf("hook execs = %+v", hooks)
	}

	name := archive.Name("shop", testNow)
	if res.Job != "shop" || res.ArchiveName != name || res.ArchivePath != filepath.Join(fx.dir, name) {
		t.Fatalf("result = %q %q %q", res.Job, res.ArchiveName, res.ArchivePath)
	}
	if got := fx.scratchFiles(); !reflect.DeepEqual(got, []string{name}) {
		t.Fatalf("scratch = %v, want only %s", got, name)
	}
	st, err := os.Stat(res.ArchivePath)
	if err != nil || st.Size() != res.Size {
		t.Fatalf("archive stat = %v, %v; Size %d", st, err, res.Size)
	}
	if raw, err := os.ReadFile(res.ArchivePath); err != nil || res.SHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatalf("SHA256 = %q, want the archive file's digest (%v)", res.SHA256, err)
	}
	for _, s := range res.Steps {
		if !s.OK {
			t.Errorf("step %q failed: %s", s.Name, s.Message)
		}
	}
	for _, n := range []string{"pre app", "dump db/shop", "stop app", "copy app volume uploads", "copy app path /var/www/storage", "start app", "archive", "post app"} {
		if _, ok := step(res, n); !ok {
			t.Errorf("missing step %q in %+v", n, res.Steps)
		}
	}

	f, err := os.Open(res.ArchivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	m, err := archive.Verify(f, []age.Identity{fx.id})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if m.Format != 1 || m.HortixVersion != "1.2.3" || m.AgentID != "agent-1" || m.AgentName != "host-1" || m.Job != "shop" || !m.CreatedAt.Equal(testNow) {
		t.Fatalf("manifest header = %+v", m)
	}
	if !reflect.DeepEqual(m, res.Manifest) {
		t.Fatalf("Result.Manifest differs from the archive:\n%+v\n%+v", res.Manifest, m)
	}
	strip := func(es []archive.Entry) []archive.Entry {
		out := slices.Clone(es)
		for i := range out {
			if out[i].SHA256 == "" {
				t.Errorf("entry %s has no checksum", out[i].Path)
			}
			out[i].SHA256, out[i].Size = "", 0
		}
		return out
	}
	wantEntries := []archive.Entry{
		{Kind: archive.KindDB, Service: "db", Name: "shop", Path: "db/db/shop.sql", Image: "mariadb:11", DBKind: "mysql"},
		{Kind: archive.KindVolume, Service: "app", Name: "uploads", Path: "volumes/app/uploads", Image: "shop/app:1", VolumeName: "shop_uploads", MountDestination: "/var/www/uploads"},
		{Kind: archive.KindPath, Service: "app", Name: "/var/www/storage", Path: "paths/app/var__www__storage", Image: "shop/app:1"},
	}
	if got := strip(m.Entries); !reflect.DeepEqual(got, wantEntries) {
		t.Fatalf("entries =\n%+v\nwant\n%+v", got, wantEntries)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	var dumpBody string
	err = archive.Extract(f, []age.Identity{fx.id}, func(e archive.Entry) bool { return e.Kind == archive.KindDB }, m,
		func(_ archive.Entry, r io.Reader) error {
			b, err := io.ReadAll(r)
			dumpBody = string(b)
			return err
		})
	if err != nil || dumpBody != "-- dump of shop in d1\n" {
		t.Fatalf("db entry = %q, %v", dumpBody, err)
	}
}

func TestPostgresGlobalsAndListedDatabases(t *testing.T) {
	pg := dockerx.Container{
		ID: "p1", Name: "shop-pg", Image: "postgres:17", Running: true,
		ComposeProject: "shop", ComposeService: "pg", ComposeNumber: 1,
		Env:    []string{"POSTGRES_PASSWORD=" + dbPassword},
		Labels: map[string]string{"hortix.job": "shop", "hortix.db": "postgres"},
	}
	fx := newFixture(t, pg)
	fx.f.ExecFunc = func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		if cmd[0] == "psql" {
			_, _ = io.WriteString(stdout, "postgres\nshop\nstats\n")
			return dockerx.ExecResult{}, nil
		}
		return scriptExec(id, cmd, env, stdin, stdout)
	}
	res, err := fx.runner().Run(context.Background(), fx.job())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var paths []string
	for _, e := range res.Manifest.Entries {
		paths = append(paths, string(e.Kind)+" "+e.Path)
	}
	want := []string{"db db/pg/shop.dump", "db db/pg/stats.dump", "db-globals db/pg/_globals.sql"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("entries = %q, want %q", paths, want)
	}
}

func TestRestartsStoppedContainers(t *testing.T) {
	boom := errors.New("read error from daemon")
	tests := []struct {
		name  string
		setup func(fx *fixture)
		// every stop must be followed by a start of the same container
		wantStops []string
		wantMsg   string // in the error, if set
	}{
		{
			name:      "copy fails",
			setup:     func(fx *fixture) { fx.f.Err["copy"] = boom },
			wantStops: []string{"shop-app"},
		},
		{
			name: "copy stream fails midway",
			setup: func(fx *fixture) {
				fx.f.CopyFromFunc = func(_, p string) (io.ReadCloser, error) {
					// a valid tar header and part of the file, then the stream breaks
					full := dockerTar(fx.t, filepath.Base(p), map[string][]byte{"a.bin": bytes.Repeat([]byte("x"), 4096)})
					return io.NopCloser(io.MultiReader(bytes.NewReader(full[:2048]), iotest.ErrReader(boom))), nil
				}
			},
			wantStops: []string{"shop-app"},
			wantMsg:   "write volumes/app/uploads/a.bin: ", // failed inside the file content
		},
		{
			name: "later member fails",
			setup: func(fx *fixture) {
				fx.f.CopyFromFunc = func(id, p string) (io.ReadCloser, error) {
					if id == "w1" {
						return nil, boom
					}
					return io.NopCloser(bytes.NewReader(dockerTar(fx.t, filepath.Base(p), nil))), nil
				}
			},
			wantStops: []string{"shop-app", "shop-worker"},
		},
		{
			name:      "stop fails",
			setup:     func(fx *fixture) { fx.f.Err["stop"] = boom },
			wantStops: []string{"shop-app"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t, dbContainer(), appContainer(), workerContainer())
			tc.setup(fx)
			res, err := fx.runner().Run(context.Background(), fx.job())
			if !errors.Is(err, boom) || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("err = %v, want %v (containing %q)", err, boom, tc.wantMsg)
			}
			calls := fx.f.CallLog()
			for _, c := range tc.wantStops {
				stop, start := indexOf(calls, "stop "+c), indexOf(calls, "start "+c)
				if stop < 0 || start < stop {
					t.Fatalf("%s: stop at %d, start at %d in %q", c, stop, start, calls)
				}
			}
			for _, c := range fx.f.ContainerSnapshot() {
				if !c.Running {
					t.Errorf("container %s left stopped", c.Name)
				}
			}
			post := fx.execsIn("a1")
			last := post[len(post)-1]
			if !reflect.DeepEqual(last.Env, []string{"HORTIX_JOB=shop", "HORTIX_STATUS=failure"}) || last.Cmd[2] != "php artisan up" {
				t.Fatalf("last app exec = %+v, want post hook with failure", last)
			}
			if got := fx.scratchFiles(); len(got) != 0 {
				t.Fatalf("scratch not cleaned: %v", got)
			}
			if res.ArchiveName != "" || res.ArchivePath != "" {
				t.Fatalf("failed run reports archive %q", res.ArchivePath)
			}
		})
	}
}

// startSpy records the context each Start is called with.
type startSpy struct {
	*dockerxfake.Engine
	mu        sync.Mutex
	ctxErrs   []error
	deadlines []time.Duration
}

func (s *startSpy) Start(ctx context.Context, id string) error {
	s.mu.Lock()
	s.ctxErrs = append(s.ctxErrs, ctx.Err())
	dl, ok := ctx.Deadline()
	if ok {
		s.deadlines = append(s.deadlines, time.Until(dl))
	} else {
		s.deadlines = append(s.deadlines, -1)
	}
	s.mu.Unlock()
	return s.Engine.Start(ctx, id)
}

func TestRestartsOnCancel(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	spy := &startSpy{Engine: fx.f}
	fx.eng = spy
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx.f.CopyFromFunc = func(string, string) (io.ReadCloser, error) {
		cancel()
		return io.NopCloser(iotest.ErrReader(context.Canceled)), nil
	}
	_, err := fx.runner().Run(ctx, fx.job())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	calls := fx.f.CallLog()
	if stop, start := indexOf(calls, "stop shop-app"), indexOf(calls, "start shop-app"); stop < 0 || start < stop {
		t.Fatalf("calls = %q", calls)
	}
	if len(spy.ctxErrs) != 1 || spy.ctxErrs[0] != nil {
		t.Fatalf("start context errors = %v, want one live context", spy.ctxErrs)
	}
	if d := spy.deadlines[0]; d <= 25*time.Second || d > 30*time.Second {
		t.Fatalf("start deadline in %v, want about 30s", d)
	}
	post := fx.execsIn("a1")
	if last := post[len(post)-1]; last.Cmd[2] != "php artisan up" || !slices.Contains(last.Env, "HORTIX_STATUS=failure") {
		t.Fatalf("post hook did not run after cancel: %+v", post)
	}
	if got := fx.scratchFiles(); len(got) != 0 {
		t.Fatalf("scratch not cleaned: %v", got)
	}
}

// fullFile accepts budget bytes, then fails like a full disk.
type fullFile struct {
	*os.File
	budget int
}

func (f *fullFile) Write(p []byte) (int, error) {
	if len(p) > f.budget {
		n, _ := f.File.Write(p[:f.budget])
		f.budget = 0
		return n, &os.PathError{Op: "write", Path: f.Name(), Err: syscall.ENOSPC}
	}
	f.budget -= len(p)
	return f.File.Write(p)
}

func TestScratchFull(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	big := make([]byte, 8<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	fx.f.CopyFromFunc = func(_, p string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(dockerTar(t, filepath.Base(p), map[string][]byte{"big.bin": big}))), nil
	}
	r := fx.runner()
	var created []string
	r.create = func(name string) (archiveFile, error) {
		f, err := os.Create(name) //nolint:gosec // test path in t.TempDir
		created = append(created, name)
		return &fullFile{File: f, budget: 64 << 10}, err
	}
	res, err := r.Run(context.Background(), fx.job())
	if !errors.Is(err, ErrScratchFull) || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("err = %v, want ErrScratchFull wrapping ENOSPC", err)
	}
	if !strings.HasPrefix(err.Error(), "scratch volume full") {
		t.Fatalf("err = %q, want it to start with %q", err, "scratch volume full")
	}
	if len(created) != 1 || !strings.HasSuffix(created[0], archive.Name("shop", testNow)+".partial") {
		t.Fatalf("archive written to %v, want <name>.partial", created)
	}
	if s, ok := step(res, "copy app volume uploads"); !ok || s.OK {
		t.Fatalf("copy step = %+v (found %v), want failed", s, ok)
	}
	if got := fx.scratchFiles(); len(got) != 0 {
		t.Fatalf("partial file not removed: %v", got)
	}
	calls := fx.f.CallLog()
	if stop, start := indexOf(calls, "stop shop-app"), indexOf(calls, "start shop-app"); stop < 0 || start < stop {
		t.Fatalf("container not restarted: %q", calls)
	}
}

func TestFreeSpaceCheck(t *testing.T) {
	tests := []struct {
		name    string
		minFree uint64
		free    uint64
		freeErr error
		wantErr string
	}{
		{name: "default minimum", free: 512 << 20, wantErr: "not enough free space in scratch (need 1.0 GiB, have 512.0 MiB)"},
		{name: "custom minimum", minFree: 5 << 30, free: 3<<30 + 1<<29, wantErr: "not enough free space in scratch (need 5.0 GiB, have 3.5 GiB)"},
		{name: "small values", minFree: 2048, free: 100, wantErr: "not enough free space in scratch (need 2.0 KiB, have 100 B)"},
		{name: "statfs fails", free: 0, freeErr: errors.New("no such device"), wantErr: "check free space in scratch: no such device"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t, dbContainer(), appContainer())
			r := NewRunner(fx.f, Options{ScratchDir: fx.dir, Recipients: []age.Recipient{fx.id.Recipient()}, MinFreeBytes: tc.minFree})
			var asked string
			r.freeBytes = func(dir string) (uint64, error) { asked = dir; return tc.free, tc.freeErr }
			_, err := r.Run(context.Background(), fx.job())
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if asked != fx.dir {
				t.Fatalf("free space asked for %q, want %q", asked, fx.dir)
			}
			if calls := fx.f.CallLog(); len(calls) != 0 {
				t.Fatalf("engine was called before the free-space check: %q", calls)
			}
		})
	}
}

func TestFreeBytesDefault(t *testing.T) {
	n, err := statfsFree(t.TempDir())
	if err != nil || n == 0 {
		t.Fatalf("statfsFree = %d, %v", n, err)
	}
	if _, err := statfsFree(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("statfsFree on a missing dir succeeded")
	}
}

func TestDBContainerNotRunning(t *testing.T) {
	db := dbContainer()
	db.Running = false
	fx := newFixture(t, db, appContainer())
	res, err := fx.runner().Run(context.Background(), fx.job())
	if err == nil || !strings.Contains(err.Error(), "database container shop-db is not running") {
		t.Fatalf("err = %v", err)
	}
	s, ok := step(res, "dump db")
	if !ok || s.OK || s.Message != "database container shop-db is not running" {
		t.Fatalf("step dump db = %+v (found %v)", s, ok)
	}
	if calls := fx.f.CallLog(); len(calls) != 0 {
		t.Fatalf("run did not fail fast: %q", calls)
	}
	if got := fx.scratchFiles(); len(got) != 0 {
		t.Fatalf("scratch not clean: %v", got)
	}
}

func TestDBContainerStopsDuringRun(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	job := fx.job()
	fx.f.SetRunning("shop-db", false) // stopped after discovery
	res, err := fx.runner().Run(context.Background(), job)
	if err == nil || !strings.Contains(err.Error(), "database container shop-db is not running") {
		t.Fatalf("err = %v", err)
	}
	if s, ok := step(res, "dump db/shop"); !ok || s.OK {
		t.Fatalf("step = %+v (found %v)", s, ok)
	}
	if calls := fx.f.CallLog(); slices.Contains(calls, "stop shop-app") {
		t.Fatalf("app stopped although the dump failed: %q", calls)
	}
}

func TestStoppedAppMemberIsCopiedButNotStarted(t *testing.T) {
	app := appContainer()
	app.Running = false
	delete(app.Labels, "hortix.pre")
	delete(app.Labels, "hortix.post")
	fx := newFixture(t, dbContainer(), app)
	res, err := fx.runner().Run(context.Background(), fx.job())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	calls := fx.f.CallLog()
	if slices.Contains(calls, "stop shop-app") || slices.Contains(calls, "start shop-app") {
		t.Fatalf("stopped container was stopped/started: %q", calls)
	}
	if !slices.Contains(calls, "copy shop-app /var/www/uploads") || len(res.Manifest.Entries) != 3 {
		t.Fatalf("calls = %q, entries = %d", calls, len(res.Manifest.Entries))
	}
}

func TestPreHookFailure(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	fx.f.ExecFunc = func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		if len(cmd) == 3 && cmd[2] == "php artisan down" {
			return dockerx.ExecResult{ExitCode: 3, Stderr: "boom " + appSecret}, nil
		}
		return scriptExec(id, cmd, env, stdin, stdout)
	}
	res, err := fx.runner().Run(context.Background(), fx.job())
	if err == nil || !strings.Contains(err.Error(), "pre hook in shop-app exited with code 3") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "app-env-secret-value") {
		t.Fatalf("hook output leaked into the error: %v", err)
	}
	want := []string{"exec shop-app", "exec shop-app"} // pre, post
	if got := fx.f.CallLog(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	if s, ok := step(res, "post app"); !ok || !s.OK {
		t.Fatalf("post step = %+v", s)
	}
	if last := fx.execsIn("a1")[1]; !slices.Contains(last.Env, "HORTIX_STATUS=failure") {
		t.Fatalf("post env = %v", last.Env)
	}
}

func TestPostHookFailureIsAStepOnly(t *testing.T) {
	tests := []struct {
		name    string
		copyErr error
	}{
		{name: "successful run"},
		{name: "failed run keeps primary error", copyErr: errors.New("copy broke")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t, dbContainer(), appContainer())
			if tc.copyErr != nil {
				fx.f.Err["copy"] = tc.copyErr
			}
			fx.f.ExecFunc = func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
				if len(cmd) == 3 && cmd[2] == "php artisan up" {
					return dockerx.ExecResult{ExitCode: 1}, nil
				}
				return scriptExec(id, cmd, env, stdin, stdout)
			}
			res, err := fx.runner().Run(context.Background(), fx.job())
			if tc.copyErr == nil && err != nil {
				t.Fatalf("post hook failure failed the run: %v", err)
			}
			if tc.copyErr != nil && (!errors.Is(err, tc.copyErr) || strings.Contains(err.Error(), "post hook")) {
				t.Fatalf("err = %v, want only the primary error", err)
			}
			s, ok := step(res, "post app")
			if !ok || s.OK || s.Message != "post hook in shop-app exited with code 1" {
				t.Fatalf("post step = %+v", s)
			}
		})
	}
}

func TestRestartFailureIsReported(t *testing.T) {
	startErr := errors.New("start refused")
	copyErr := errors.New("copy broke")
	tests := []struct {
		name    string
		copyErr error
	}{
		{name: "after successful copy"},
		{name: "joined with primary error", copyErr: copyErr},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t, dbContainer(), appContainer(), workerContainer())
			fx.f.Err["start"] = startErr
			if tc.copyErr != nil {
				fx.f.Err["copy"] = tc.copyErr
			}
			res, err := fx.runner().Run(context.Background(), fx.job())
			if !errors.Is(err, startErr) || (tc.copyErr != nil && !errors.Is(err, tc.copyErr)) {
				t.Fatalf("err = %v", err)
			}
			if s, ok := step(res, "start app"); !ok || s.OK {
				t.Fatalf("start step = %+v", s)
			}
			if calls := fx.f.CallLog(); slices.Contains(calls, "stop shop-worker") {
				t.Fatalf("run went on stopping containers after a failed restart: %q", calls)
			}
			if got := fx.scratchFiles(); len(got) != 0 {
				t.Fatalf("scratch not cleaned: %v", got)
			}
		})
	}
}

func TestEntryPathCollision(t *testing.T) {
	tests := []struct {
		name    string
		paths   string
		wantErr string
	}{
		{
			name:    "escaped path collides",
			paths:   "/var/www/a__b,/var/www/a/b",
			wantErr: `app path /var/www/a__b and app path /var/www/a/b both map to archive path "paths/app/var__www__a__b"`,
		},
		{
			name:    "root path",
			paths:   "/",
			wantErr: `app path / cannot be stored: invalid archive path "paths/app/"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := appContainer()
			app.Labels["hortix.paths"] = tc.paths
			app.Mounts = append(app.Mounts, dockerx.Mount{Type: "bind", Source: "/srv", Destination: "/"})
			fx := newFixture(t, dbContainer(), app)
			_, err := fx.runner().Run(context.Background(), fx.job())
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if calls := fx.f.CallLog(); len(calls) != 0 {
				t.Fatalf("engine called before the collision check: %q", calls)
			}
		})
	}
}

func TestBusy(t *testing.T) {
	tests := []struct {
		name       string
		sameRunner bool
	}{
		{name: "same runner", sameRunner: true},
		{name: "second runner, same scratch (flock)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t, dbContainer(), appContainer())
			job := fx.job()
			entered := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			fx.f.ExecFunc = func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
				if len(cmd) == 3 && cmd[2] == "php artisan down" {
					once.Do(func() { close(entered) })
					<-release
				}
				return scriptExec(id, cmd, env, stdin, stdout)
			}
			first := fx.runner()
			second := first
			if !tc.sameRunner {
				second = fx.runner()
			}
			done := make(chan error, 1)
			go func() {
				_, err := first.Run(context.Background(), job)
				done <- err
			}()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("first Run finished before its pre hook blocked: %v", err)
			}
			_, err := second.Run(context.Background(), job)
			close(release)
			if !errors.Is(err, ErrJobBusy) {
				t.Fatalf("second Run = %v, want ErrJobBusy", err)
			}
			if err := <-done; err != nil {
				t.Fatalf("first Run: %v", err)
			}
			if _, err := os.Stat(filepath.Join(fx.dir, "shop.lock")); err != nil {
				t.Fatalf("lock file: %v", err)
			}
			// The lock is released after the run; the next run must not be busy.
			fx.f.ExecFunc = scriptExec
			r := second
			r.opts.Now = func() time.Time { return testNow.Add(time.Second) }
			if _, err := r.Run(context.Background(), job); err != nil {
				t.Fatalf("run after release: %v", err)
			}
		})
	}
}

func TestPasswordNotInSteps(t *testing.T) {
	tests := []struct {
		name string
		exec func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error)
	}{
		{name: "successful run", exec: scriptExec},
		{
			name: "dump fails with the password on stderr",
			exec: func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
				if cmd[0] == "mariadb-dump" {
					return dockerx.ExecResult{ExitCode: 2, Stderr: "Access denied (using password: " + dbPassword + ")"}, nil
				}
				return scriptExec(id, cmd, env, stdin, stdout)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t, dbContainer(), appContainer())
			fx.f.ExecFunc = tc.exec
			res, err := fx.runner().Run(context.Background(), fx.job())
			texts := []string{fmt.Sprintf("%+v", res)}
			if err != nil {
				texts = append(texts, err.Error())
			}
			for _, s := range res.Steps {
				texts = append(texts, s.Message)
			}
			for _, txt := range texts {
				for _, secret := range []string{dbPassword, "app-env-secret-value"} {
					if strings.Contains(txt, secret) {
						t.Fatalf("secret leaked: %q", txt)
					}
				}
			}
			for _, e := range fx.f.ExecLog() {
				if strings.Contains(strings.Join(e.Cmd, " "), dbPassword) {
					t.Fatalf("password in argv: %q", e.Cmd)
				}
			}
		})
	}
}

func TestOptionsValidation(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	job := fx.job()
	tests := []struct {
		name    string
		opts    Options
		job     discovery.Job
		wantErr string
	}{
		{name: "no scratch dir", opts: Options{Recipients: []age.Recipient{fx.id.Recipient()}}, job: job, wantErr: "scratch directory is not set"},
		{name: "no recipients", opts: Options{ScratchDir: fx.dir}, job: job, wantErr: "no age recipients configured"},
		{name: "bad job name", opts: Options{ScratchDir: fx.dir, Recipients: []age.Recipient{fx.id.Recipient()}}, job: discovery.Job{Name: "../evil"}, wantErr: `invalid job name "../evil"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRunner(fx.f, tc.opts)
			r.freeBytes = func(string) (uint64, error) { return 100 << 30, nil }
			_, err := r.Run(context.Background(), tc.job)
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
	if calls := fx.f.CallLog(); len(calls) != 0 {
		t.Fatalf("engine called: %q", calls)
	}
}

// stopSpy records the context of every Stop and Start; onStop runs inside
// Stop before the container is stopped.
type stopSpy struct {
	*dockerxfake.Engine
	onStop func()
	mu     sync.Mutex
	ctxs   []string // "<method> <live|cancelled> <deadline bucket>"
	dls    []time.Duration
}

func (s *stopSpy) note(ctx context.Context, method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := "live"
	if ctx.Err() != nil {
		state = "cancelled"
	}
	dl, ok := ctx.Deadline()
	d := time.Duration(-1)
	if ok {
		d = time.Until(dl)
	}
	s.ctxs = append(s.ctxs, method+" "+state)
	s.dls = append(s.dls, d)
}

func (s *stopSpy) Stop(ctx context.Context, id string, timeout time.Duration) error {
	if s.onStop != nil {
		s.onStop()
	}
	s.note(ctx, "stop")
	return s.Engine.Stop(ctx, id, timeout)
}

func (s *stopSpy) Start(ctx context.Context, id string) error {
	s.note(ctx, "start")
	return s.Engine.Start(ctx, id)
}

func TestStopSurvivesCancel(t *testing.T) {
	t.Run("cancelled during stop", func(t *testing.T) {
		fx := newFixture(t, dbContainer(), appContainer())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		spy := &stopSpy{Engine: fx.f, onStop: cancel}
		fx.eng = spy
		_, err := fx.runner().Run(ctx, fx.job())
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if want := []string{"stop live", "start live"}; !reflect.DeepEqual(spy.ctxs, want) {
			t.Fatalf("contexts = %q, want %q", spy.ctxs, want)
		}
		// StopTimeout (30s default) plus a grace period for the daemon.
		if d := spy.dls[0]; d <= 35*time.Second || d > 40*time.Second {
			t.Fatalf("stop deadline in %v, want about 40s", d)
		}
		calls := fx.f.CallLog()
		if slices.Contains(calls, "copy shop-app /var/www/uploads") {
			t.Fatalf("run copied after cancellation: %q", calls)
		}
		for _, c := range fx.f.ContainerSnapshot() {
			if !c.Running {
				t.Errorf("container %s left stopped", c.Name)
			}
		}
	})
	t.Run("cancelled before stop", func(t *testing.T) {
		fx := newFixture(t, dbContainer(), appContainer())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		spy := &stopSpy{Engine: fx.f}
		fx.eng = spy
		fx.f.ExecFunc = func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
			if cmd[0] == "mariadb-dump" {
				cancel()
			}
			return scriptExec(id, cmd, env, stdin, stdout)
		}
		_, err := fx.runner().Run(ctx, fx.job())
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(spy.ctxs) != 0 {
			t.Fatalf("stop/start called after cancellation: %q", spy.ctxs)
		}
	})
}

func TestRestartOnlyWhatWeStopped(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	job := fx.job() // shop-app is running at discovery time
	fx.f.ExecFunc = func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		if cmd[0] == "mariadb-dump" {
			fx.f.SetRunning("shop-app", false) // the user stops it mid-run
		}
		return scriptExec(id, cmd, env, stdin, stdout)
	}
	res, err := fx.runner().Run(context.Background(), job)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	calls := fx.f.CallLog()
	if slices.Contains(calls, "stop shop-app") || slices.Contains(calls, "start shop-app") {
		t.Fatalf("container stopped by the user was stopped/started: %q", calls)
	}
	if !slices.Contains(calls, "copy shop-app /var/www/uploads") || len(res.Manifest.Entries) != 3 {
		t.Fatalf("calls = %q, entries = %d", calls, len(res.Manifest.Entries))
	}
	for _, c := range fx.f.ContainerSnapshot() {
		if c.Name == "shop-app" && c.Running {
			t.Fatal("shop-app was started")
		}
	}
	if s, ok := step(res, "stop app"); !ok || !s.OK || s.Message != "not running; not stopped" {
		t.Fatalf("stop step = %+v (found %v)", s, ok)
	}
}

// blockingDump never writes; it returns only once its context is cancelled.
type blockingDump struct {
	*dockerxfake.Engine
	cancelled chan struct{}
}

func (b *blockingDump) Exec(ctx context.Context, id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
	if cmd[0] == "mariadb-dump" {
		<-ctx.Done()
		close(b.cancelled)
		return dockerx.ExecResult{}, ctx.Err()
	}
	return b.Engine.Exec(ctx, id, cmd, env, stdin, stdout)
}

func TestDumpTornDownWhenSpoolFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	fx := newFixture(t, dbContainer(), appContainer())
	t.Cleanup(func() { _ = os.Chmod(fx.dir, 0o700) }) //nolint:gosec // directory, needs the x bit
	spy := &blockingDump{Engine: fx.f, cancelled: make(chan struct{})}
	fx.eng = spy
	fx.f.ExecFunc = func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		if len(cmd) == 3 && cmd[2] == "php artisan down" {
			// the spool file cannot be created from now on
			if err := os.Chmod(fx.dir, 0o500); err != nil { //nolint:gosec // read-only directory
				return dockerx.ExecResult{}, err
			}
		}
		return scriptExec(id, cmd, env, stdin, stdout)
	}
	job := fx.job()
	done := make(chan error, 1)
	go func() {
		_, err := fx.runner().Run(context.Background(), job)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "create spool file") {
			t.Fatalf("err = %v, want the spool error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run hangs on a dumper that is not writing")
	}
	select {
	case <-spy.cancelled:
	default:
		t.Fatal("dump exec context was not cancelled")
	}
}

func TestCleansStaleScratchFiles(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	old := time.Now().Add(-time.Hour)
	files := map[string]time.Time{
		"shop-20261201T000000Z.tar.zst.age.partial":     old,                       // stale partial of this job
		"shop-old-20261201T000000Z.tar.zst.age.partial": old,                       // another job's partial
		"shop-20261201T000000Z.tar.zst.age":             old,                       // finished archive
		"hortix-spool-111":                              old,                       // stale spool
		"hortix-spool-222":                              time.Now().Add(time.Hour), // in use (newer than the lock)
		"notes.txt":                                     old,                       // unrelated
		"download-111.age":                              old,                       // stale download
		"download-222.age":                              old,                       // download a restore still holds
		"download-333.age":                              time.Now().Add(time.Hour), // download newer than the lock
	}
	for n, mt := range files {
		p := filepath.Join(fx.dir, n)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.Open(filepath.Join(fx.dir, "download-222.age"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	if err := unix.Flock(int(held.Fd()), unix.LOCK_SH); err != nil { //nolint:gosec // file descriptors fit in an int
		t.Fatal(err)
	}
	r := fx.runner()
	var leftAtCheck []string
	r.freeBytes = func(string) (uint64, error) {
		leftAtCheck = fx.scratchFiles()
		return 100 << 30, nil
	}
	if _, err := r.Run(context.Background(), fx.job()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := []string{"download-222.age", "download-333.age", "hortix-spool-222", "notes.txt", "shop-20261201T000000Z.tar.zst.age", "shop-old-20261201T000000Z.tar.zst.age.partial"}
	if !reflect.DeepEqual(leftAtCheck, want) {
		t.Fatalf("scratch at free-space check = %q, want %q", leftAtCheck, want)
	}
}

func TestStateCheckFailureDoesNotStop(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	job := fx.job()
	boom := errors.New("daemon unreachable")
	fx.f.Err["list"] = boom
	res, err := fx.runner().Run(context.Background(), job)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "check state of shop-app") {
		t.Fatalf("err = %v", err)
	}
	calls := fx.f.CallLog()
	if slices.Contains(calls, "stop shop-app") || slices.Contains(calls, "start shop-app") {
		t.Fatalf("calls = %q", calls)
	}
	if s, ok := step(res, "stop app"); !ok || s.OK {
		t.Fatalf("stop step = %+v", s)
	}
}

func TestManifestRecordsRecipientLines(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	res, err := fx.runner().Run(context.Background(), fx.job())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{fx.id.Recipient().String(), "age1second"}
	if !slices.Equal(res.Manifest.Recipients, want) {
		t.Errorf("Recipients = %v, want %v", res.Manifest.Recipients, want)
	}
}
