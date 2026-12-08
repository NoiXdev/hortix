//go:build integration

package dump_test

import (
	"context"
	"errors"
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

// TestPostgresRestorePrecheckRoles checks the precheck against real roles: a
// database owner without CREATEDB would lose its database in a restore.
func TestPostgresRestorePrecheckRoles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ctr, err := testcontainers.Run(ctx, "postgres:17",
		testcontainers.WithEnv(map[string]string{"POSTGRES_PASSWORD": itPassword}),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(3*time.Minute)),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	id := ctr.GetContainerID()
	eng, err := dockerx.NewMoby("")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE ROLE owner LOGIN PASSWORD 'pw'",
		"CREATE DATABASE shop OWNER owner",
		"CREATE ROLE creator LOGIN CREATEDB PASSWORD 'pw'",
	} {
		res, err := eng.Exec(ctx, id, []string{"psql", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-c", stmt}, nil, nil, nil)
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
		t.Run(tt.user, func(t *testing.T) {
			d, err := dump.New(labels.DBPostgres, eng, id, dbcreds.Credentials{User: tt.user, Password: "pw"})
			if err != nil {
				t.Fatal(err)
			}
			err = d.RestorePrecheck(ctx)
			if errors.Is(err, dump.ErrCannotCreateDatabase) != tt.cannot {
				t.Fatalf("err = %v, want cannot=%v", err, tt.cannot)
			}
			if tt.cannot && !strings.Contains(err.Error(), "user owner can neither create databases nor is superuser") {
				t.Errorf("err = %v", err)
			}
			if !tt.cannot && err != nil {
				t.Errorf("err = %v", err)
			}
		})
	}
}
