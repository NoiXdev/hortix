package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// jobLocks tracks the jobs running in this Runner. The flock on the lock
// file additionally guards against other Runners and processes sharing the
// scratch directory.
type jobLocks struct {
	mu   sync.Mutex
	held map[string]bool
}

func (l *jobLocks) acquire(job string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held[job] {
		return false
	}
	if l.held == nil {
		l.held = map[string]bool{}
	}
	l.held[job] = true
	return true
}

func (l *jobLocks) release(job string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.held, job)
}

// Lock is a held job lock: a non-blocking exclusive flock on
// <scratchDir>/<job>.lock. A caller that must keep a job quiet across more
// than one Run (a restore and its safety backup) takes it with LockJob and
// hands it to the Runner through Options.HeldLock.
type Lock struct {
	job, dir string

	mu sync.Mutex
	f  *os.File // nil once released
}

// LockJob takes the lock of job in scratchDir (created if missing). It
// returns an error wrapping ErrJobBusy when a backup or restore of the job
// holds it, in this process or another one sharing scratchDir. The lock file
// is never removed: deleting it would let a second process lock a new file
// while the first still holds the old one.
func LockJob(scratchDir, job string) (*Lock, error) {
	if !jobNameRE.MatchString(job) {
		return nil, fmt.Errorf("invalid job name %q", job)
	}
	if err := os.MkdirAll(scratchDir, 0o700); err != nil {
		return nil, fmt.Errorf("create scratch directory: %w", err)
	}
	name := filepath.Join(scratchDir, job+".lock")
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // path built from scratchDir and a validated job name
	if err != nil {
		return nil, fmt.Errorf("open job lock: %w", err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil { //nolint:gosec // file descriptors fit in an int
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("job %s: %w", job, ErrJobBusy)
		}
		return nil, fmt.Errorf("lock job: %w", err)
	}
	return &Lock{job: job, dir: filepath.Clean(scratchDir), f: f}, nil
}

// Unlock releases the lock. Calling it again is a no-op.
func (l *Lock) Unlock() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	uerr := unix.Flock(int(f.Fd()), unix.LOCK_UN) //nolint:gosec // file descriptors fit in an int
	if err := f.Close(); err != nil && uerr == nil {
		uerr = err
	}
	if uerr != nil {
		return fmt.Errorf("unlock job %s: %w", l.job, uerr)
	}
	return nil
}

// usableFor checks that l is a live lock of job in scratchDir.
func (l *Lock) usableFor(scratchDir, job string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.job != job:
		return fmt.Errorf("held lock is for job %q, not %q", l.job, job)
	case l.dir != filepath.Clean(scratchDir):
		return errors.New("held lock is for another scratch directory")
	case l.f == nil:
		return fmt.Errorf("held lock was released for job %q", job)
	}
	return nil
}

// lock takes the job lock for one Run: Options.HeldLock when set (checked to
// be a live lock of this job; the caller releases it), otherwise an
// in-process flag plus LockJob.
func (r *Runner) lock(job string) (unlock func(), err error) {
	if h := r.opts.HeldLock; h != nil {
		if err := h.usableFor(r.opts.ScratchDir, job); err != nil {
			return nil, err
		}
		return func() {}, nil
	}
	if !r.locks.acquire(job) {
		return nil, fmt.Errorf("job %s: %w", job, ErrJobBusy)
	}
	l, err := LockJob(r.opts.ScratchDir, job)
	if err != nil {
		r.locks.release(job)
		return nil, err
	}
	return func() {
		_ = l.Unlock()
		r.locks.release(job)
	}, nil
}
