// Package extract restores a tar stream into a directory without ever
// creating, modifying or following anything outside it. It backs the restore
// helper container (hortix helper extract).
//
// Directories, regular files, symlinks and hardlinks are restored. Known
// limitations:
//
//   - Character and block devices, FIFOs and other special entries are
//     skipped silently.
//   - Nested mounts: the destination may contain other volumes or bind
//     mounts below it. Their mount points (read from /proc/self/mountinfo,
//     plus directories on a different device than the destination) are
//     neither cleaned nor written into; archive entries at or below them are
//     skipped silently, because those mounts are restored by their own entry.
//   - Parent directories that the archive does not list explicitly are
//     auto-created with mode 0700 and the current mtime.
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
	"syscall"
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
	return into(dest, tarStream, clean, options{
		devOf:       statDev,
		mountinfo:   readMountinfo,
		chownErrors: os.Geteuid() == 0,
	})
}

// options are the injectable seams of one extraction.
type options struct {
	// devOf reports the device a file lives on.
	devOf func(fs.FileInfo) uint64
	// chownErrors makes ownership failures fatal (running as root).
	chownErrors bool
	// mountinfo returns the contents of /proc/self/mountinfo; nil or a
	// fs.ErrNotExist error means there are no mount points to respect.
	mountinfo func() ([]byte, error)
}

func statDev(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev) //nolint:unconvert,gosec // Dev width and sign differ per platform
	}
	return 0
}

func into(dest string, tarStream io.Reader, clean bool, opt options) error {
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

	rootInfo, err := root.Stat(".")
	if err != nil {
		return fmt.Errorf("stat extract destination: %w", err)
	}
	foreign, err := foreignMounts(dest, opt.mountinfo)
	if err != nil {
		return err
	}
	e := &extractor{root: root, opt: opt, rootDev: opt.devOf(rootInfo), foreign: foreign}

	if clean {
		if _, err := e.cleanDir("."); err != nil {
			return err
		}
	}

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

// cleanDir removes everything inside rel, without following symlinks. Mount
// points listed in the mount table and directories on another device (nested
// mounts) are left untouched; a directory that still holds one is kept. It
// reports whether anything remains inside rel.
func (e *extractor) cleanDir(rel string) (remains bool, err error) {
	d, err := e.root.Open(rel)
	if err != nil {
		return false, fmt.Errorf("open %s for cleaning: %w", rel, err)
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return false, fmt.Errorf("list %s: %w", rel, err)
	}
	for _, de := range entries {
		child := path.Join(rel, de.Name())
		if e.foreign[child] {
			remains = true
			continue
		}
		fi, err := e.root.Lstat(child)
		if err != nil {
			return false, fmt.Errorf("clean %s: %w", child, err)
		}
		if fi.IsDir() {
			if e.opt.devOf(fi) != e.rootDev {
				remains = true
				continue
			}
			sub, err := e.cleanDir(child)
			if err != nil {
				return false, err
			}
			if sub {
				remains = true
				continue
			}
		}
		if err := e.root.Remove(child); err != nil {
			return false, fmt.Errorf("clean %s: %w", child, err)
		}
	}
	return remains, nil
}

type extractor struct {
	root    *os.Root
	opt     options
	rootDev uint64
	foreign map[string]bool // mount points below dest, relative to it
	dirs    []dirMeta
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

// underForeignMount reports whether rel, or any of its ancestors, is a mount
// point below the destination (from the mount table) or an existing
// directory on a different device than the destination.
func (e *extractor) underForeignMount(rel string) bool {
	cur := ""
	for _, p := range strings.Split(rel, "/") {
		cur = path.Join(cur, p)
		if e.foreign[cur] {
			return true
		}
		fi, err := e.root.Lstat(cur)
		if err != nil {
			return false
		}
		if fi.IsDir() && e.opt.devOf(fi) != e.rootDev {
			return true
		}
	}
	return false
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
	if e.underForeignMount(rel) {
		return nil // nested mount point: restored by its own entry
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
	if err := e.root.Lchown(rel, hdr.Uid, hdr.Gid); err != nil && e.opt.chownErrors {
		return err
	}
	return nil
}

// finishDirs applies directory metadata deepest first, after all children are
// in place, so child creation cannot disturb mtimes.
func (e *extractor) finishDirs() error {
	for i := len(e.dirs) - 1; i >= 0; i-- {
		d := e.dirs[i]
		if !e.stillDir(d.rel) {
			continue
		}
		if err := e.applyMeta(d.rel, d.hdr, true); err != nil {
			return fmt.Errorf("extract %s: %w", d.hdr.Name, err)
		}
	}
	return nil
}

// stillDir reports whether rel is still a real directory reachable without
// traversing a symlink. A recorded directory may have been replaced later by a
// file or symlink (or an ancestor may have); its metadata must then not be
// applied, as that would follow the link.
func (e *extractor) stillDir(rel string) bool {
	if rel == "." {
		return true
	}
	if e.checkParents(rel) != nil {
		return false
	}
	fi, err := e.root.Lstat(rel)
	return err == nil && fi.IsDir()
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
