package dump_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/dump"
	"github.com/noixdev/hortix/internal/labels"
)

const secret = //nolint:gosec // test fixture, not a credential
`p@ss w'rd"$HOME`

func newFake() *dockerxfake.Engine {
	return dockerxfake.New(dockerx.Container{ID: "c1", Name: "db", Running: true})
}

func newDumper(t *testing.T, kind labels.DBKind, eng dockerx.Engine) dump.Dumper {
	t.Helper()
	d, err := dump.New(kind, eng, "c1", dbcreds.Credentials{User: "root", Password: secret})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d
}

func exerciseAll(t *testing.T, d dump.Dumper) {
	t.Helper()
	ctx := context.Background()
	if _, err := d.ListDatabases(ctx); err != nil {
		t.Fatalf("ListDatabases: %v", err)
	}
	if err := d.Dump(ctx, "shop", io.Discard); err != nil {
		t.Fatalf("Dump: %v", err)
	}
	if _, err := d.Globals(ctx, io.Discard); err != nil {
		t.Fatalf("Globals: %v", err)
	}
	if err := d.Restore(ctx, "shop", strings.NewReader("x")); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if err := d.RestoreGlobals(ctx, strings.NewReader("x")); err != nil {
		t.Fatalf("RestoreGlobals: %v", err)
	}
}

func TestNoPasswordInArgv(t *testing.T) {
	for _, tc := range []struct {
		kind   labels.DBKind
		envVar string
	}{
		{labels.DBMySQL, "MYSQL_PWD="},
		{labels.DBPostgres, "PGPASSWORD="},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			eng := newFake()
			exerciseAll(t, newDumper(t, tc.kind, eng))
			execs := eng.ExecLog()
			if len(execs) == 0 {
				t.Fatal("no exec recorded")
			}
			sawEnv := false
			for _, e := range execs {
				for _, a := range e.Cmd {
					if strings.Contains(a, secret) {
						t.Errorf("password in argv: %q", e.Cmd)
					}
				}
				for _, v := range e.Env {
					if v == tc.envVar+secret {
						sawEnv = true
					}
				}
			}
			if !sawEnv {
				t.Errorf("no exec carried %s<password> in env", tc.envVar)
			}
		})
	}
}

func TestExecFailureMessage(t *testing.T) {
	for _, tc := range []struct {
		kind labels.DBKind
		want string
	}{
		{labels.DBMySQL, `mysql dump of "shop" failed (exit 2): Access denied`},
		{labels.DBPostgres, `postgres dump of "shop" failed (exit 2): Access denied`},
	} {
		eng := newFake()
		eng.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
			if cmd[0] == "sh" {
				return dockerx.ExecResult{}, nil
			}
			return dockerx.ExecResult{ExitCode: 2, Stderr: "Access denied\n"}, nil
		}
		err := newDumper(t, tc.kind, eng).Dump(context.Background(), "shop", io.Discard)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: err = %v, want %q", tc.kind, err, tc.want)
		}
	}
}

func TestStderrIsScrubbed(t *testing.T) {
	eng := newFake()
	eng.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
		if cmd[0] == "sh" {
			return dockerx.ExecResult{}, nil
		}
		return dockerx.ExecResult{ExitCode: 1, Stderr: "bad login with " + secret + " for root"}, nil
	}
	err := newDumper(t, labels.DBMySQL, eng).Dump(context.Background(), "shop", io.Discard)
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("password leaked: %v", err)
	}
	if !strings.Contains(err.Error(), "bad login with") {
		t.Errorf("stderr missing: %v", err)
	}
}

func TestInvalidDatabaseNameNoExec(t *testing.T) {
	for _, kind := range []labels.DBKind{labels.DBMySQL, labels.DBPostgres} {
		for _, name := range []string{"", "a b", "x`;DROP DATABASE y;--", "x'y", strings.Repeat("a", 65), "déjà"} {
			eng := newFake()
			d := newDumper(t, kind, eng)
			ctx := context.Background()
			if d.Dump(ctx, name, io.Discard) == nil || d.Restore(ctx, name, strings.NewReader("")) == nil {
				t.Errorf("%s %q: expected errors", kind, name)
			}
			if n := len(eng.ExecLog()); n != 0 {
				t.Errorf("%s %q: %d execs, want 0", kind, name, n)
			}
		}
	}
}

func TestValidDatabaseNames(t *testing.T) {
	eng := newFake()
	d := newDumper(t, labels.DBPostgres, eng)
	for _, n := range []string{"shop", "my-db", "a_b$c", strings.Repeat("z", 64)} {
		if err := d.Dump(context.Background(), n, io.Discard); err != nil {
			t.Errorf("%q: %v", n, err)
		}
	}
}

func TestMySQLProbeFallbackAndCache(t *testing.T) {
	eng := newFake()
	eng.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
		if cmd[0] == "sh" && strings.Contains(cmd[2], "mariadb-dump") {
			return dockerx.ExecResult{ExitCode: 1}, nil // not installed
		}
		return dockerx.ExecResult{}, nil
	}
	d := newDumper(t, labels.DBMySQL, eng)
	for range 2 {
		if err := d.Dump(context.Background(), "shop", io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	probes, dumps := 0, 0
	for _, e := range eng.ExecLog() {
		switch e.Cmd[0] {
		case "sh":
			probes++
		case "mysqldump":
			dumps++
		case "mariadb-dump":
			t.Errorf("used mariadb-dump although missing")
		}
	}
	if dumps != 2 {
		t.Errorf("mysqldump runs = %d, want 2", dumps)
	}
	if probes != 2 { // mariadb-dump (miss) and mysqldump (hit), once
		t.Errorf("probes = %d, want 2 (cached)", probes)
	}
}

func TestProbeWithoutShellFallsBackToVersion(t *testing.T) {
	eng := newFake()
	var mu sync.Mutex
	var seen [][]string
	eng.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
		mu.Lock()
		seen = append(seen, cmd)
		mu.Unlock()
		switch {
		case cmd[0] == "sh":
			return dockerx.ExecResult{ExitCode: 127, Stderr: "exec: sh: not found"}, nil
		case cmd[0] == "mariadb-dump" && cmd[1] == "--version":
			return dockerx.ExecResult{ExitCode: 127}, nil
		}
		return dockerx.ExecResult{}, nil
	}
	if err := newDumper(t, labels.DBMySQL, eng).Dump(context.Background(), "shop", io.Discard); err != nil {
		t.Fatal(err)
	}
	last := seen[len(seen)-1]
	if last[0] != "mysqldump" || last[1] == "--version" {
		t.Errorf("final cmd = %v, want a mysqldump dump", last)
	}
}

func TestNoClientBinary(t *testing.T) {
	eng := newFake()
	eng.ExecFunc = func(string, []string, []string, io.Reader, io.Writer) (dockerx.ExecResult, error) {
		return dockerx.ExecResult{ExitCode: 1}, nil
	}
	err := newDumper(t, labels.DBMySQL, eng).Dump(context.Background(), "shop", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "mariadb-dump") || !strings.Contains(err.Error(), "mysqldump") {
		t.Errorf("err = %v", err)
	}
}

func TestMySQLListDatabasesFilters(t *testing.T) {
	eng := newFake()
	eng.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, out io.Writer) (dockerx.ExecResult, error) {
		if cmd[0] != "sh" {
			_, _ = io.WriteString(out, "information_schema\nshop\nmysql\nperformance_schema\nsys\nblog\n")
		}
		return dockerx.ExecResult{}, nil
	}
	got, err := newDumper(t, labels.DBMySQL, eng).ListDatabases(context.Background())
	if err != nil || strings.Join(got, ",") != "blog,shop" {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestPostgresListDatabasesFilters(t *testing.T) {
	eng := newFake()
	eng.ExecFunc = func(_ string, _ []string, _ []string, _ io.Reader, out io.Writer) (dockerx.ExecResult, error) {
		_, _ = io.WriteString(out, "postgres\nshop\ntemplate0\ntemplate1\nblog\n")
		return dockerx.ExecResult{}, nil
	}
	got, err := newDumper(t, labels.DBPostgres, eng).ListDatabases(context.Background())
	if err != nil || strings.Join(got, ",") != "blog,shop" {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestMySQLRestorePreservesCharset(t *testing.T) {
	eng := newFake()
	eng.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, out io.Writer) (dockerx.ExecResult, error) {
		if cmd[0] != "sh" && strings.Contains(strings.Join(cmd, " "), "information_schema.SCHEMATA") {
			_, _ = io.WriteString(out, "utf8mb4\tutf8mb4_unicode_ci\n")
		}
		return dockerx.ExecResult{}, nil
	}
	in := strings.NewReader("DUMP")
	if err := newDumper(t, labels.DBMySQL, eng).Restore(context.Background(), "shop", in); err != nil {
		t.Fatal(err)
	}
	var recreate []string
	for _, e := range eng.ExecLog() {
		if strings.Contains(strings.Join(e.Cmd, " "), "DROP DATABASE") {
			recreate = e.Cmd
		}
	}
	joined := strings.Join(recreate, " ")
	want := "DROP DATABASE IF EXISTS `shop`; CREATE DATABASE `shop` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
	if !strings.Contains(joined, want) {
		t.Errorf("recreate cmd = %q, want containing %q", joined, want)
	}
}

func TestMySQLRestorePipesDumpWithDB(t *testing.T) {
	eng := newFake()
	var got bytes.Buffer
	eng.ExecFunc = func(_ string, cmd, _ []string, in io.Reader, _ io.Writer) (dockerx.ExecResult, error) {
		if in != nil {
			_, _ = io.Copy(&got, in)
			if !strings.Contains(strings.Join(cmd, " "), "-D shop") {
				t.Errorf("import cmd lacks -D shop: %v", cmd)
			}
		}
		return dockerx.ExecResult{}, nil
	}
	if err := newDumper(t, labels.DBMySQL, eng).Restore(context.Background(), "shop", strings.NewReader("DUMP")); err != nil {
		t.Fatal(err)
	}
	if got.String() != "DUMP" {
		t.Errorf("piped %q", got.String())
	}
}

func TestGlobalsAndExt(t *testing.T) {
	m := newDumper(t, labels.DBMySQL, newFake())
	ok, err := m.Globals(context.Background(), io.Discard)
	if ok || err != nil {
		t.Errorf("mysql Globals = %v, %v; want false, nil", ok, err)
	}
	if err := m.RestoreGlobals(context.Background(), strings.NewReader("")); err != nil {
		t.Errorf("mysql RestoreGlobals: %v", err)
	}
	if m.Ext() != ".sql" || newDumper(t, labels.DBPostgres, newFake()).Ext() != ".dump" {
		t.Error("wrong Ext")
	}
	ok, err = newDumper(t, labels.DBPostgres, newFake()).Globals(context.Background(), io.Discard)
	if !ok || err != nil {
		t.Errorf("postgres Globals = %v, %v", ok, err)
	}
}

func TestStdinErrorReturned(t *testing.T) {
	boom := errors.New("boom")
	eng := newFake()
	eng.ExecFunc = func(string, []string, []string, io.Reader, io.Writer) (dockerx.ExecResult, error) {
		return dockerx.ExecResult{}, boom
	}
	err := newDumper(t, labels.DBPostgres, eng).Restore(context.Background(), "shop", strings.NewReader("x"))
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want wrapping boom", err)
	}
}

func TestNewUnknownKind(t *testing.T) {
	if _, err := dump.New("oracle", newFake(), "c1", dbcreds.Credentials{}); err == nil {
		t.Error("expected error")
	}
}

func TestPostgresRestoreDropsFirstWithoutClean(t *testing.T) {
	eng := newFake()
	if err := newDumper(t, labels.DBPostgres, eng).Restore(context.Background(), "shop", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	execs := eng.ExecLog()
	if len(execs) != 2 {
		t.Fatalf("execs = %d, want 2", len(execs))
	}
	first, second := strings.Join(execs[0].Cmd, " "), strings.Join(execs[1].Cmd, " ")
	if !strings.Contains(first, "pg_terminate_backend") || !strings.Contains(first, `DROP DATABASE IF EXISTS "shop"`) || !strings.Contains(first, "ON_ERROR_STOP=1") {
		t.Errorf("first = %s", first)
	}
	if !strings.HasPrefix(second, "pg_restore") || strings.Contains(second, "--clean") || !strings.Contains(second, "--create") {
		t.Errorf("second = %s", second)
	}
}

func TestPostgresRestoreStopsWhenDropFails(t *testing.T) {
	eng := newFake()
	eng.ExecFunc = func(string, []string, []string, io.Reader, io.Writer) (dockerx.ExecResult, error) {
		return dockerx.ExecResult{ExitCode: 1, Stderr: "cannot drop"}, nil
	}
	if err := newDumper(t, labels.DBPostgres, eng).Restore(context.Background(), "shop", strings.NewReader("x")); err == nil {
		t.Fatal("expected error")
	}
	if n := len(eng.ExecLog()); n != 1 {
		t.Errorf("execs = %d, want 1 (no pg_restore)", n)
	}
}

func TestMySQLRestoreKillsSessionsAndSetsLockTimeout(t *testing.T) {
	eng := newFake()
	eng.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, out io.Writer) (dockerx.ExecResult, error) {
		if strings.Contains(strings.Join(cmd, " "), "information_schema.PROCESSLIST") {
			_, _ = io.WriteString(out, "41\n42\n")
		}
		return dockerx.ExecResult{}, nil
	}
	if err := newDumper(t, labels.DBMySQL, eng).Restore(context.Background(), "shop", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, e := range eng.ExecLog() {
		all = append(all, strings.Join(e.Cmd, " "))
	}
	j := strings.Join(all, "\n")
	for _, w := range []string{"KILL 41", "KILL 42", "SET SESSION lock_wait_timeout=60; DROP DATABASE"} {
		if !strings.Contains(j, w) {
			t.Errorf("missing %q in\n%s", w, j)
		}
	}
	if strings.Index(j, "KILL 42") > strings.Index(j, "DROP DATABASE") {
		t.Error("KILL after DROP")
	}
}
