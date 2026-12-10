package backup

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// Download stores rc as an archive in scratchDir (created if missing) and
// closes rc. The file is named with DownloadPrefix and held with a shared
// flock until release, which also removes it, so stale cleanup of a
// concurrent backup leaves it alone. On error nothing is left behind.
func Download(rc io.ReadCloser, scratchDir string) (path string, release func(), err error) {
	defer func() { _ = rc.Close() }()
	if err := os.MkdirAll(scratchDir, 0o700); err != nil {
		return "", nil, fmt.Errorf("create scratch dir: %w", err)
	}
	f, err := os.CreateTemp(scratchDir, DownloadPrefix+"*.age")
	if err != nil {
		return "", nil, fmt.Errorf("create download file: %w", err)
	}
	drop := func() {
		_ = os.Remove(f.Name())
		_ = f.Close() // also releases the lock
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_SH); err != nil { //nolint:gosec // file descriptors fit in an int
		drop()
		return "", nil, fmt.Errorf("lock download file: %w", err)
	}
	if _, err := io.Copy(f, rc); err != nil {
		drop()
		return "", nil, fmt.Errorf("download archive: %w", err)
	}
	if err := f.Sync(); err != nil {
		drop()
		return "", nil, fmt.Errorf("download archive: %w", err)
	}
	return f.Name(), drop, nil
}
