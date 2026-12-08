package dump

import (
	"context"
	"io"
	"slices"
)

// postgres drives pg_dump/pg_dumpall/pg_restore/psql over the default socket.
type postgres struct{ *base }

var systemDatabases = []string{"template0", "template1", "postgres"}

func (p *postgres) Ext() string { return ".dump" }

func (p *postgres) env() []string { return []string{"PGPASSWORD=" + p.cred.Password} }

func (p *postgres) cmd(bin string, args ...string) []string {
	return append(append([]string{bin}, userArgs("-U", p.cred.User)...), args...)
}

func (p *postgres) ListDatabases(ctx context.Context) ([]string, error) {
	out, err := p.output(ctx, "list", p.cmd("psql", "-d", "postgres", "-At", "-c",
		"SELECT datname FROM pg_database WHERE datallowconn ORDER BY datname"), p.env())
	if err != nil {
		return nil, err
	}
	var dbs []string
	for _, n := range lines(out) {
		if !slices.Contains(systemDatabases, n) {
			dbs = append(dbs, n)
		}
	}
	slices.Sort(dbs)
	return dbs, nil
}

// Dump writes a custom-format dump (pg_dump -Fc).
func (p *postgres) Dump(ctx context.Context, db string, w io.Writer) error {
	if err := validateName(db); err != nil {
		return err
	}
	return p.run(ctx, "dump", db, p.cmd("pg_dump", "-Fc", "-d", db), p.env(), nil, w)
}

// Globals writes roles and tablespaces (pg_dumpall --globals-only).
func (p *postgres) Globals(ctx context.Context, w io.Writer) (bool, error) {
	if err := p.run(ctx, "globals dump", "", p.cmd("pg_dumpall", "--globals-only"), p.env(), nil, w); err != nil {
		return false, err
	}
	return true, nil
}

// Restore drops and recreates db from the dump (--clean --create). It
// connects to template1, so the target database needs no open connections.
func (p *postgres) Restore(ctx context.Context, db string, r io.Reader) error {
	if err := validateName(db); err != nil {
		return err
	}
	cmd := p.cmd("pg_restore", "--clean", "--create", "--if-exists", "-d", "template1")
	return p.run(ctx, "restore", db, cmd, p.env(), r, io.Discard)
}

// RestoreGlobals replays the globals with ON_ERROR_STOP=0: roles that already
// exist (at least the superuser) fail their CREATE ROLE, which must not abort
// the restore; psql then still exits 0.
func (p *postgres) RestoreGlobals(ctx context.Context, r io.Reader) error {
	cmd := p.cmd("psql", "-d", "postgres", "-v", "ON_ERROR_STOP=0")
	return p.run(ctx, "globals restore", "", cmd, p.env(), r, io.Discard)
}
