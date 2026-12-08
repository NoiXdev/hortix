package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/noixdev/hortix/internal/archive"
)

// spoolPrefix is the name prefix of archive.Writer's spool files.
const spoolPrefix = "hortix-spool-"

// DownloadPrefix is the name prefix of archives downloaded into ScratchDir
// for a restore or an inspection. Whoever uses such a file holds a shared
// flock on it for as long as it needs it; stale cleanup skips locked files.
const DownloadPrefix = "download-"

// cleanStale removes leftovers of crashed runs from ScratchDir, each only if
// modified before since (when the job lock was taken): partial archives of
// job, spool files and downloads nobody holds a lock on.
//
// It runs under the job lock, so no partial archive of job is in use. Spool
// files cannot be attributed to a job, so a spool file of another job's run
// in progress may be removed as well, once it has not been written to since
// the lock was taken (a stalled dump, or a finished spool being copied into
// its archive). That is harmless to the run: archive.Writer only uses a spool
// file through its open descriptor, so the data stays readable, and its own
// removal afterwards finds the name gone. The space is only freed when that
// descriptor is closed.
func (r *Runner) cleanStale(job string, since time.Time) error {
	des, err := os.ReadDir(r.opts.ScratchDir)
	if err != nil {
		return fmt.Errorf("clean scratch: %w", err)
	}
	for _, de := range des {
		if !de.Type().IsRegular() || !staleCandidate(de.Name(), job) {
			continue
		}
		info, err := de.Info()
		if err != nil || !info.ModTime().Before(since) {
			continue
		}
		p := filepath.Join(r.opts.ScratchDir, de.Name())
		if strings.HasPrefix(de.Name(), DownloadPrefix) {
			removeUnlocked(p)
			continue
		}
		_ = os.Remove(p) // best effort
	}
	return nil
}

// removeUnlocked removes the file at p unless someone holds a flock on it.
// The exclusive lock is held across the removal, so a user cannot take it
// in between.
func removeUnlocked(p string) {
	f, err := os.Open(p) //nolint:gosec // path inside ScratchDir
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil { //nolint:gosec // file descriptors fit in an int
		return // in use (or locking unsupported): keep it
	}
	_ = os.Remove(p) // best effort
}

func staleCandidate(name, job string) bool {
	if strings.HasPrefix(name, spoolPrefix) || strings.HasPrefix(name, DownloadPrefix) {
		return true
	}
	base, ok := strings.CutSuffix(name, partialSuffix)
	if !ok {
		return false
	}
	j, _, ok := archive.ParseName(base)
	return ok && j == job
}

// checkFreeSpace fails early when the scratch directory is short of space.
func (r *Runner) checkFreeSpace() error {
	free, err := r.freeBytes(r.opts.ScratchDir)
	if err != nil {
		return fmt.Errorf("check free space in scratch: %w", err)
	}
	if free < r.opts.MinFreeBytes {
		return fmt.Errorf("not enough free space in scratch (need %s, have %s)", humanBytes(r.opts.MinFreeBytes), humanBytes(free))
	}
	return nil
}

// statfsFree returns the bytes available to unprivileged users in dir.
func statfsFree(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil //nolint:gosec,unconvert // field types differ per OS; values are not negative
}

// humanBytes formats n with binary units: "512 B", "1.0 KiB", "3.5 GiB".
func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTP"[exp])
}
