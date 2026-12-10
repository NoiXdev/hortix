package restore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dump"
)

const (
	stopTimeout    = 30 * time.Second
	stopGrace      = 10 * time.Second
	restartTimeout = 30 * time.Second
)

// ErrLeftStopped is wrapped by an Execute error after which containers the
// restore stopped are still stopped: a failure from the first write on, or a
// container that could not be started again.
var ErrLeftStopped = errors.New("containers left stopped")

// leftStoppedError marks err as ErrLeftStopped without changing its text.
type leftStoppedError struct{ error }

func (e leftStoppedError) Unwrap() error { return e.error }

func (e leftStoppedError) Is(target error) bool { return target == ErrLeftStopped }

// SafetyBackup creates the pre-restore backup of the current state.
type SafetyBackup func(ctx context.Context, job discovery.Job) error

// Restorer executes restore plans.
type Restorer struct {
	eng         dockerx.Engine
	helperImage string
	lookup      dbcreds.Lookup
	safety      SafetyBackup

	// Progress, if set, is told about each stage of Execute: verify,
	// safety_backup, stop, restore_entry (detail: the entry path, before the
	// entry is written) and start.
	Progress func(stage, detail string)
}

// NewRestorer returns a Restorer that writes volumes and paths through helper
// containers of helperImage.
func NewRestorer(eng dockerx.Engine, helperImage string, lookup dbcreds.Lookup, safety SafetyBackup) *Restorer {
	return &Restorer{eng: eng, helperImage: helperImage, lookup: lookup, safety: safety}
}

// Execute restores p from the archive at archivePath. Order: preflight
// (archive verification, running database containers, credentials), safety
// backup, stop, globals, volumes and paths, database dumps, then start.
//
// A failure before the first write starts the stopped containers again. A
// failure from the first write on leaves them stopped: a half-restored
// application must not run. Only containers that were running are stopped,
// and only those are ever started.
func (r *Restorer) Execute(ctx context.Context, p Plan, job discovery.Job, archivePath string, ids []age.Identity, m archive.Manifest) error {
	r.progress("verify", "")
	pre, err := r.preflight(ctx, p, job, archivePath, ids, m)
	if err != nil {
		return err
	}
	r.progress("safety_backup", "")
	if err := r.safety(ctx, job); err != nil {
		return fmt.Errorf("safety backup failed; nothing was changed: %w", err)
	}

	run := &execution{Restorer: r, plan: p, pre: pre, path: archivePath, ids: ids, manifest: m}
	r.progress("stop", "")
	if err := run.stopContainers(ctx); err != nil {
		return errors.Join(err, run.startStopped(ctx))
	}
	if err := run.apply(ctx); err != nil {
		if !run.wrote {
			return errors.Join(err, run.startStopped(ctx))
		}
		return run.leftStopped(err)
	}
	r.progress("start", "")
	if err := run.startStopped(ctx); err != nil {
		return fmt.Errorf("restore completed but %w", err)
	}
	return nil
}

func (r *Restorer) progress(stage, detail string) {
	if r.Progress != nil {
		r.Progress(stage, detail)
	}
}

// execution is the state of one Execute call.
type execution struct {
	*Restorer
	plan     Plan
	pre      prepared
	path     string
	ids      []age.Identity
	manifest archive.Manifest

	stopped  []discovery.Member // containers this run stopped
	wrote    bool               // the first write has been attempted
	restored []string           // entry paths written successfully
	failed   string             // entry path of the failed write
}

func (x *execution) stopContainers(ctx context.Context) error {
	for _, mem := range x.pre.toStop {
		x.stopped = append(x.stopped, mem) // before Stop: a failed stop may still have stopped it
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout+stopGrace)
		err := x.eng.Stop(sctx, mem.Container.ID, stopTimeout)
		cancel()
		if err != nil {
			return fmt.Errorf("stop %s: %w", containerName(mem), err)
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("stop containers: %w", err)
		}
	}
	return nil
}

// startStopped starts every container this run stopped, on a context that
// survives cancellation.
func (x *execution) startStopped(ctx context.Context) error {
	var errs []error
	for _, mem := range x.stopped {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restartTimeout)
		if err := x.eng.Start(sctx, mem.Container.ID); err != nil {
			errs = append(errs, leftStoppedError{fmt.Errorf("starting %s failed: %w", containerName(mem), err)})
		}
		cancel()
	}
	return errors.Join(errs...)
}

func (x *execution) leftStopped(cause error) error {
	at := ""
	if x.failed != "" {
		at = " at " + x.failed
	}
	restored := "nothing"
	if len(x.restored) > 0 {
		restored = strings.Join(x.restored, ", ")
	}
	left := "; no containers were stopped by this restore; restore the pre-restore archive or fix the data manually"
	tail := ""
	if len(x.stopped) > 0 {
		names := make([]string, len(x.stopped))
		for i, mem := range x.stopped {
			names[i] = containerName(mem)
		}
		left = "; containers left stopped: " + strings.Join(names, ", ")
		tail = "; restore the pre-restore archive or fix and start them manually"
	}
	err := fmt.Errorf("restore failed%s: %w; restored: %s%s%s",
		at, cause, restored, left, tail)
	if len(x.stopped) > 0 {
		return leftStoppedError{err}
	}
	return err
}

// apply writes the entries in three passes over the archive (spec §7):
// globals first (roles must exist before databases are imported, but the
// archive stores them after the dumps), then volumes and paths, then the
// database dumps. A failing file restore therefore stops the run before any
// database is dropped.
func (x *execution) apply(ctx context.Context) error {
	steps := map[string]Step{}
	for _, s := range x.plan.Steps {
		steps[s.Entry.Path] = s
	}
	passes := []func(archive.Entry) bool{
		func(e archive.Entry) bool { return e.Kind == archive.KindDBGlobals },
		func(e archive.Entry) bool { return !isDBKind(e.Kind) },
		func(e archive.Entry) bool { return e.Kind == archive.KindDB },
	}
	for _, want := range passes {
		if !slices.ContainsFunc(x.plan.Steps, func(s Step) bool { return want(s.Entry) }) {
			continue
		}
		if err := x.extract(ctx, steps, want); err != nil {
			return err
		}
	}
	return nil
}

func (x *execution) extract(ctx context.Context, steps map[string]Step, want func(archive.Entry) bool) error {
	f, err := os.Open(x.path) //nolint:gosec // path chosen by the operator
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	start := len(x.restored)
	err = archive.Extract(f, x.ids, func(e archive.Entry) bool {
		_, ok := steps[e.Path]
		return ok && want(e)
	}, x.manifest, func(e archive.Entry, content io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		x.wrote = true
		x.progress("restore_entry", e.Path)
		if err := x.write(ctx, steps[e.Path], content); err != nil {
			x.failed = e.Path
			return err
		}
		x.restored = append(x.restored, e.Path)
		return nil
	})
	if err != nil && x.failed == "" && len(x.restored) > start {
		// e.g. a checksum mismatch found after the entry was consumed
		x.failed = x.restored[len(x.restored)-1]
		x.restored = x.restored[:len(x.restored)-1]
	}
	return err
}

func (x *execution) write(ctx context.Context, s Step, content io.Reader) error {
	name := containerName(s.Member)
	switch s.Entry.Kind {
	case archive.KindDBGlobals:
		return x.dumper(s).RestoreGlobals(ctx, content)
	case archive.KindDB:
		return x.dumper(s).Restore(ctx, s.Entry.Name, content)
	}
	dir := destDir(s.Entry)
	res, err := x.eng.RunHelper(ctx, dockerx.HelperSpec{
		Image:       x.helperImage,
		VolumesFrom: s.Member.Container.ID,
		Cmd:         helperCmd(dir, s.Member.Spec.Exclude),
		Stdin:       content,
	})
	if err != nil {
		return fmt.Errorf("restore %s in %s: %w", dir, name, err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("restore %s in %s failed (exit %d): %s", dir, name, res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	return nil
}

func (x *execution) dumper(s Step) dump.Dumper { return x.pre.dumpers[s.Member.ServiceKey] }

// helperCmd is the helper argv restoring dir. The member's hortix.exclude
// patterns become --keep: those paths are not in the archive, so the helper
// must leave them alone. The backup applies them to every volume and path of
// the member; so does the restore.
func helperCmd(dir string, exclude []string) []string {
	cmd := []string{"/usr/local/bin/hortix", "helper", "extract", "--dest", dir, "--clean"}
	for _, p := range exclude {
		cmd = append(cmd, "--keep", p)
	}
	return cmd
}
