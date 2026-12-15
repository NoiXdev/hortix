package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dump"
)

// run is the state of one Run. Members carry container environments (and
// creds passwords): never print or %v a member, a container or creds.
type run struct {
	eng  dockerx.Engine
	opts Options
	job  discovery.Job
	now  func() time.Time

	creds        map[int]dbcreds.Credentials // by member index
	seen         map[string]string           // entry path -> source description
	entries      []archive.Entry
	steps        []StepResult
	hooksStarted bool
}

// step runs fn as the named step unless ctx is already done. The returned
// error is prefixed with the step name; the step message is the bare error.
func (rn *run) step(ctx context.Context, name string, fn func() (string, error)) error {
	start := rn.now()
	msg, err := "", ctx.Err()
	if err == nil {
		msg, err = fn()
	}
	rn.record(name, start, msg, err)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (rn *run) record(name string, start time.Time, msg string, err error) {
	s := StepResult{Name: name, OK: err == nil, Message: msg, Duration: rn.now().Sub(start)}
	if err != nil {
		s.Message = err.Error()
	}
	rn.steps = append(rn.steps, s)
}

// prepare fails fast, before anything runs in a container: entry paths must
// be valid and unique, database containers running and their credentials
// resolvable.
func (rn *run) prepare(ctx context.Context) error {
	for _, m := range rn.job.Members {
		for _, v := range m.Volumes {
			if err := rn.claim(archive.VolumePath(m.ServiceKey, v.Label), m.ServiceKey+" volume "+v.Label); err != nil {
				return err
			}
		}
		for _, p := range m.Paths {
			if err := rn.claim(archive.PathPath(m.ServiceKey, p), m.ServiceKey+" path "+p); err != nil {
				return err
			}
		}
	}

	rn.creds = map[int]dbcreds.Credentials{}
	var errs []error
	for i, m := range rn.job.Members {
		if m.Spec.DB == nil {
			continue
		}
		start := rn.now()
		cred, err := rn.resolve(ctx, m)
		if err != nil {
			name := "dump " + m.ServiceKey
			rn.record(name, start, "", err)
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		rn.creds[i] = cred
	}
	return errors.Join(errs...)
}

func (rn *run) resolve(ctx context.Context, m discovery.Member) (dbcreds.Credentials, error) {
	if !m.Container.Running {
		return dbcreds.Credentials{}, fmt.Errorf("database container %s is not running", m.Container.Name)
	}
	cred, err := dbcreds.Resolve(ctx, rn.eng, m.Container, m.Spec.Job, *m.Spec.DB, rn.opts.Lookup)
	if err != nil {
		return dbcreds.Credentials{}, fmt.Errorf("resolve credentials for %s: %w", m.Container.Name, err)
	}
	return cred, nil
}

// claim reserves an archive entry path for one source. Different sources can
// map to the same path (PathPath turns "/a__b" and "/a/b" into the same name).
func (rn *run) claim(p, source string) error {
	if !validEntryPath(p) {
		return fmt.Errorf("%s cannot be stored: invalid archive path %q", source, p)
	}
	if prev, ok := rn.seen[p]; ok {
		return fmt.Errorf("%s and %s both map to archive path %q", prev, source, p)
	}
	rn.seen[p] = source
	return nil
}

func validEntryPath(p string) bool {
	comps := strings.Split(p, "/")
	for _, c := range comps {
		if c == "" || c == "." || c == ".." {
			return false
		}
	}
	return len(comps) == 3
}

func (rn *run) preHooks(ctx context.Context) error {
	rn.hooksStarted = true
	env := []string{"HORTIX_JOB=" + rn.job.Name}
	for _, m := range rn.job.Members {
		if m.Spec.Pre == "" {
			continue
		}
		if err := rn.hook(ctx, m, "pre", m.Spec.Pre, env); err != nil {
			return err
		}
	}
	return nil
}

// postHooks runs every post hook on its own fresh context; failures are
// recorded as steps only.
func (rn *run) postHooks(ctx context.Context, success bool) {
	status := "failure"
	if success {
		status = "success"
	}
	env := []string{"HORTIX_JOB=" + rn.job.Name, "HORTIX_STATUS=" + status}
	for _, m := range rn.job.Members {
		if m.Spec.Post == "" {
			continue
		}
		hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postHookTimeout)
		_ = rn.hook(hctx, m, "post", m.Spec.Post, env)
		cancel()
	}
}

// hook runs a hortix.pre/hortix.post shell command. Its output is discarded:
// it may contain the container's secrets.
func (rn *run) hook(ctx context.Context, m discovery.Member, kind, cmd string, env []string) error {
	return rn.step(ctx, kind+" "+m.ServiceKey, func() (string, error) {
		res, err := rn.eng.Exec(ctx, m.Container.ID, []string{"sh", "-c", cmd}, env, nil, io.Discard)
		if err != nil {
			return "", fmt.Errorf("%s hook in %s: %w", kind, m.Container.Name, err)
		}
		if res.ExitCode != 0 {
			return "", fmt.Errorf("%s hook in %s exited with code %d", kind, m.Container.Name, res.ExitCode)
		}
		return "", nil
	})
}

func (rn *run) dumps(ctx context.Context, w *archive.Writer) error {
	for i, m := range rn.job.Members {
		if m.Spec.DB == nil {
			continue
		}
		if err := rn.dumpMember(ctx, w, m, rn.creds[i]); err != nil {
			return err
		}
	}
	return nil
}

func (rn *run) dumpMember(ctx context.Context, w *archive.Writer, m discovery.Member, cred dbcreds.Credentials) error {
	kind := m.Spec.DB.Kind
	d, err := dump.New(kind, rn.eng, m.Container.ID, cred)
	if err != nil {
		return rn.step(ctx, "dump "+m.ServiceKey, func() (string, error) { return "", err })
	}
	dbs := m.Spec.DB.Databases
	if len(dbs) == 0 {
		err := rn.step(ctx, "dump "+m.ServiceKey, func() (string, error) {
			listed, err := d.ListDatabases(ctx)
			if err != nil {
				return "", rn.dbError(m, fmt.Errorf("list databases: %w", err))
			}
			dbs = listed
			return fmt.Sprintf("%d databases", len(listed)), nil
		})
		if err != nil {
			return err
		}
	}

	base := archive.Entry{Service: m.ServiceKey, Image: m.Container.Image, DBKind: string(kind)}
	for _, db := range dbs {
		e := base
		e.Kind, e.Name, e.Path = archive.KindDB, db, archive.DBPath(m.ServiceKey, db, d.Ext())
		err := rn.step(ctx, "dump "+m.ServiceKey+"/"+db, func() (string, error) {
			if err := rn.claim(e.Path, m.ServiceKey+" database "+db); err != nil {
				return "", err
			}
			got, err := addStream(ctx, w, e, func(ctx context.Context, out io.Writer) error { return d.Dump(ctx, db, out) })
			if err != nil {
				return "", rn.dbError(m, err)
			}
			rn.entries = append(rn.entries, got)
			return humanBytes(uint64(got.Size)), nil //nolint:gosec // sizes are not negative
		})
		if err != nil {
			return err
		}
	}
	return rn.dumpGlobals(ctx, w, m, d, base)
}

// dumpGlobals stores the server's globals (Postgres roles). They are small,
// so they are buffered to learn whether the engine has any before adding an
// entry.
func (rn *run) dumpGlobals(ctx context.Context, w *archive.Writer, m discovery.Member, d dump.Dumper, base archive.Entry) error {
	name := "dump " + m.ServiceKey + " globals"
	start := rn.now()
	var buf bytes.Buffer
	ok, err := d.Globals(ctx, &buf)
	if err != nil {
		err = rn.dbError(m, err)
		rn.record(name, start, "", err)
		return fmt.Errorf("%s: %w", name, err)
	}
	if !ok {
		return nil
	}
	e := base
	e.Kind, e.Name, e.Path = archive.KindDBGlobals, "_globals", archive.GlobalsPath(m.ServiceKey)
	if err := rn.claim(e.Path, m.ServiceKey+" globals"); err != nil {
		rn.record(name, start, "", err)
		return fmt.Errorf("%s: %w", name, err)
	}
	got, err := w.AddFile(e, &buf)
	if err != nil {
		rn.record(name, start, "", err)
		return fmt.Errorf("%s: %w", name, err)
	}
	rn.entries = append(rn.entries, got)
	rn.record(name, start, humanBytes(uint64(got.Size)), nil) //nolint:gosec // sizes are not negative
	return nil
}

// dbError turns "not running" into a message naming the container.
func (rn *run) dbError(m discovery.Member, err error) error {
	if errors.Is(err, dockerx.ErrNotRunning) {
		return fmt.Errorf("database container %s is not running (%w)", m.Container.Name, err)
	}
	return err
}

// addStream pipes produce into w.AddFile. A failing producer fails the entry:
// its error reaches AddFile through the pipe, so no entry is added. When
// AddFile returns early (for example the spool file cannot be written), the
// producer's context is cancelled and the pipe closed, so a producer that is
// not writing (a stalled dump) is torn down instead of blocking the run.
func addStream(ctx context.Context, w *archive.Writer, e archive.Entry, produce func(context.Context, io.Writer) error) (archive.Entry, error) {
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pw.CloseWithError(produce(pctx, pw))
	}()
	got, err := w.AddFile(e, pr)
	cancel()
	_ = pr.Close()
	<-done
	return got, err
}
