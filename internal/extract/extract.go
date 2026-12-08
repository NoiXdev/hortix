// Package extract restores a tar stream into a directory without ever
// creating, modifying or following anything outside it. It backs the restore
// helper container (hortix helper extract).
//
// Directories, regular files, symlinks and hardlinks are restored. Character
// and block devices, FIFOs and other special entries are skipped silently.
package extract

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

var errUnsafe = errors.New("unsafe path in archive")

type dirMeta struct {
	rel string
	hdr *tar.Header
}

// Into extracts tarStream below dest, which must already exist as a directory.
// With clean, everything inside dest (not dest itself) is removed first.
//
// Every filesystem operation goes through an os.Root opened on dest. On top of
// that, entries with absolute names, ".." components, or a parent path that
// traverses an existing symlink are rejected with "unsafe path in archive".
// Hardlink targets are validated the same way and must be regular files that
// were already extracted. Symlinks are created verbatim and never followed.
// Extraction stops at the first error.
func Into(dest string, tarStream io.Reader, clean bool) error {
	info, err := os.Stat(dest)
	if err != nil {
		return fmt.Errorf("stat extract destination: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("extract destination %s: not a directory", dest)
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return fmt.Errorf("open extract destination: %w", err)
	}
	defer func() { _ = root.Close() }()

	if clean {
		if err := cleanRoot(root); err != nil {
			return err
		}
	}

	e := &extractor{root: root, root0: os.Geteuid() == 0}
	tr := tar.NewReader(tarStream)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar stream: %w", err)
		}
		if err := e.entry(hdr, tr); err != nil {
			return fmt.Errorf("extract %s: %w", hdr.Name, err)
		}
	}
	return e.finishDirs()
}

func cleanRoot(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("open extract destination for cleaning: %w", err)
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return fmt.Errorf("list extract destination: %w", err)
	}
	for _, de := range entries {
		if err := root.RemoveAll(de.Name()); err != nil {
			return fmt.Errorf("clean %s: %w", de.Name(), err)
		}
	}
	return nil
}

type extractor struct {
	root  *os.Root
	root0 bool // running as root: chown failures are errors
	dirs  []dirMeta
}

// cleanName validates an archive-supplied path and returns it cleaned and
// relative to the root. "." denotes the root itself.
func cleanName(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, 0) {
		return "", errUnsafe
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", errUnsafe
		}
	}
	return path.Clean(name), nil
}

// checkParents rejects rel when any existing ancestor is a symlink. Missing
// ancestors are fine; they are created later.
func (e *extractor) checkParents(rel string) error {
	parts := strings.Split(rel, "/")
	cur := ""
	for _, p := range parts[:len(parts)-1] {
		cur = path.Join(cur, p)
		fi, err := e.root.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return errUnsafe
		}
	}
	return nil
}

func (e *extractor) entry(hdr *tar.Header, body io.Reader) error {
	switch hdr.Typeflag {
	case tar.TypeDir, tar.TypeReg, tar.TypeSymlink, tar.TypeLink:
	default:
		return nil // devices, FIFOs, headers: skipped
	}
	rel, err := cleanName(hdr.Name)
	if err != nil {
		return err
	}
	if rel == "." {
		if hdr.Typeflag != tar.TypeDir {
			return errUnsafe
		}
		e.dirs = append(e.dirs, dirMeta{rel: ".", hdr: hdr})
		return nil
	}
	if err := e.checkParents(rel); err != nil {
		return err
	}
	if parent := path.Dir(rel); parent != "." {
		if err := e.root.MkdirAll(parent, 0o700); err != nil {
			return err
		}
	}

	switch hdr.Typeflag {
	case tar.TypeDir:
		return e.makeDir(rel, hdr)
	case tar.TypeReg:
		return e.makeFile(rel, hdr, body)
	case tar.TypeSymlink:
		return e.makeSymlink(rel, hdr)
	default: // tar.TypeLink
		return e.makeHardlink(rel, hdr)
	}
}

func (e *extractor) makeDir(rel string, hdr *tar.Header) error {
	fi, err := e.root.Lstat(rel)
	switch {
	case err == nil && fi.IsDir():
	case err == nil:
		if err := e.root.RemoveAll(rel); err != nil {
			return err
		}
		fallthrough
	case errors.Is(err, fs.ErrNotExist):
		// Owner-only until finishDirs applies the final mode, so that a
		// restrictive archive mode cannot block extracting children.
		if err := e.root.Mkdir(rel, 0o700); err != nil {
			return err
		}
	default:
		return err
	}
	e.dirs = append(e.dirs, dirMeta{rel: rel, hdr: hdr})
	return nil
}

func (e *extractor) makeFile(rel string, hdr *tar.Header, body io.Reader) error {
	if err := e.root.RemoveAll(rel); err != nil {
		return err
	}
	f, err := e.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, body); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return e.applyMeta(rel, hdr, true)
}

func (e *extractor) makeSymlink(rel string, hdr *tar.Header) error {
	if err := e.root.RemoveAll(rel); err != nil {
		return err
	}
	if err := e.root.Symlink(hdr.Linkname, rel); err != nil {
		return err
	}
	return e.chown(rel, hdr)
}

func (e *extractor) makeHardlink(rel string, hdr *tar.Header) error {
	target, err := cleanName(hdr.Linkname)
	if err != nil || target == "." {
		return errUnsafe
	}
	if err := e.checkParents(target); err != nil {
		return err
	}
	fi, err := e.root.Lstat(target)
	if err != nil || !fi.Mode().IsRegular() {
		return errUnsafe
	}
	if target == rel {
		return nil
	}
	if err := e.root.RemoveAll(rel); err != nil {
		return err
	}
	return e.root.Link(target, rel)
}

// applyMeta sets owner, mode and mtime on a non-link entry.
func (e *extractor) applyMeta(rel string, hdr *tar.Header, withTimes bool) error {
	if err := e.chown(rel, hdr); err != nil {
		return err
	}
	if err := e.root.Chmod(rel, fileMode(hdr.Mode)); err != nil {
		return err
	}
	if withTimes {
		return e.root.Chtimes(rel, time.Time{}, hdr.ModTime)
	}
	return nil
}

func (e *extractor) chown(rel string, hdr *tar.Header) error {
	if err := e.root.Lchown(rel, hdr.Uid, hdr.Gid); err != nil && e.root0 {
		return err
	}
	return nil
}

// finishDirs applies directory metadata deepest first, after all children are
// in place, so child creation cannot disturb mtimes.
func (e *extractor) finishDirs() error {
	for i := len(e.dirs) - 1; i >= 0; i-- {
		d := e.dirs[i]
		if err := e.applyMeta(d.rel, d.hdr, true); err != nil {
			return fmt.Errorf("extract %s: %w", d.hdr.Name, err)
		}
	}
	return nil
}

// fileMode converts tar mode bits (including setuid, setgid, sticky) to an
// os.FileMode.
func fileMode(m int64) os.FileMode {
	mode := os.FileMode(m & 0o777)
	if m&0o4000 != 0 {
		mode |= os.ModeSetuid
	}
	if m&0o2000 != 0 {
		mode |= os.ModeSetgid
	}
	if m&0o1000 != 0 {
		mode |= os.ModeSticky
	}
	return mode
}
