package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// jobLocks tracks the jobs running in this process. The flock on the lock
// file additionally guards against other processes sharing the scratch
// directory.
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

// lock takes the job lock: an in-process flag plus a non-blocking exclusive
// flock on <ScratchDir>/<job>.lock. The lock file is never removed; deleting
// it would let a second process lock a new file while the first still holds
// the old one.
func (r *Runner) lock(job string) (unlock func(), err error) {
	if !r.locks.acquire(job) {
		return nil, fmt.Errorf("job %s: %w", job, ErrJobBusy)
	}
	defer func() {
		if err != nil {
			r.locks.release(job)
		}
	}()
	name := filepath.Join(r.opts.ScratchDir, job+".lock")
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // path built from ScratchDir and a validated job name
	if err != nil {
		return nil, fmt.Errorf("open job lock: %w", err)
	}
	fd := int(f.Fd()) //nolint:gosec // file descriptors fit in an int
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("job %s: %w", job, ErrJobBusy)
		}
		return nil, fmt.Errorf("lock job: %w", err)
	}
	return func() {
		_ = unix.Flock(fd, unix.LOCK_UN)
		_ = f.Close()
		r.locks.release(job)
	}, nil
}
