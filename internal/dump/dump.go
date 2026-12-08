// Package dump dumps and restores databases by running the database's own
// client tools inside its container via docker exec. Hortix ships no database
// clients; passwords travel only in the exec environment, never in argv.
package dump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"

	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/labels"
)

// Dumper dumps and restores the databases of one database container.
type Dumper interface {
	ListDatabases(ctx context.Context) ([]string, error)
	Dump(ctx context.Context, db string, w io.Writer) error
	// Globals writes cluster-wide objects (roles); false and nothing written for MySQL.
	Globals(ctx context.Context, w io.Writer) (bool, error)
	// Restore drops and recreates db, then imports the dump. Other sessions
	// connected to that database are terminated first. For Postgres the dump
	// must come from a database of the same name: pg_restore --create uses the
	// name embedded in the dump.
	Restore(ctx context.Context, db string, r io.Reader) error
	// RestorePrecheck fails when a Restore could not complete for reasons
	// known up front, before anything is dropped. Postgres: the user must be
	// a superuser or have CREATEDB, otherwise the database would be dropped
	// and not recreated (ErrCannotCreateDatabase). MySQL: no check.
	RestorePrecheck(ctx context.Context) error
	// RestoreGlobals replays a Globals dump. Statements that fail (for
	// example roles that already exist) do not abort the restore.
	RestoreGlobals(ctx context.Context, r io.Reader) error
	// Ext is the dump file extension: ".sql" (MySQL) or ".dump" (Postgres).
	Ext() string
}

// ErrCannotCreateDatabase is wrapped by RestorePrecheck when the user could
// drop a database but not create it again.
var ErrCannotCreateDatabase = errors.New("can neither create databases nor is superuser")

// New returns the Dumper for kind, running tools in container containerID.
func New(kind labels.DBKind, eng dockerx.Engine, containerID string, cred dbcreds.Credentials) (Dumper, error) {
	b := base{kind: kind, eng: eng, id: containerID, cred: cred, bins: map[string]string{}}
	switch kind {
	case labels.DBMySQL:
		return &mysql{base: &b}, nil
	case labels.DBPostgres:
		return &postgres{base: &b}, nil
	}
	return nil, fmt.Errorf("unsupported database kind %q", kind)
}

var dbNameRe = regexp.MustCompile(`^[A-Za-z0-9_$-]{1,64}$`)

func validateName(db string) error {
	if !dbNameRe.MatchString(db) {
		return fmt.Errorf("invalid database name %q", db)
	}
	return nil
}

// base holds what both dumpers share: exec plumbing, error shaping and the
// per-Dumper cache of probed client binaries.
type base struct {
	kind labels.DBKind
	eng  dockerx.Engine
	id   string
	cred dbcreds.Credentials

	mu   sync.Mutex
	bins map[string]string // first candidate -> resolved binary
}

// run executes cmd and turns a non-zero exit into the standard error. op is
// e.g. "dump"; db is empty for cluster-wide operations.
func (b *base) run(ctx context.Context, op, db string, cmd, env []string, stdin io.Reader, stdout io.Writer) error {
	res, err := b.eng.Exec(ctx, b.id, cmd, env, stdin, stdout)
	if err != nil {
		return fmt.Errorf("%s: %w", b.what(op, db), err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("%s failed (exit %d): %s", b.what(op, db), res.ExitCode, b.scrub(strings.TrimSpace(res.Stderr)))
	}
	return nil
}

func (b *base) what(op, db string) string {
	if db == "" {
		return fmt.Sprintf("%s %s", b.kind, op)
	}
	return fmt.Sprintf("%s %s of %q", b.kind, op, db)
}

// scrub removes the password from text; defence in depth, it should never appear.
func (b *base) scrub(s string) string {
	if b.cred.Password == "" {
		return s
	}
	return strings.ReplaceAll(s, b.cred.Password, "***")
}

// output runs cmd and returns its stdout.
func (b *base) output(ctx context.Context, op string, cmd, env []string) (string, error) {
	var out bytes.Buffer
	if err := b.run(ctx, op, "", cmd, env, nil, &out); err != nil {
		return "", err
	}
	return out.String(), nil
}

// binary returns the first of candidates present in the container, probed
// once per Dumper. It uses `sh -c 'command -v X'`; when the container has no
// shell it falls back to running `X --version`.
func (b *base) binary(ctx context.Context, candidates ...string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if bin, ok := b.bins[candidates[0]]; ok {
		return bin, nil
	}
	shell := true
	for _, c := range candidates {
		found := false
		if shell {
			res, err := b.eng.Exec(ctx, b.id, []string{"sh", "-c", "command -v " + c}, nil, nil, io.Discard)
			if err != nil {
				return "", fmt.Errorf("%s: probe %s: %w", b.kind, c, err)
			}
			if res.ExitCode == 126 || res.ExitCode == 127 {
				shell = false // no usable shell in this container
			} else {
				found = res.ExitCode == 0
			}
		}
		if !shell {
			res, err := b.eng.Exec(ctx, b.id, []string{c, "--version"}, nil, nil, io.Discard)
			if err != nil {
				return "", fmt.Errorf("%s: probe %s: %w", b.kind, c, err)
			}
			found = res.ExitCode == 0
		}
		if found {
			b.bins[candidates[0]] = c
			return c, nil
		}
	}
	return "", fmt.Errorf("%s: none of %s found in the container", b.kind, strings.Join(candidates, ", "))
}

func userArgs(flag, user string) []string {
	if user == "" {
		return nil
	}
	return []string{flag, user}
}

func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
