// Package backup runs one discovered job into one encrypted archive in the
// scratch directory: hooks, database dumps, volume and path copies (with an
// optional container stop) and the archive itself. Uploading is jobrun's job.
package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
)

// Options configure a Runner.
type Options struct {
	AgentID, AgentName, HortixVersion, ScratchDir string
	Recipients                                    []age.Recipient
	// RecipientLines are the public strings of Recipients (see
	// RecipientStrings); they are recorded in the manifest as given.
	RecipientLines []string
	Lookup         dbcreds.Lookup // may be nil
	MinFreeBytes   uint64         // default 1 GiB
	StopTimeout    time.Duration  // default 30s
	Now            func() time.Time
	// HeldLock, when set, is the caller's lock of the job (see LockJob):
	// Run uses it instead of taking the lock itself and leaves it held. Run
	// fails when it belongs to another job or scratch directory.
	HeldLock *Lock
}

// StepResult is the outcome of one step of a run. Message never contains
// secrets (database passwords, container environment values).
type StepResult struct {
	Name     string
	OK       bool
	Message  string
	Duration time.Duration
}

// Result describes a run. ArchiveName, ArchivePath, Size, SHA256 and
// Manifest are only set when the run succeeded; Steps are filled in either
// way. SHA256 is the hex digest of the encrypted archive file.
type Result struct {
	Job, ArchiveName, ArchivePath string
	SHA256                        string
	Size                          int64
	Manifest                      archive.Manifest
	Steps                         []StepResult
}

var (
	// ErrJobBusy is returned when the job is already running on this host.
	ErrJobBusy = errors.New("job is already running")
	// ErrScratchFull wraps a "no space left on device" error while the
	// archive or a dump spool file was written.
	ErrScratchFull = errors.New("scratch volume full")
)

const (
	defaultMinFreeBytes = 1 << 30
	defaultStopTimeout  = 30 * time.Second
	// restartTimeout bounds the start of a container stopped for its copy.
	restartTimeout = 30 * time.Second
	// stopGrace is added to StopTimeout for the daemon's kill after the timeout.
	stopGrace = 10 * time.Second
	// postHookTimeout bounds each post hook; they run on a fresh context.
	postHookTimeout = 10 * time.Minute
	partialSuffix   = ".partial"
)

// jobNameRE mirrors the hortix.job label rule; the name becomes a file name.
var jobNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// archiveFile is where the archive is written.
type archiveFile interface {
	io.Writer
	Sync() error
	Close() error
}

// Runner turns jobs into archives. It is safe for concurrent use; runs of the
// same job are serialised (see Run).
type Runner struct {
	eng  dockerx.Engine
	opts Options

	// freeBytes and create are seams for tests.
	freeBytes func(dir string) (uint64, error)
	create    func(name string) (archiveFile, error)

	locks jobLocks
}

// NewRunner returns a Runner that talks to eng.
func NewRunner(eng dockerx.Engine, opts Options) *Runner {
	if opts.MinFreeBytes == 0 {
		opts.MinFreeBytes = defaultMinFreeBytes
	}
	if opts.StopTimeout <= 0 {
		opts.StopTimeout = defaultStopTimeout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Runner{eng: eng, opts: opts, freeBytes: statfsFree, create: createFile}
}

// Run backs up job into <ScratchDir>/<archive.Name(job, Now())>.
//
// Order: job lock (ErrJobBusy if the job runs elsewhere in this process or in
// another process sharing ScratchDir; Options.HeldLock instead) → removal of stale partial archives of
// this job and stale spool files → free-space check → entry-path
// collision check, database containers running and credentials resolved
// (fail fast, before anything is executed or stopped) → pre hooks → database
// dumps (plus Postgres globals) → per member: stop (if hortix.stop and the
// container is running right now), copy volumes then paths, start again → archive close → post hooks.
//
// The archive is written to "<name>.partial" and renamed on success; on any
// failure the partial file is removed and the error is returned together with
// the steps run so far. A "no space left on device" error matches both
// ErrScratchFull and syscall.ENOSPC.
//
// A container stopped for its copy is always started again, on a fresh
// context (30s) that survives cancellation of ctx; a failed start fails the
// run and is joined with the primary error. The stop itself also runs on a
// fresh context (StopTimeout+10s), so cancellation cannot interrupt it
// half-way. Containers that are not running are copied without being stopped
// or started.
//
// Post hooks run whenever the pre-hook phase was reached, also after failures
// and cancellation (each on a fresh context, 10 minutes), with
// HORTIX_STATUS=success|failure. A failing post hook is reported as a failed
// step only; it never changes the returned error.
//
// Caveat: cancelling ctx only detaches from commands run via docker exec
// (hooks, dumps); the processes may keep running inside their containers.
func (r *Runner) Run(ctx context.Context, job discovery.Job) (Result, error) {
	res := Result{Job: job.Name}
	if err := r.checkOptions(job.Name); err != nil {
		return res, err
	}
	if err := os.MkdirAll(r.opts.ScratchDir, 0o700); err != nil {
		return res, fmt.Errorf("create scratch directory: %w", err)
	}
	unlock, err := r.lock(job.Name)
	if err != nil {
		return res, err
	}
	defer unlock()
	// Wall clock on purpose: it is compared with file modification times.
	if err := r.cleanStale(job.Name, time.Now()); err != nil {
		return res, err
	}
	if err := r.checkFreeSpace(); err != nil {
		return res, err
	}

	now := r.opts.Now()
	rn := &run{eng: r.eng, opts: r.opts, job: job, now: r.opts.Now, seen: map[string]string{}}
	err = r.execute(ctx, rn, now, &res)
	res.Steps = rn.steps
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			err = fmt.Errorf("%w: %w", ErrScratchFull, err)
		}
		return res, err
	}
	return res, nil
}

func (r *Runner) checkOptions(job string) error {
	switch {
	case r.opts.ScratchDir == "":
		return errors.New("scratch directory is not set")
	case len(r.opts.Recipients) == 0:
		return errors.New("no age recipients configured")
	case !jobNameRE.MatchString(job):
		return fmt.Errorf("invalid job name %q", job)
	}
	return nil
}

// execute runs everything after the lock and the free-space check.
func (r *Runner) execute(ctx context.Context, rn *run, now time.Time, res *Result) error {
	if err := rn.prepare(ctx); err != nil {
		return err
	}
	name := archive.Name(rn.job.Name, now)
	final := filepath.Join(r.opts.ScratchDir, name)
	if _, err := os.Lstat(final); err == nil {
		return fmt.Errorf("archive %s already exists", name)
	}

	m, size, err := r.produce(ctx, rn, now, final)
	if rn.hooksStarted {
		rn.postHooks(ctx, err == nil)
	}
	if err != nil {
		return err
	}
	digest, err := archive.FileSHA256(final)
	if err != nil {
		_ = os.Remove(final)
		return err
	}
	res.ArchiveName, res.ArchivePath, res.Size, res.Manifest, res.SHA256 = name, final, size, m, digest
	return nil
}

// produce writes the archive to final+".partial" and renames it on success.
func (r *Runner) produce(ctx context.Context, rn *run, now time.Time, final string) (m archive.Manifest, size int64, err error) {
	partial := final + partialSuffix
	f, err := r.create(partial)
	if err != nil {
		return m, 0, fmt.Errorf("create archive: %w", err)
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = f.Close()
			_ = os.Remove(partial)
		}
	}()
	w, err := archive.NewWriter(f, r.opts.Recipients)
	if err != nil {
		return m, 0, fmt.Errorf("create archive: %w", err)
	}
	w.SpoolDir = r.opts.ScratchDir
	closed := false
	defer func() {
		if !closed {
			_ = w.Close(archive.Manifest{}) // releases the compressor; the file is removed
		}
	}()

	if err := rn.preHooks(ctx); err != nil {
		return m, 0, err
	}
	if err := rn.dumps(ctx, w); err != nil {
		return m, 0, err
	}
	if err := rn.copies(ctx, w); err != nil {
		return m, 0, err
	}

	m = archive.Manifest{
		Format:        archive.FormatVersion,
		HortixVersion: r.opts.HortixVersion,
		AgentID:       r.opts.AgentID,
		AgentName:     r.opts.AgentName,
		Job:           rn.job.Name,
		CreatedAt:     now.UTC().Truncate(time.Second),
		Entries:       append([]archive.Entry{}, rn.entries...),
		Recipients:    slices.Clone(r.opts.RecipientLines),
	}
	err = rn.step(ctx, "archive", func() (string, error) {
		closed = true
		if err := w.Close(m); err != nil {
			return "", fmt.Errorf("finish archive: %w", err)
		}
		if err := f.Sync(); err != nil {
			return "", fmt.Errorf("sync archive: %w", err)
		}
		if err := f.Close(); err != nil {
			return "", fmt.Errorf("close archive: %w", err)
		}
		if err := os.Rename(partial, final); err != nil {
			return "", fmt.Errorf("rename archive: %w", err)
		}
		renamed = true
		st, err := os.Stat(final)
		if err != nil {
			return "", fmt.Errorf("stat archive: %w", err)
		}
		size = st.Size()
		return humanBytes(uint64(size)), nil //nolint:gosec // file sizes are not negative
	})
	if err != nil {
		if renamed {
			_ = os.Remove(final)
		}
		return archive.Manifest{}, 0, err
	}
	return m, size, nil
}

func createFile(name string) (archiveFile, error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // path built from ScratchDir and a validated job name
	if err != nil {
		return nil, err
	}
	return f, nil
}
