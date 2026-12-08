//go:build integration

package dump_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dump"
	"github.com/noixdev/hortix/internal/labels"
)

// checkRestorePrecheck runs the precheck against real roles in the Postgres
// container id: a database owner without CREATEDB would lose its database in
// a restore.
func checkRestorePrecheck(ctx context.Context, t *testing.T, eng dockerx.Engine, id string) {
	t.Helper()
	for _, stmt := range []string{
		"CREATE ROLE owner LOGIN PASSWORD 'pw'",
		"CREATE DATABASE owned OWNER owner",
		"CREATE ROLE creator LOGIN CREATEDB PASSWORD 'pw'",
	} {
		res, err := eng.Exec(ctx, id, []string{"psql", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-c", stmt}, []string{"PGPASSWORD=" + itPassword}, nil, nil)
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("setup %q: %v %+v", stmt, err, res)
		}
	}
	tests := []struct {
		user   string
		cannot bool
	}{
		{"postgres", false},
		{"creator", false},
		{"owner", true},
	}
	for _, tt := range tests {
		d, err := dump.New(labels.DBPostgres, eng, id, dbcreds.Credentials{User: tt.user, Password: "pw"})
		if err != nil {
			t.Fatal(err)
		}
		err = d.RestorePrecheck(ctx)
		if errors.Is(err, dump.ErrCannotCreateDatabase) != tt.cannot {
			t.Errorf("precheck as %s = %v, want cannot=%v", tt.user, err, tt.cannot)
			continue
		}
		if tt.cannot && !strings.Contains(err.Error(), "user owner can neither create databases nor is superuser") {
			t.Errorf("precheck as owner = %v", err)
		}
		if !tt.cannot && err != nil {
			t.Errorf("precheck as %s = %v", tt.user, err)
		}
	}
}
