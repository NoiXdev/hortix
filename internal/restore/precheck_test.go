package restore_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/restore"
)

// answerPrecheck answers the Postgres restore precheck with ok ("t"/"f").
func answerPrecheck(cmd []string, stdout io.Writer, ok string) bool {
	if !strings.Contains(strings.Join(cmd, " "), "rolcreatedb") {
		return false
	}
	_, _ = io.WriteString(stdout, "app|"+ok+"\n")
	return true
}

func TestExecuteDatabasePrecheckFailureChangesNothing(t *testing.T) {
	items := append([]item{
		{entry: archive.Entry{Kind: archive.KindDB, Service: "db", Name: "shop", Path: archive.DBPath("db", "shop", ".dump")}, file: "DUMP"},
	}, filesItems()...)
	fx := newFixture(t, items, appContainer(), dbContainer("postgres"))
	fx.f.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		answerPrecheck(cmd, stdout, "f")
		return dockerx.ExecResult{}, nil
	}
	err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
	want := "user app can neither create databases nor is superuser; the restore would drop shop and fail"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want containing %q", err, want)
	}
	for _, c := range fx.calls() {
		if c != "exec shop-db" {
			t.Errorf("precheck failure changed something: %v", fx.calls())
			break
		}
	}
	for _, e := range fx.f.ExecLog() {
		if !strings.Contains(strings.Join(e.Cmd, " "), "rolcreatedb") {
			t.Errorf("unexpected exec %q", e.Cmd)
		}
	}
}

func TestExecuteGlobalsOnlySkipsPrecheck(t *testing.T) {
	items := []item{{entry: archive.Entry{Kind: archive.KindDBGlobals, Service: "db", Name: "_globals", Path: archive.GlobalsPath("db")}, file: "CREATE ROLE x;\n"}}
	fx := newFixture(t, items, appContainer(), dbContainer("postgres"))
	asked := false
	fx.f.ExecFunc = func(_ string, cmd, _ []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
		asked = asked || answerPrecheck(cmd, stdout, "f")
		if stdin != nil {
			_, _ = io.Copy(io.Discard, stdin)
		}
		return dockerx.ExecResult{}, nil
	}
	must(t, fx.execute(context.Background(), fx.plan(restore.Selection{All: true, IncludeGlobals: true})))
	if asked {
		t.Error("precheck ran although no database is dropped")
	}
}

func TestPreflightMissingDestination(t *testing.T) {
	tests := []struct {
		name   string
		mounts []dockerx.Mount // the app container's mounts when the restore runs
		want   string
	}{
		{
			name:   "volume destination gone",
			mounts: []dockerx.Mount{{Type: "bind", Source: "/srv/storage", Destination: "/var/www/storage"}},
			want:   "destination /var/www/uploads no longer exists in shop-app",
		},
		{
			name:   "path not covered by any mount",
			mounts: []dockerx.Mount{{Type: "volume", Name: "shop_uploads", Destination: "/var/www/uploads"}},
			want:   "destination /var/www/storage no longer exists in shop-app",
		},
		{
			name: "sibling with a common string prefix does not cover the path",
			mounts: []dockerx.Mount{
				{Type: "volume", Name: "shop_uploads", Destination: "/var/www/uploads"},
				{Type: "bind", Source: "/srv/s", Destination: "/var/www/stor"},
			},
			want: "destination /var/www/storage no longer exists in shop-app",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, filesItems(), appContainer())
			fx.f.Containers[0].Mounts = tt.mounts
			err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true}))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if got := fx.calls(); len(got) != 0 {
				t.Errorf("preflight changed something: %v", got)
			}
			if len(fx.helpers) != 0 {
				t.Errorf("helper ran: %v", fx.helpers)
			}
		})
	}
}

func TestPreflightPathBelowMountPasses(t *testing.T) {
	items := []item{{
		entry: archive.Entry{Kind: archive.KindPath, Service: "app", Name: "/var/www/storage/sub", Path: archive.PathPath("app", "/var/www/storage/sub")},
		tree:  map[string]string{"c.txt": "C"},
	}}
	c := appContainer()
	c.Labels["hortix.paths"] = "/var/www/storage/sub"
	fx := newFixture(t, items, c)
	if err := fx.execute(context.Background(), fx.plan(restore.Selection{All: true})); err != nil {
		t.Fatalf("Execute: %v", err)
	}
}
