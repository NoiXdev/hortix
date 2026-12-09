// Package catalog is the hub's catalog: storage targets, backup policies,
// notification channels, database credentials, per-job policy assignments,
// the reconcile of the config-managed items and the effective policy pushed
// to each agent.
//
// Instants are stored as unix milliseconds UTC and booleans as 0/1. Secrets
// are sealed with secretbox under an AAD naming their row and field
// (target:<id>:access_key, target:<id>:secret_key, target:<id>:private_key,
// channel:<id>:password, channel:<id>:signing_secret, credential:<id>); they
// are write-only and never returned by Get or List.
//
// Items whose id comes from the config file are managed: they change only
// through Reconcile, and every other write returns ErrManaged.
package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/noixdev/hortix/internal/secretbox"
)

var (
	// ErrNotFound means the item does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalid means the input breaks a validation rule; the wrapping error
	// carries the details, never secret values.
	ErrInvalid = errors.New("invalid")
)

// ErrManaged rejects a change to an item that the config file manages, or a
// default change while the file claims the default. Path is the config file
// of the most recent Reconcile.
type ErrManaged struct{ Path string }

func (e ErrManaged) Error() string { return "managed by " + e.Path + "; change it there" }

// ErrInUse rejects a delete while other items still reference the item. Refs
// are sorted: policy names for a target; "default" and "<agent name>/<job>"
// for a policy or credential.
type ErrInUse struct{ Refs []string }

func (e ErrInUse) Error() string { return "in use by " + strings.Join(e.Refs, ", ") }

// fallbackPath names the config file in ErrManaged when Reconcile ran without
// a file path.
const fallbackPath = "the configuration file"

// Catalog stores the catalog in the hub database.
type Catalog struct {
	db  *sql.DB
	box *secretbox.Box
	now func() time.Time

	mu   sync.Mutex
	path string // config file of the most recent Reconcile
}

// New returns a Catalog over the hub database. Secrets are sealed with box.
func New(db *sql.DB, box *secretbox.Box, now func() time.Time) *Catalog {
	return &Catalog{db: db, box: box, now: now}
}

func (c *Catalog) managed() error {
	return ErrManaged{Path: c.ConfigPath()}
}

// ConfigPath names the config file of the most recent Reconcile, which also
// owns the managed users; before a Reconcile with a path it is a generic
// name.
func (c *Catalog) ConfigPath() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path == "" {
		return fallbackPath
	}
	return c.path
}

func (c *Catalog) setPath(p string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.path = p
}

// tx runs fn in one transaction, committing when fn returns nil. Inside fn
// use only the *sql.Tx.
func (c *Catalog) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

func (c *Catalog) seal(plain, aad string) ([]byte, error) {
	sealed, err := c.box.Seal([]byte(plain), []byte(aad))
	if err != nil {
		return nil, fmt.Errorf("seal secret: %w", err)
	}
	return sealed, nil
}

func (c *Catalog) open(sealed []byte, aad string) (string, error) {
	plain, err := c.box.Open(sealed, []byte(aad))
	if err != nil {
		return "", fmt.Errorf("open secret: %w", err)
	}
	return string(plain), nil
}

// resealIfChanged returns a new sealed value when plain differs from the
// stored one, or nil when it is unchanged. A stored value that no longer
// opens (for example after a master key change) counts as changed.
func (c *Catalog) resealIfChanged(stored []byte, plain, aad string) ([]byte, error) {
	if old, err := c.open(stored, aad); err == nil && old == plain {
		return nil, nil
	}
	return c.seal(plain, aad)
}

// invalid wraps validation errors in ErrInvalid.
func invalid(errs ...error) error {
	msgs := make([]string, len(errs))
	for i, e := range errs {
		msgs[i] = e.Error()
	}
	return fmt.Errorf("%w: %s", ErrInvalid, strings.Join(msgs, "; "))
}

func errTaken(field, value string) error {
	return invalid(fmt.Errorf("%s: %q is already used", field, value))
}

// nameFree fails with ErrInvalid naming field when another row already has
// the name. query counts the rows with name = ? AND id <> ?.
func nameFree(ctx context.Context, tx *sql.Tx, query, field, name, id string) error {
	var n int
	if err := tx.QueryRowContext(ctx, query, name, id).Scan(&n); err != nil {
		return fmt.Errorf("check name: %w", err)
	}
	if n > 0 {
		return errTaken(field, name)
	}
	return nil
}

// querier is satisfied by *sql.DB and *sql.Tx.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type scanner interface{ Scan(dest ...any) error }

// nullable binds a nil slice as SQL NULL.
func nullable(b []byte) any {
	if b == nil {
		return nil
	}
	return b
}

// nameOr returns name, or fallback when name is empty.
func nameOr(name, fallback string) string {
	if name == "" {
		return fallback
	}
	return name
}

func millis(t time.Time) int64 { return t.UTC().UnixMilli() }

func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sortedRefs sorts and de-duplicates refs; an empty result is nil.
func sortedRefs(refs []string) []string {
	sort.Strings(refs)
	out := refs[:0]
	for i, r := range refs {
		if i == 0 || r != refs[i-1] {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// queryStrings runs a query returning one string column.
func queryStrings(ctx context.Context, q querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	return out, nil
}
