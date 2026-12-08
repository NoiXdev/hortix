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

// cleanStale removes leftovers of crashed runs from ScratchDir: partial
// archives of job and spool files, each only if modified before since. It
// runs under the job lock, so no partial archive of job is in use. A spool
// file of another job's run in progress is newer than since while it is
// written; removing one that is already complete is harmless, the open
// descriptor keeps its data until it is closed.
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
		_ = os.Remove(filepath.Join(r.opts.ScratchDir, de.Name())) // best effort
	}
	return nil
}

func staleCandidate(name, job string) bool {
	if strings.HasPrefix(name, spoolPrefix) {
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
