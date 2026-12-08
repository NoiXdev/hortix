//go:build integration

package dump_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dump"
	"github.com/noixdev/hortix/internal/labels"
)

// The official mysql image breaks on a single quote in MYSQL_ROOT_PASSWORD;
// the unit tests cover quotes in the password.
const itPassword = //nolint:gosec // test fixture
`s3cr3t pw"$x`

type dbCase struct {
	name  string
	image string
	kind  labels.DBKind
	env   map[string]string
	user  string
	wait  wait.Strategy
	// sql builds the setup command that runs a statement as the admin.
	sql func(stmt string, db string) []string
}

func mysqlCase(name, image, client string) dbCase {
	return dbCase{
		name: name, image: image, kind: labels.DBMySQL, user: "root",
		env:  map[string]string{"MYSQL_ROOT_PASSWORD": itPassword},
		wait: wait.ForLog(`port: 3306\s`).AsRegexp().WithStartupTimeout(3 * time.Minute),
		sql: func(stmt, db string) []string {
			c := []string{client, "-uroot", "-N", "-B"}
			if db != "" {
				c = append(c, "-D", db)
			}
			return append(c, "-e", stmt)
		},
	}
}

func TestDumpRoundTrip(t *testing.T) {
	pg := dbCase{
		name: "postgres17", image: "postgres:17", kind: labels.DBPostgres, user: "postgres",
		env:  map[string]string{"POSTGRES_PASSWORD": itPassword},
		wait: wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(3 * time.Minute),
		sql: func(stmt, db string) []string {
			if db == "" {
				db = "postgres"
			}
			return []string{"psql", "-U", "postgres", "-d", db, "-At", "-c", stmt}
		},
	}
	for _, tc := range []dbCase{mysqlCase("mariadb11", "mariadb:11", "mariadb"), mysqlCase("mysql84", "mysql:8.4", "mysql"), pg} {
		t.Run(tc.name, func(t *testing.T) { roundTrip(t, tc) })
	}
}

func roundTrip(t *testing.T, tc dbCase) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	ctr, err := testcontainers.Run(ctx, tc.image,
		testcontainers.WithEnv(tc.env),
		testcontainers.WithWaitStrategy(tc.wait),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start %s: %v", tc.image, err)
	}
	id := ctr.GetContainerID()

	eng, err := dockerx.NewMoby("")
	if err != nil {
		t.Fatalf("NewMoby: %v", err)
	}
	exec := func(stmt, db string) string {
		t.Helper()
		env := []string{"MYSQL_PWD=" + itPassword, "PGPASSWORD=" + itPassword}
		var out bytes.Buffer
		res, err := eng.Exec(ctx, id, tc.sql(stmt, db), env, nil, &out)
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("setup %q: %v exit=%d %s cmd=%q", stmt, err, res.ExitCode, res.Stderr, tc.sql(stmt, db))
		}
		return strings.TrimSpace(out.String())
	}
	for _, db := range []string{"shop", "blog"} {
		if tc.kind == labels.DBPostgres {
			exec(fmt.Sprintf("CREATE DATABASE %s", db), "")
		} else {
			exec(fmt.Sprintf("CREATE DATABASE `%s`", db), "")
		}
		exec("CREATE TABLE items (id INT PRIMARY KEY, name VARCHAR(20))", db)
		exec("INSERT INTO items VALUES (1, 'one')", db)
	}

	d, err := dump.New(tc.kind, eng, id, dbcreds.Credentials{User: tc.user, Password: itPassword})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RestorePrecheck(ctx); err != nil {
		t.Fatalf("RestorePrecheck as %s: %v", tc.user, err)
	}
	dbs, err := d.ListDatabases(ctx)
	if err != nil || !slices.Equal(dbs, []string{"blog", "shop"}) {
		t.Fatalf("ListDatabases = %v, %v", dbs, err)
	}

	var buf bytes.Buffer
	if err := d.Dump(ctx, "shop", &buf); err != nil {
		t.Fatalf("Dump: %v", err)
	}
	if buf.Len() == 0 {
		t.Fatal("empty dump")
	}
	exec("INSERT INTO items VALUES (2, 'two')", "shop")
	if got := exec("SELECT COUNT(*) FROM items", "shop"); got != "2" {
		t.Fatalf("count before restore = %s", got)
	}
	// Hold a session open on shop; Restore must terminate it. MySQL holds a
	// metadata lock through an open transaction that read the table.
	var sleepStmt string
	if tc.kind == labels.DBPostgres {
		sleepStmt = "SELECT pg_sleep(60)"
	} else {
		sleepStmt = "START TRANSACTION; SELECT * FROM items; SELECT SLEEP(60)"
	}
	holderDone := make(chan struct{})
	go func() {
		defer close(holderDone)
		_, _ = eng.Exec(ctx, id, tc.sql(sleepStmt, "shop"), []string{"MYSQL_PWD=" + itPassword, "PGPASSWORD=" + itPassword}, nil, io.Discard)
	}()
	time.Sleep(2 * time.Second)
	if err := d.Restore(ctx, "shop", bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := exec("SELECT COUNT(*) FROM items", "shop"); got != "1" {
		t.Errorf("count after restore = %s, want 1", got)
	}
	select {
	case <-holderDone:
	case <-time.After(20 * time.Second):
		t.Error("open session was not terminated by Restore")
	}
	if got := exec("SELECT COUNT(*) FROM items", "blog"); got != "1" {
		t.Errorf("blog count = %s, want 1 (untouched)", got)
	}

	var g bytes.Buffer
	ok, err := d.Globals(ctx, &g)
	if err != nil {
		t.Fatalf("Globals: %v", err)
	}
	if tc.kind == labels.DBPostgres {
		if !ok || !strings.Contains(g.String(), "CREATE ROLE") {
			t.Errorf("globals ok=%v, output lacks CREATE ROLE: %q", ok, g.String())
		}
		if err := d.RestoreGlobals(ctx, bytes.NewReader(g.Bytes())); err != nil {
			t.Errorf("RestoreGlobals with existing roles: %v", err)
		}
	} else if ok {
		t.Error("mysql Globals reported true")
	}

	// A failing dump must surface as an error that never leaks the password.
	// The official postgres image trusts local socket connections, so a wrong
	// password only fails for MySQL; a missing database fails for both.
	cred := dbcreds.Credentials{User: tc.user, Password: itPassword}
	target := "missing"
	if tc.kind == labels.DBMySQL {
		cred.Password = "wrong-password-xyz"
		target = "shop"
	}
	bad, _ := dump.New(tc.kind, eng, id, cred)
	err = bad.Dump(ctx, target, &bytes.Buffer{})
	if err == nil {
		t.Fatal("failing dump succeeded")
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("%s dump of %q failed (exit", tc.kind, target)) {
		t.Errorf("unexpected error format: %v", err)
	}
	if strings.Contains(err.Error(), "wrong-password-xyz") || strings.Contains(err.Error(), itPassword) {
		t.Errorf("password leaked: %v", err)
	}

	if tc.kind == labels.DBPostgres {
		checkRestorePrecheck(ctx, t, eng, id)
	}
}
