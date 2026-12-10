package restore_test

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/restore"
)

func TestExecuteFiles(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer(), workerContainer(), dbContainer("mysql"))
	p := fx.plan(restore.Selection{All: true})
	must(t, fx.execute(context.Background(), p))

	want := []string{
		"safety", "stop shop-app", "stop shop-worker",
		"helper a1", "helper a1",
		"start shop-app", "start shop-worker",
	}
	if got := fx.calls(); !slices.Equal(got, want) {
		t.Errorf("calls = %v\nwant    %v", got, want)
	}
	if len(fx.helpers) != 2 {
		t.Fatalf("helpers = %+v", fx.helpers)
	}
	if h := fx.helpers[0]; h.dest != "/var/www/uploads" || !slices.Equal(h.files, []string{"a.txt", "sub/", "sub/b.txt"}) && !slices.Equal(h.files, []string{"a.txt", "sub/b.txt"}) {
		t.Errorf("first helper = %+v", h)
	}
	if h := fx.helpers[1]; h.dest != "/var/www/storage" || !slices.Equal(h.files, []string{"c.txt"}) {
		t.Errorf("second helper = %+v", h)
	}
	spec := fx.f.HelperLog()[0]
	if spec.Image != "noixdev/hortix:test" || spec.VolumesFrom != "a1" {
		t.Errorf("spec = %+v", spec)
	}
	wantCmd := []string{"/usr/local/bin/hortix", "helper", "extract", "--dest", "/var/www/uploads", "--clean"}
	if !slices.Equal(spec.Cmd, wantCmd) {
		t.Errorf("cmd = %v, want %v", spec.Cmd, wantCmd)
	}
}

func TestExecuteDatabase(t *testing.T) {
	fx := newFixture(t, []item{dbItem("-- the dump\n")}, appContainer(), dbContainer("mysql"))
	var imported string
	fx.f.ExecFunc = func(_ string, cmd, env []string, stdin io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
		for _, a := range cmd {
			if strings.Contains(a, dbPassword) {
				t.Errorf("password in argv: %q", cmd)
			}
		}
		if slices.Contains(cmd, "-D") && stdin != nil {
			b, _ := io.ReadAll(stdin)
			imported = string(b)
			if !slices.Contains(env, "MYSQL_PWD="+dbPassword) {
				t.Errorf("env = %v", env)
			}
		}
		return dockerx.ExecResult{}, nil
	}
	must(t, fx.execute(context.Background(), fx.plan(restore.Selection{All: true})))
	if imported != "-- the dump\n" {
		t.Errorf("imported = %q", imported)
	}
	calls := fx.calls()
	if calls[0] != "safety" || calls[1] != "stop shop-app" || calls[len(calls)-1] != "start shop-app" {
		t.Errorf("calls = %v", calls)
	}
	for _, c := range calls {
		if strings.HasSuffix(c, "shop-db") && (strings.HasPrefix(c, "stop") || strings.HasPrefix(c, "start")) {
			t.Errorf("database container stopped/started: %v", calls)
		}
	}
}

func TestExecuteSafetyFailureChangesNothing(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer())
	boom := errors.New("disk full")
	fx.safety = func(context.Context, discovery.Job) error { return boom }
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "safety backup failed; nothing was changed") {
		t.Fatalf("err = %v", err)
	}
	if got := fx.calls(); len(got) != 0 {
		t.Errorf("calls = %v, want none", got)
	}
}

func TestExecutePreflightFailuresChangeNothing(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(*fixture)
		mutate func(*fixture) // runs after the plan is built
		want   string
	}{
		{
			name:  "database container not running",
			setup: func(fx *fixture) { fx.f.SetRunning("shop-db", false) },
			want:  "database container shop-db is not running",
		},
		{
			name: "corrupt archive",
			mutate: func(fx *fixture) {
				b, err := os.ReadFile(fx.path)
				must(fx.t, err)
				b[len(b)/2] ^= 0xff
				must(fx.t, os.WriteFile(fx.path, b, 0o600)) //nolint:gosec // test path
			},
			want: "verify archive",
		},
		{
			name: "wrong key",
			mutate: func(fx *fixture) {
				other, err := age.GenerateHybridIdentity()
				must(fx.t, err)
				fx.key = other
			},
			want: "verify archive",
		},
		{
			name:   "manifest differs from the planned one",
			mutate: func(fx *fixture) { fx.m.Entries[0].Size++ },
			want:   "archive does not match the planned manifest",
		},
		{
			name:   "manifest of another job",
			mutate: func(fx *fixture) { fx.m.AgentID = "agent-2" },
			want:   "archive does not match the planned manifest",
		},
		{
			name: "credentials cannot be resolved",
			setup: func(fx *fixture) {
				fx.f.Containers[1].Env = nil
				for i := range fx.job.Members {
					if fx.job.Members[i].ServiceKey == "db" {
						fx.job.Members[i].Container.Env = nil
					}
				}
			},
			want: "resolve credentials for shop-db",
		},
		{
			name:  "container listing fails",
			setup: func(fx *fixture) { fx.f.Err["list"] = errors.New("daemon gone") },
			want:  "list containers",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t, append([]item{dbItem("-- dump\n")}, filesItems()...), appContainer(), dbContainer("mysql"))
			if tc.setup != nil {
				tc.setup(fx)
			}
			// db and files of different members: restore both
			p := fx.plan(restore.Selection{All: true})
			if tc.mutate != nil {
				tc.mutate(fx)
			}
			err := fx.execute(context.Background(), p)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
			for _, c := range fx.calls() {
				if c == "safety" || strings.HasPrefix(c, "stop") || strings.HasPrefix(c, "start") ||
					strings.HasPrefix(c, "helper") || strings.HasPrefix(c, "exec") {
					t.Errorf("preflight failure changed something: %v", fx.calls())
					break
				}
			}
			for _, e := range fx.f.ExecLog() {
				if slices.Contains(e.Cmd, "-D") || slices.Contains(e.Cmd, "DROP") {
					t.Errorf("database written: %v", e.Cmd)
				}
			}
		})
	}
}

func TestExecuteGlobalsBeforeDatabases(t *testing.T) {
	items := []item{
		{entry: archive.Entry{Kind: archive.KindDB, Service: "db", Name: "shop", Path: archive.DBPath("db", "shop", ".dump")}, file: "DUMP"},
		{entry: archive.Entry{Kind: archive.KindDBGlobals, Service: "db", Name: "_globals", Path: archive.GlobalsPath("db")}, file: "CREATE ROLE shop;\n"},
	}
	fx := newFixture(t, items, appContainer(), dbContainer("postgres"))
	if fx.m.Entries[0].Kind != archive.KindDB {
		t.Fatal("fixture must store the dump before the globals")
	}
	var order []string
	fx.f.ExecFunc = func(_ string, cmd, _ []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		answerPrecheck(cmd, stdout, "t")
		if stdin != nil {
			b, _ := io.ReadAll(stdin)
			switch cmd[0] {
			case "psql":
				if strings.Contains(string(b), "CREATE ROLE") {
					order = append(order, "globals")
				}
			case "pg_restore":
				order = append(order, "database "+string(b))
			}
		}
		return dockerx.ExecResult{}, nil
	}
	must(t, fx.execute(context.Background(), fx.plan(restore.Selection{All: true, IncludeGlobals: true})))
	if want := []string{"globals", "database DUMP"}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}

func TestExecuteDoesNotTouchContainerStoppedByUser(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer(), workerContainer())
	fx.f.SetRunning("shop-worker", false)
	must(t, fx.execute(context.Background(), fx.plan(restore.Selection{All: true})))
	for _, c := range fx.calls() {
		if strings.HasSuffix(c, "shop-worker") {
			t.Errorf("worker was touched: %v", fx.calls())
		}
	}
	want := []string{"safety", "stop shop-app", "helper a1", "helper a1", "start shop-app"}
	if got := fx.calls(); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestExecuteFailureBeforeFirstWriteRestartsContainers(t *testing.T) {
	t.Run("cancelled while stopping", func(t *testing.T) {
		fx := newFixture(t, filesItems(), appContainer(), workerContainer())
		ctx, cancel := context.WithCancel(context.Background())
		fx.safety = func(context.Context, discovery.Job) error { cancel(); return nil }
		err := fx.execute(ctx, fx.plan(restore.Selection{All: true}))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		if len(fx.f.HelperLog()) != 0 {
			t.Error("helper started")
		}
		assertRunning(t, fx, true, "shop-app", "shop-worker")
	})
	t.Run("stop fails", func(t *testing.T) {
		fx := newFixture(t, filesItems(), appContainer(), workerContainer())
		fx.f.Err["stop"] = errors.New("cannot stop")
		err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
		if err == nil || !strings.Contains(err.Error(), "stop shop-app") {
			t.Fatalf("err = %v", err)
		}
		delete(fx.f.Err, "stop")
		for _, c := range fx.calls() {
			if strings.HasSuffix(c, "shop-worker") {
				t.Errorf("worker touched after shop-app's stop failed: %v", fx.calls())
			}
		}
		if slices.Contains(fx.calls(), "helper a1") {
			t.Error("helper started")
		}
		if !slices.Contains(fx.calls(), "start shop-app") {
			t.Errorf("shop-app not started again: %v", fx.calls())
		}
	})
}

func assertRunning(t *testing.T, fx *fixture, want bool, names ...string) {
	t.Helper()
	for _, c := range fx.f.ContainerSnapshot() {
		if slices.Contains(names, c.Name) && c.Running != want {
			t.Errorf("%s running = %v, want %v (calls %v)", c.Name, c.Running, want, fx.calls())
		}
	}
}

func TestExecuteFailureAfterFirstWriteLeavesContainersStopped(t *testing.T) {
	t.Run("helper exits non-zero on second entry", func(t *testing.T) {
		fx := newFixture(t, filesItems(), appContainer(), workerContainer())
		inner := fx.f.RunHelperFunc
		n := 0
		fx.f.RunHelperFunc = func(h dockerx.HelperSpec) (dockerx.ExecResult, error) {
			n++
			if n == 2 {
				_, _ = io.Copy(io.Discard, h.Stdin)
				return dockerx.ExecResult{ExitCode: 1, Stderr: "extract: no space left\n"}, nil
			}
			return inner(h)
		}
		err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
		if err == nil {
			t.Fatal("expected error")
		}
		msg := err.Error()
		for _, want := range []string{
			"volumes/app/uploads",            // restored
			"at paths/app/var__www__storage", // failed
			"no space left",
			"containers left stopped: shop-app, shop-worker",
			"restore the pre-restore archive or fix and start them manually",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("error lacks %q: %s", want, msg)
			}
		}
		assertRunning(t, fx, false, "shop-app", "shop-worker")
		for _, c := range fx.calls() {
			if strings.HasPrefix(c, "start") {
				t.Errorf("container started: %v", fx.calls())
			}
		}
	})
	t.Run("helper cannot run", func(t *testing.T) {
		fx := newFixture(t, filesItems(), appContainer())
		fx.f.Err["helper"] = errors.New("image not found")
		err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
		if err == nil || !strings.Contains(err.Error(), "left stopped: shop-app") || !strings.Contains(err.Error(), "restored: nothing") {
			t.Fatalf("err = %v", err)
		}
		assertRunning(t, fx, false, "shop-app")
	})
	t.Run("database import fails", func(t *testing.T) {
		fx := newFixture(t, []item{dbItem("x")}, appContainer(), dbContainer("mysql"))
		fx.f.ExecFunc = func(_ string, cmd, _ []string, stdin io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
			if slices.Contains(cmd, "-D") {
				_, _ = io.Copy(io.Discard, stdin)
				return dockerx.ExecResult{ExitCode: 1, Stderr: "syntax error"}, nil
			}
			return dockerx.ExecResult{}, nil
		}
		err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
		if err == nil || !strings.Contains(err.Error(), "syntax error") ||
			!strings.Contains(err.Error(), "at db/db/shop.sql") || !strings.Contains(err.Error(), "left stopped: shop-app") {
			t.Fatalf("err = %v", err)
		}
		assertRunning(t, fx, false, "shop-app")
	})
	t.Run("cancelled after the first write", func(t *testing.T) {
		fx := newFixture(t, filesItems(), appContainer())
		ctx, cancel := context.WithCancel(context.Background())
		inner := fx.f.RunHelperFunc
		fx.f.RunHelperFunc = func(h dockerx.HelperSpec) (dockerx.ExecResult, error) {
			res, err := inner(h)
			cancel() // the user hits ctrl-c right after the first write
			return res, err
		}
		err := fx.execute(ctx, fx.plan(restore.Selection{All: true}))
		if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "left stopped: shop-app") {
			t.Fatalf("err = %v", err)
		}
		assertRunning(t, fx, false, "shop-app")
		if len(fx.helpers) != 1 {
			t.Errorf("helpers after cancel = %d, want 1", len(fx.helpers))
		}
	})
}

func TestExecuteStartFailureAfterSuccess(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer(), workerContainer())
	fx.f.Err["start"] = errors.New("port in use")
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	if err == nil || !strings.Contains(err.Error(), "restore completed but starting shop-app failed") ||
		!strings.Contains(err.Error(), "port in use") {
		t.Fatalf("err = %v", err)
	}
	// the other container is still attempted
	if !slices.Contains(fx.calls(), "start shop-worker") {
		t.Errorf("calls = %v", fx.calls())
	}
}

func TestExecuteArchiveGoneBadAfterPreflightRestartsContainers(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer(), workerContainer())
	fx.safety = func(context.Context, discovery.Job) error {
		fx.f.Calls = append(fx.f.Calls, "safety")
		return os.WriteFile(fx.path, []byte("garbage"), 0o600)
	}
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "left stopped") {
		t.Errorf("error claims containers were left stopped: %v", err)
	}
	want := []string{"safety", "stop shop-app", "stop shop-worker", "start shop-app", "start shop-worker"}
	if got := fx.calls(); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	assertRunning(t, fx, true, "shop-app", "shop-worker")
}

func TestExecuteCancelledBetweenStopAndFirstEntryRestartsContainers(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer(), workerContainer())
	ctx, cancel := context.WithCancel(context.Background())
	// cancel when the last stop has returned: the stop loop's own check has
	// already passed for it only if cancel happens after; cancel in Stop of
	// the last container so apply sees it
	fx.f.Err = map[string]error{}
	fx.safety = func(context.Context, discovery.Job) error {
		fx.f.Calls = append(fx.f.Calls, "safety")
		return nil
	}
	eng := &cancelAfterStops{Engine: fx.f, cancel: cancel, after: 2}
	r := restore.NewRestorer(eng, "noixdev/hortix:test", nil, fx.safety)
	err := r.Execute(ctx, fx.plan(restore.Selection{All: true}), fx.job, fx.path, fx.ids(), fx.m)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(fx.f.HelperLog()) != 0 {
		t.Error("helper started")
	}
	assertRunning(t, fx, true, "shop-app", "shop-worker")
}

// cancelAfterStops cancels a context once `after` containers were stopped.
type cancelAfterStops struct {
	*dockerxfake.Engine
	cancel func()
	after  int
	n      int
}

func (c *cancelAfterStops) Stop(ctx context.Context, id string, d time.Duration) error {
	err := c.Engine.Stop(ctx, id, d)
	if c.n++; c.n == c.after {
		c.cancel()
	}
	return err
}

func TestExecuteRestartsSurviveCancelledContext(t *testing.T) {
	fx := newFixture(t, filesItems(), appContainer())
	eng := &ctxRecordingStart{Engine: fx.f}
	ctx, cancel := context.WithCancel(context.Background())
	fx.safety = func(context.Context, discovery.Job) error { cancel(); return nil }
	r := restore.NewRestorer(eng, "noixdev/hortix:test", nil, fx.safety)
	_ = r.Execute(ctx, fx.plan(restore.Selection{All: true}), fx.job, fx.path, fx.ids(), fx.m)
	if !eng.started || eng.startCtxErr != nil {
		t.Errorf("started=%v ctx err at start=%v; start must run on a context that survives cancellation", eng.started, eng.startCtxErr)
	}
}

type ctxRecordingStart struct {
	*dockerxfake.Engine
	started     bool
	startCtxErr error
}

func (c *ctxRecordingStart) Start(ctx context.Context, id string) error {
	c.started, c.startCtxErr = true, ctx.Err()
	return c.Engine.Start(ctx, id)
}

func TestExecuteChangedContainersFailPreflight(t *testing.T) {
	tests := []struct {
		name  string
		items []item
		cs    []dockerx.Container
		sel   restore.Selection
		new   string // container (by name) to recreate under a new ID
		want  string
	}{
		{"recreated app", filesItems(), []dockerx.Container{appContainer(), workerContainer()}, restore.Selection{All: true}, "shop-app", "container shop-app changed since the plan was built; plan again"},
		{"recreated stop-only member", []item{dbItem("x")}, []dockerx.Container{appContainer(), dbContainer("mysql")}, restore.Selection{All: true}, "shop-app", "container shop-app changed since the plan was built; plan again"},
		{"recreated database", []item{dbItem("x")}, []dockerx.Container{appContainer(), dbContainer("mysql")}, restore.Selection{All: true}, "shop-db", "container shop-db changed since the plan was built; plan again"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t, tc.items, tc.cs...)
			p := fx.plan(tc.sel)
			for i := range fx.f.Containers {
				if fx.f.Containers[i].Name == tc.new {
					fx.f.Containers[i].ID += "-new"
				}
			}
			err := fx.execute(context.Background(), p)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
			for _, c := range fx.calls() {
				if c != "exec" && !strings.HasPrefix(c, "exec ") {
					t.Errorf("unexpected call after failed preflight: %v", fx.calls())
					break
				}
			}
			if slices.Contains(fx.calls(), "safety") {
				t.Error("safety ran")
			}
		})
	}
}

func TestExecuteRecreatedStoppedDatabaseReportsChange(t *testing.T) {
	// recreated AND not running: the change error wins over "not running"
	fx := newFixture(t, []item{dbItem("x")}, appContainer(), dbContainer("mysql"))
	p := fx.plan(restore.Selection{All: true})
	for i := range fx.f.Containers {
		if fx.f.Containers[i].Name == "shop-db" {
			fx.f.Containers[i].ID, fx.f.Containers[i].Running = "d9", false
		}
	}
	err := fx.execute(context.Background(), p)
	if err == nil || !strings.Contains(err.Error(), "changed since the plan was built") {
		t.Fatalf("err = %v", err)
	}
}

func TestExecuteChecksumMismatchAfterWriteIsTheFailedEntry(t *testing.T) {
	fx := newFixture(t, []item{dbItem("original")}, appContainer(), dbContainer("mysql"))
	fx.safety = func(context.Context, discovery.Job) error {
		// same manifest (checksums), different content
		writeArchive(t, fx.path, fx.key, []item{dbItem("tampered")}, fx.m.Entries)
		return nil
	}
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"checksum mismatch", "at db/db/shop.sql", "restored: nothing", "left stopped: shop-app"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

func TestExecuteNothingStoppedWording(t *testing.T) {
	fx := newFixture(t, []item{dbItem("x")}, appContainer(), dbContainer("mysql"))
	fx.f.SetRunning("shop-app", false)
	fx.f.ExecFunc = func(_ string, cmd, _ []string, stdin io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
		if slices.Contains(cmd, "-D") {
			_, _ = io.Copy(io.Discard, stdin)
			return dockerx.ExecResult{ExitCode: 1, Stderr: "syntax error"}, nil
		}
		return dockerx.ExecResult{}, nil
	}
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Contains(msg, "start them manually") || strings.Contains(msg, "left stopped") {
		t.Errorf("misleading wording: %s", msg)
	}
	if !strings.Contains(msg, "no containers were stopped by this restore; restore the pre-restore archive or fix the data manually") {
		t.Errorf("error = %s", msg)
	}
}

func TestRestorerReportsProgress(t *testing.T) {
	fx := newFixture(t, filesItems()[:1], appContainer(), workerContainer(), dbContainer("mysql"))
	p := fx.plan(restore.Selection{All: true})
	type ev struct{ stage, detail string }
	var got []ev
	r := restore.NewRestorer(fx.f, "noixdev/hortix:test", nil, fx.safety)
	r.Progress = func(stage, detail string) { got = append(got, ev{stage, detail}) }
	must(t, r.Execute(context.Background(), p, fx.job, fx.path, fx.ids(), fx.m))
	want := []ev{{"verify", ""}, {"safety_backup", ""}, {"stop", ""}, {"restore_entry", "volumes/app/uploads"}, {"start", ""}}
	if !slices.Equal(got, want) {
		t.Errorf("progress = %v\nwant       %v", got, want)
	}
}

func TestRestorerReportsProgressForDatabaseEntries(t *testing.T) {
	items := []item{
		{entry: archive.Entry{Kind: archive.KindDB, Service: "db", Name: "shop", Path: archive.DBPath("db", "shop", ".dump")}, file: "DUMP"},
		{entry: archive.Entry{Kind: archive.KindDBGlobals, Service: "db", Name: "_globals", Path: archive.GlobalsPath("db")}, file: "CREATE ROLE shop;\n"},
	}
	fx := newFixture(t, items, appContainer(), dbContainer("postgres"))
	fx.f.ExecFunc = func(_ string, cmd, _ []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		answerPrecheck(cmd, stdout, "t")
		if stdin != nil {
			_, _ = io.Copy(io.Discard, stdin)
		}
		return dockerx.ExecResult{}, nil
	}
	type ev struct{ stage, detail string }
	var got []ev
	r := restore.NewRestorer(fx.f, "noixdev/hortix:test", nil, fx.safety)
	r.Progress = func(stage, detail string) { got = append(got, ev{stage, detail}) }
	p := fx.plan(restore.Selection{All: true, IncludeGlobals: true})
	must(t, r.Execute(context.Background(), p, fx.job, fx.path, fx.ids(), fx.m))
	want := []ev{
		{"verify", ""}, {"safety_backup", ""}, {"stop", ""},
		{"restore_entry", archive.GlobalsPath("db")},
		{"restore_entry", archive.DBPath("db", "shop", ".dump")},
		{"start", ""},
	}
	if !slices.Equal(got, want) {
		t.Errorf("progress = %v\nwant       %v", got, want)
	}
}

func TestExecuteErrLeftStopped(t *testing.T) {
	writeFails := func(fx *fixture) {
		fx.f.RunHelperFunc = func(h dockerx.HelperSpec) (dockerx.ExecResult, error) {
			_, _ = io.Copy(io.Discard, h.Stdin)
			return dockerx.ExecResult{ExitCode: 1, Stderr: "no space left"}, nil
		}
	}
	tests := []struct {
		name  string
		items []item
		setup func(fx *fixture)
		want  bool
	}{
		{name: "write fails with containers stopped", items: filesItems(), setup: writeFails, want: true},
		{name: "start fails after success", items: filesItems(), setup: func(fx *fixture) { fx.f.Err["start"] = errors.New("port in use") }, want: true},
		{name: "write fails with nothing stopped", items: filesItems(), setup: func(fx *fixture) {
			writeFails(fx)
			fx.f.SetRunning("shop-app", false)
			fx.f.SetRunning("shop-worker", false)
		}},
		{name: "safety backup fails", items: filesItems(), setup: func(fx *fixture) {
			fx.safety = func(context.Context, discovery.Job) error { return errors.New("bucket full") }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, tt.items, appContainer(), workerContainer())
			tt.setup(fx)
			err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
			if err == nil {
				t.Fatal("expected error")
			}
			if got := errors.Is(err, restore.ErrLeftStopped); got != tt.want {
				t.Errorf("errors.Is(ErrLeftStopped) = %v, want %v: %v", got, tt.want, err)
			}
		})
	}
}
