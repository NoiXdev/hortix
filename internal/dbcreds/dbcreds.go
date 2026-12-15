// Package dbcreds resolves database credentials for a labeled container.
package dbcreds

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/labels"
)

// Credentials are database login details. Never log or wrap the Password.
type Credentials struct{ User, Password string }

// Lookup resolves a named hub credential for the job that asks for it; nil
// in CLI mode. It refuses a credential that is not released to the job.
type Lookup func(ctx context.Context, job, name string) (Credentials, error)

// Resolve finds credentials for container c of job: hub credential, then
// explicit label settings, then image conventions. Errors never contain
// secret values.
func Resolve(ctx context.Context, eng dockerx.Engine, c dockerx.Container, job string, db labels.DBSpec, lookup Lookup) (Credentials, error) {
	if db.Credential != "" {
		if lookup == nil {
			return Credentials{}, fmt.Errorf("credential %q needs a hub", db.Credential)
		}
		cr, err := lookup(ctx, job, db.Credential)
		if err != nil {
			return Credentials{}, fmt.Errorf("look up credential %q: %w", db.Credential, err)
		}
		return cr, nil
	}

	r := resolver{ctx: ctx, eng: eng, c: c}
	if db.User == "" && db.UserEnv == "" && db.PasswordEnv == "" {
		return r.conventions(db.Kind)
	}

	var cr Credentials
	switch {
	case db.User != "":
		cr.User = db.User
	case db.UserEnv != "":
		v, ok, err := r.value(db.UserEnv)
		if err != nil {
			return Credentials{}, err
		}
		if !ok {
			return Credentials{}, fmt.Errorf("user environment variable %s is not set in the container", db.UserEnv)
		}
		cr.User = v
	}
	if db.PasswordEnv != "" {
		v, ok, err := r.value(db.PasswordEnv)
		if err != nil {
			return Credentials{}, err
		}
		if !ok {
			return Credentials{}, fmt.Errorf("password environment variable %s is not set in the container", db.PasswordEnv)
		}
		cr.Password = v
		if cr.User == "" {
			u, err := r.conventionUser(db.Kind)
			if err != nil {
				return Credentials{}, err
			}
			cr.User = u
		}
		return cr, nil
	}
	conv, err := r.conventions(db.Kind)
	if err != nil {
		return Credentials{}, err
	}
	cr.Password = conv.Password
	return cr, nil
}

type resolver struct {
	ctx context.Context
	eng dockerx.Engine
	c   dockerx.Container
}

// value returns the container env var name, or the content of the file named
// by name_FILE.
func (r resolver) value(name string) (string, bool, error) {
	if v, ok := r.env(name); ok {
		return v, true, nil
	}
	file, ok := r.env(name + "_FILE")
	if !ok {
		return "", false, nil
	}
	if !r.c.Running {
		return "", false, fmt.Errorf("%s_FILE must be read from the container: the container must be running", name)
	}
	var buf bytes.Buffer
	res, err := r.eng.Exec(r.ctx, r.c.ID, []string{"cat", file}, nil, nil, &buf)
	if errors.Is(err, dockerx.ErrNotRunning) {
		return "", false, fmt.Errorf("%s_FILE must be read from the container: the container must be running", name)
	}
	if err != nil {
		return "", false, fmt.Errorf("read %s_FILE: %w", name, err)
	}
	if res.ExitCode != 0 {
		return "", false, fmt.Errorf("read %s_FILE: command exited with code %d", name, res.ExitCode)
	}
	return strings.TrimRight(buf.String(), "\r\n"), true, nil
}

func (r resolver) env(name string) (string, bool) {
	for _, kv := range r.c.Env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

// conventionUser returns the image's default user; it falls back to the
// engine default only when the variable is absent, never on a read error.
func (r resolver) conventionUser(kind labels.DBKind) (string, error) {
	if kind != labels.DBPostgres {
		return "root", nil
	}
	v, ok, err := r.value("POSTGRES_USER")
	if err != nil {
		return "", err
	}
	if !ok || v == "" {
		return "postgres", nil
	}
	return v, nil
}

func (r resolver) conventions(kind labels.DBKind) (Credentials, error) {
	if kind == labels.DBPostgres {
		user, err := r.conventionUser(kind)
		if err != nil {
			return Credentials{}, err
		}
		pw, ok, err := r.value("POSTGRES_PASSWORD")
		if err != nil {
			return Credentials{}, err
		}
		if !ok {
			return Credentials{}, errors.New("no database credentials found (checked: POSTGRES_PASSWORD)")
		}
		return Credentials{User: user, Password: pw}, nil
	}

	for _, name := range []string{"MYSQL_ROOT_PASSWORD", "MARIADB_ROOT_PASSWORD"} {
		pw, ok, err := r.value(name)
		if err != nil {
			return Credentials{}, err
		}
		if ok {
			return Credentials{User: "root", Password: pw}, nil
		}
	}
	for _, p := range [][2]string{{"MYSQL_USER", "MYSQL_PASSWORD"}, {"MARIADB_USER", "MARIADB_PASSWORD"}} {
		user, uok, err := r.value(p[0])
		if err != nil {
			return Credentials{}, err
		}
		pw, pok, err := r.value(p[1])
		if err != nil {
			return Credentials{}, err
		}
		if uok && pok {
			return Credentials{User: user, Password: pw}, nil
		}
	}
	return Credentials{}, errors.New("no database credentials found (checked: MYSQL_ROOT_PASSWORD, MARIADB_ROOT_PASSWORD, MYSQL_USER/MYSQL_PASSWORD, MARIADB_USER/MARIADB_PASSWORD)")
}
