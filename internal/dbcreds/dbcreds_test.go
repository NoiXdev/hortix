package dbcreds_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/labels"
)

const noCreds = "no database credentials found (checked: MYSQL_ROOT_PASSWORD, MARIADB_ROOT_PASSWORD, MYSQL_USER/MYSQL_PASSWORD, MARIADB_USER/MARIADB_PASSWORD)"

func TestResolve(t *testing.T) {
	my := labels.DBSpec{Kind: labels.DBMySQL}
	pg := labels.DBSpec{Kind: labels.DBPostgres}
	tests := []struct {
		name    string
		env     []string
		running bool
		db      labels.DBSpec
		lookup  dbcreds.Lookup
		want    dbcreds.Credentials
		wantErr string
		secret  string
	}{
		{"mariadb root", []string{"MARIADB_ROOT_PASSWORD=p w$\"x"}, true, my, nil, dbcreds.Credentials{User: "root", Password: `p w$"x`}, "", ""},
		{"mysql user", []string{"MYSQL_USER=app", "MYSQL_PASSWORD=s"}, true, my, nil, dbcreds.Credentials{User: "app", Password: "s"}, "", ""},
		{"mariadb user", []string{"MARIADB_USER=app", "MARIADB_PASSWORD=s"}, true, my, nil, dbcreds.Credentials{User: "app", Password: "s"}, "", ""},
		{"root file", []string{"MYSQL_ROOT_PASSWORD_FILE=/run/secrets/db"}, true, my, nil, dbcreds.Credentials{User: "root", Password: "filepw"}, "", ""},
		{"file needs running", []string{"MYSQL_ROOT_PASSWORD_FILE=/run/secrets/db"}, false, my, nil, dbcreds.Credentials{}, "must be running", "filepw"},
		{"file missing", []string{"MYSQL_ROOT_PASSWORD_FILE=/missing"}, true, my, nil, dbcreds.Credentials{}, "MYSQL_ROOT_PASSWORD_FILE", ""},
		{"postgres default user", []string{"POSTGRES_PASSWORD=s"}, true, pg, nil, dbcreds.Credentials{User: "postgres", Password: "s"}, "", ""},
		{"postgres user", []string{"POSTGRES_USER=bob", "POSTGRES_PASSWORD=s"}, true, pg, nil, dbcreds.Credentials{User: "bob", Password: "s"}, "", ""},
		{"postgres password file", []string{"POSTGRES_PASSWORD_FILE=/run/secrets/db"}, true, pg, nil, dbcreds.Credentials{User: "postgres", Password: "filepw"}, "", ""},
		{"postgres user file needs running", []string{"POSTGRES_USER_FILE=/run/secrets/u", "POSTGRES_PASSWORD=s"}, false, pg, nil, dbcreds.Credentials{}, "must be running", ""},
		{"postgres user file fails", []string{"POSTGRES_USER_FILE=/missing", "POSTGRES_PASSWORD=s"}, true, pg, nil, dbcreds.Credentials{}, "POSTGRES_USER_FILE", ""},
		{"password env, user file fails", []string{"POSTGRES_USER_FILE=/missing", "DB_PASS=s"}, true,
			labels.DBSpec{Kind: labels.DBPostgres, PasswordEnv: "DB_PASS"}, nil, dbcreds.Credentials{}, "POSTGRES_USER_FILE", ""},
		{"password env overrides", []string{"MYSQL_ROOT_PASSWORD=root", "DB_PASS=custom"}, true,
			labels.DBSpec{Kind: labels.DBMySQL, PasswordEnv: "DB_PASS"}, nil, dbcreds.Credentials{User: "root", Password: "custom"}, "", ""},
		{"user env", []string{"DB_U=carol", "DB_PASS=custom"}, true,
			labels.DBSpec{Kind: labels.DBMySQL, UserEnv: "DB_U", PasswordEnv: "DB_PASS"}, nil, dbcreds.Credentials{User: "carol", Password: "custom"}, "", ""},
		{"literal user wins", []string{"DB_U=carol", "MYSQL_ROOT_PASSWORD=rootpw"}, true,
			labels.DBSpec{Kind: labels.DBMySQL, User: "dave", UserEnv: "DB_U"}, nil, dbcreds.Credentials{User: "dave", Password: "rootpw"}, "", ""},
		{"password env missing", []string{"MYSQL_ROOT_PASSWORD=rootpw"}, true,
			labels.DBSpec{Kind: labels.DBMySQL, PasswordEnv: "NOPE"}, nil, dbcreds.Credentials{}, "NOPE", "rootpw"},
		{"credential without hub", nil, true, labels.DBSpec{Kind: labels.DBMySQL, Credential: "shop-db"}, nil, dbcreds.Credentials{}, `credential "shop-db" needs a hub`, ""},
		{"credential via lookup", nil, true, labels.DBSpec{Kind: labels.DBMySQL, Credential: "shop-db"},
			func(_ context.Context, job, name string) (dbcreds.Credentials, error) {
				if job != "shop" || name != "shop-db" {
					return dbcreds.Credentials{}, errors.New("wrong job or name")
				}
				return dbcreds.Credentials{User: "hub", Password: "hubpw"}, nil
			}, dbcreds.Credentials{User: "hub", Password: "hubpw"}, "", ""},
		{"credential lookup error", nil, true, labels.DBSpec{Kind: labels.DBMySQL, Credential: "shop-db"},
			func(context.Context, string, string) (dbcreds.Credentials, error) {
				return dbcreds.Credentials{}, errors.New("denied")
			},
			dbcreds.Credentials{}, `credential "shop-db"`, ""},
		{"nothing found mysql", []string{"UNRELATED=1"}, true, my, nil, dbcreds.Credentials{}, noCreds, ""},
		{"nothing found postgres", nil, true, pg, nil, dbcreds.Credentials{}, "no database credentials found", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := dockerx.Container{ID: "c1", Name: "db", Env: tc.env, Running: tc.running}
			eng := dockerxfake.New(c)
			eng.ExecFunc = func(_ string, cmd, _ []string, _ io.Reader, out io.Writer) (dockerx.ExecResult, error) {
				if len(cmd) == 2 && cmd[0] == "cat" && cmd[1] == "/run/secrets/db" {
					_, _ = io.WriteString(out, "filepw\n")
					return dockerx.ExecResult{}, nil
				}
				return dockerx.ExecResult{ExitCode: 1, Stderr: "no such file"}, nil
			}
			got, err := dbcreds.Resolve(context.Background(), eng, c, "shop", tc.db, tc.lookup)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				for _, s := range []string{tc.secret, "rootpw", "hubpw", "filepw"} {
					if s != "" && strings.Contains(err.Error(), s) {
						t.Fatalf("error leaks secret %q: %v", s, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestResolveFileUsesCat(t *testing.T) {
	c := dockerx.Container{ID: "c1", Name: "db", Running: true, Env: []string{"MYSQL_ROOT_PASSWORD_FILE=/run/secrets/db"}}
	eng := dockerxfake.New(c)
	eng.ExecFunc = func(_ string, _, _ []string, _ io.Reader, out io.Writer) (dockerx.ExecResult, error) {
		_, _ = io.WriteString(out, "pw\r\n")
		return dockerx.ExecResult{}, nil
	}
	got, err := dbcreds.Resolve(context.Background(), eng, c, "shop", labels.DBSpec{Kind: labels.DBMySQL}, nil)
	if err != nil || got.Password != "pw" {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if ex := eng.ExecLog(); len(ex) != 1 || strings.Join(ex[0].Cmd, " ") != "cat /run/secrets/db" {
		t.Fatalf("execs = %+v", ex)
	}
}
