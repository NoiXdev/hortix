package extract

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/noixdev/hortix/internal/exclude"
)

// intoFile restores a single-file entry (a hortix.paths entry naming a file)
// onto the existing regular file dest. The stream must hold exactly one
// regular-file entry named like dest; anything else is "unsafe path in
// archive", except an empty stream when dest's name matches Options.Keep
// (the file was excluded from the backup): dest is then left untouched. dest is written in place (opened without following symlinks,
// truncated), never removed or renamed: it may be a bind-mounted file, which
// cannot be replaced. Then its mode and mtime are set; its owner is kept.
// Options.Clean does not apply; a name matching Options.Keep is not written.
func intoFile(dest string, tarStream io.Reader, o Options) error {
	name := filepath.Base(dest)
	tr := tar.NewReader(tarStream)
	hdr, err := tr.Next()
	if errors.Is(err, io.EOF) {
		// the backup stores an empty entry for a file that hortix.exclude matched
		if exclude.Match(name, o.Keep) {
			return nil
		}
		return fmt.Errorf("extract %s: empty archive stream: %w", name, errUnsafe)
	}
	if err != nil {
		return fmt.Errorf("read tar stream: %w", err)
	}
	if hdr.Typeflag != tar.TypeReg || hdr.Name != name {
		return fmt.Errorf("extract %s: %w", hdr.Name, errUnsafe)
	}
	if !exclude.Match(name, o.Keep) {
		if err := writeInPlace(dest, hdr, tr); err != nil {
			return fmt.Errorf("extract %s: %w", hdr.Name, err)
		}
	}
	if next, err := tr.Next(); !errors.Is(err, io.EOF) {
		if err != nil {
			return fmt.Errorf("read tar stream: %w", err)
		}
		return fmt.Errorf("extract %s: %w", next.Name, errUnsafe)
	}
	return nil
}

func writeInPlace(dest string, hdr *tar.Header, content io.Reader) error {
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0) //nolint:gosec // dest named by the restore, symlinks refused
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is no longer a regular file", dest)
	}
	if _, err := io.Copy(f, content); err != nil { //nolint:gosec // streamed, not buffered
		return err
	}
	if err := f.Chmod(fileMode(hdr.Mode)); err != nil {
		return err
	}
	now := unix.NsecToTimeval(time.Now().UnixNano())
	mtime := unix.NsecToTimeval(hdr.ModTime.UnixNano())
	if err := unix.Futimes(int(f.Fd()), []unix.Timeval{now, mtime}); err != nil { //nolint:gosec // file descriptors fit in an int
		return fmt.Errorf("set mtime: %w", err)
	}
	return f.Close()
}
