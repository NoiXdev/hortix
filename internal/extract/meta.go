package extract

import (
	"archive/tar"
	"fmt"
	"os"
	"time"
)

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
