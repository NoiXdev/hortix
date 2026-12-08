package restore_test

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/restore"
)

// orderItems stores, in this archive order, a dump, a volume, the globals
// and a path: the restore order must not follow it.
func orderItems() []item {
	files := filesItems()
	return []item{
		{entry: archive.Entry{Kind: archive.KindDB, Service: "db", Name: "shop", Path: archive.DBPath("db", "shop", ".dump")}, file: "DUMP"},
		files[0],
		{entry: archive.Entry{Kind: archive.KindDBGlobals, Service: "db", Name: "_globals", Path: archive.GlobalsPath("db")}, file: "CREATE ROLE shop;\n"},
		files[1],
	}
}

// recordOrder logs globals, database imports and helper runs in order.
func recordOrder(fx *fixture, helperResult dockerx.ExecResult) *[]string {
	var order []string
	fx.f.ExecFunc = func(_ string, cmd, _ []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		if slices.Contains(cmd, "-c") && strings.Contains(strings.Join(cmd, " "), "rolcreatedb") {
			_, _ = io.WriteString(stdout, "t\n")
		}
		if stdin != nil {
			b, _ := io.ReadAll(stdin)
			switch cmd[0] {
			case "psql":
				order = append(order, "globals")
			case "pg_restore":
				order = append(order, "database "+string(b))
			}
		}
		return dockerx.ExecResult{}, nil
	}
	inner := fx.f.RunHelperFunc
	fx.f.RunHelperFunc = func(h dockerx.HelperSpec) (dockerx.ExecResult, error) {
		_, _ = inner(h)
		order = append(order, "files "+h.Cmd[slices.Index(h.Cmd, "--dest")+1])
		return helperResult, nil
	}
	return &order
}

func TestExecuteOrderGlobalsFilesDatabases(t *testing.T) {
	fx := newFixture(t, orderItems(), appContainer(), dbContainer("postgres"))
	order := recordOrder(fx, dockerx.ExecResult{})
	must(t, fx.execute(context.Background(), fx.plan(restore.Selection{All: true, IncludeGlobals: true})))
	want := []string{"globals", "files /var/www/uploads", "files /var/www/storage", "database DUMP"}
	if !slices.Equal(*order, want) {
		t.Errorf("order = %v\nwant    %v", *order, want)
	}
}

func TestExecuteFileFailureLeavesDatabasesUntouched(t *testing.T) {
	fx := newFixture(t, orderItems(), appContainer(), dbContainer("postgres"))
	order := recordOrder(fx, dockerx.ExecResult{ExitCode: 1, Stderr: "disk full"})
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v", err)
	}
	if want := []string{"files /var/www/uploads"}; !slices.Equal(*order, want) {
		t.Errorf("order = %v, want %v", *order, want)
	}
	for _, e := range fx.f.ExecLog() {
		if strings.Contains(strings.Join(e.Cmd, " "), "DROP DATABASE") {
			t.Errorf("database dropped after a file failure: %q", e.Cmd)
		}
	}
}
