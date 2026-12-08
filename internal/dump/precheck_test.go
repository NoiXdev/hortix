package dump_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dump"
	"github.com/noixdev/hortix/internal/labels"
)

func TestPostgresRestorePrecheck(t *testing.T) {
	tests := []struct {
		name    string
		user    string
		answer  string
		exit    int
		wantErr string
		cannot  bool
	}{
		{name: "superuser or createdb", user: "root", answer: "root|t\n"},
		{name: "neither", user: "app", answer: "app|f\n", wantErr: "user app can neither create databases nor is superuser", cannot: true},
		{name: "default user named by the server", answer: "postgres|f\n", wantErr: "user postgres can neither create databases nor is superuser", cannot: true},
		{name: "no answer", user: "app", answer: "", wantErr: "postgres restore check: unexpected answer"},
		{name: "query fails", user: "app", exit: 2, wantErr: "postgres restore check failed (exit 2)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eng := newFake()
			eng.ExecFunc = func(_ string, _, _ []string, _ io.Reader, out io.Writer) (dockerx.ExecResult, error) {
				_, _ = io.WriteString(out, tt.answer)
				return dockerx.ExecResult{ExitCode: tt.exit}, nil
			}
			d, err := dump.New(labels.DBPostgres, eng, "c1", dbcreds.Credentials{User: tt.user, Password: secret})
			if err != nil {
				t.Fatal(err)
			}
			err = d.RestorePrecheck(context.Background())
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("err = %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
			if errors.Is(err, dump.ErrCannotCreateDatabase) != tt.cannot {
				t.Errorf("errors.Is(ErrCannotCreateDatabase) = %v, want %v", !tt.cannot, tt.cannot)
			}
			execs := eng.ExecLog()
			if len(execs) != 1 {
				t.Fatalf("execs = %d, want 1", len(execs))
			}
			cmd := strings.Join(execs[0].Cmd, " ")
			if !strings.HasPrefix(cmd, "psql") || !strings.Contains(cmd, "rolsuper OR rolcreatedb") || !strings.Contains(cmd, "rolname = current_user") {
				t.Errorf("cmd = %s", cmd)
			}
			if strings.Contains(cmd, secret) || !slices.Contains(execs[0].Env, "PGPASSWORD="+secret) {
				t.Errorf("password handling: cmd %q env %q", execs[0].Cmd, execs[0].Env)
			}
		})
	}
}

func TestMySQLRestorePrecheckIsNoop(t *testing.T) {
	eng := newFake()
	if err := newDumper(t, labels.DBMySQL, eng).RestorePrecheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(eng.ExecLog()); n != 0 {
		t.Errorf("execs = %d, want 0", n)
	}
}
