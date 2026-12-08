package archive

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/bmatcuk/doublestar/v4"
	"github.com/klauspost/compress/zstd"
)

var (
	errClosed = errors.New("archive writer is closed")
	epoch     = time.Unix(0, 0).UTC()
)

// teeWriter forwards to w and mirrors everything that was accepted into sink
// while a sink is set.
type teeWriter struct {
	w    io.Writer
	sink hash.Hash
}

func (t *teeWriter) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	if t.sink != nil && n > 0 {
		t.sink.Write(p[:n])
	}
	return n, err
}

// Writer writes one archive: tar -> zstd -> age.
type Writer struct {
	// SpoolDir is where AddFile spools database dumps; os.TempDir() when empty.
	SpoolDir string

	enc    io.WriteCloser
	zw     *zstd.Encoder
	tee    *teeWriter
	tw     *tar.Writer
	closed bool
	err    error // sticky: the archive is unusable after a failed write
}

// NewWriter starts an archive that is encrypted to recipients and written to w.
// Errors of w are returned wrapped with %w, so callers can use errors.Is
// (for example with syscall.ENOSPC).
func NewWriter(w io.Writer, recipients []age.Recipient) (*Writer, error) {
	enc, err := age.Encrypt(w, recipients...)
	if err != nil {
		return nil, fmt.Errorf("start encryption: %w", err)
	}
	zw, err := zstd.NewWriter(enc)
	if err != nil {
		return nil, fmt.Errorf("start compression: %w", err)
	}
	tee := &teeWriter{w: zw}
	return &Writer{enc: enc, zw: zw, tee: tee, tw: tar.NewWriter(tee)}, nil
}

func (w *Writer) usable(e Entry, wantFile bool) error {
	if w.closed {
		return errClosed
	}
	if w.err != nil {
		return w.err
	}
	if e.Kind.isFile() != wantFile || (!wantFile && e.Kind != KindVolume && e.Kind != KindPath) {
		return fmt.Errorf("entry %q: unsupported kind %q", e.Path, e.Kind)
	}
	if !validEntryPath(e.Path) {
		return fmt.Errorf("entry path %q must be a clean relative path with three components", e.Path)
	}
	return nil
}

func (w *Writer) fail(err error) error {
	w.err = err
	return err
}

// AddFile stores r as the single member e.Path (database dumps). The content
// is spooled to a temporary file in SpoolDir first because tar needs the size
// up front. A dump therefore needs its size twice (spool + archive) on the
// filesystem of SpoolDir if that is the same volume the archive is written to.
// It returns e with SHA256 and Size filled in.
func (w *Writer) AddFile(e Entry, r io.Reader) (Entry, error) {
	if err := w.usable(e, true); err != nil {
		return e, err
	}
	tmp, err := os.CreateTemp(w.SpoolDir, "hortix-spool-*")
	if err != nil {
		return e, fmt.Errorf("create spool file: %w", err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), r)
	if err != nil {
		return e, fmt.Errorf("spool %s: %w", e.Path, err)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return e, fmt.Errorf("rewind spool file: %w", err)
	}
	hdr := &tar.Header{Typeflag: tar.TypeReg, Name: e.Path, Mode: 0o600, Size: n, ModTime: epoch}
	if err := w.tw.WriteHeader(hdr); err != nil {
		return e, w.fail(fmt.Errorf("write %s: %w", e.Path, err))
	}
	if _, err := io.Copy(w.tw, tmp); err != nil {
		return e, w.fail(fmt.Errorf("write %s: %w", e.Path, err))
	}
	if err := w.tw.Flush(); err != nil {
		return e, w.fail(fmt.Errorf("write %s: %w", e.Path, err))
	}
	e.SHA256, e.Size = hex.EncodeToString(sum.Sum(nil)), n
	return e, nil
}

// AddTree copies a Docker "GET /containers/{id}/archive" tar stream into the
// archive, re-rooted under e.Path. The first path component of every source
// member (the basename of the copied path) is replaced by e.Path; for a copied
// file the single member becomes e.Path/<filename>. Headers are preserved,
// hard links are re-rooted as well. Members with absolute names or ".."
// components are rejected ("unsafe path in archive").
//
// exclude holds doublestar globs matched against the path relative to the
// copied root (for example "cache/**"); excluding a directory drops its
// members. It returns e with SHA256 and Size filled in (see Entry for how the
// digest is defined).
func (w *Writer) AddTree(e Entry, tarStream io.Reader, exclude []string) (Entry, error) {
	if err := w.usable(e, false); err != nil {
		return e, err
	}
	for _, p := range exclude {
		if !doublestar.ValidatePattern(p) {
			return e, fmt.Errorf("invalid exclude pattern %q", p)
		}
	}
	sum := sha256.New()
	w.tee.sink = sum
	defer func() { w.tee.sink = nil }()

	var size int64
	members := 0
	tr := tar.NewReader(tarStream)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return e, w.fail(fmt.Errorf("read source tar for %s: %w", e.Path, err))
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, link, rel, err := reroot(e.Path, hdr)
		if err != nil {
			return e, w.fail(fmt.Errorf("add %s: %w", e.Path, err))
		}
		if name == "" || excluded(rel, exclude) {
			continue
		}
		if err := w.tw.WriteHeader(portable(hdr, name, link)); err != nil {
			return e, w.fail(fmt.Errorf("write %s: %w", name, err))
		}
		if contentSize(hdr) > 0 {
			n, err := io.Copy(w.tw, tr) //nolint:gosec // streamed, not buffered
			size += n
			if err != nil {
				return e, w.fail(fmt.Errorf("write %s: %w", name, err))
			}
		}
		if err := w.tw.Flush(); err != nil {
			return e, w.fail(fmt.Errorf("write %s: %w", name, err))
		}
		members++
	}
	if members == 0 {
		// Nothing survived (empty source or everything excluded): keep the
		// entry present as an empty directory.
		root := &tar.Header{Typeflag: tar.TypeDir, Name: dirName(e.Path), Mode: 0o755, ModTime: epoch}
		if err := w.tw.WriteHeader(root); err != nil {
			return e, w.fail(fmt.Errorf("write %s: %w", e.Path, err))
		}
		if err := w.tw.Flush(); err != nil {
			return e, w.fail(fmt.Errorf("write %s: %w", e.Path, err))
		}
	}
	e.SHA256, e.Size = hex.EncodeToString(sum.Sum(nil)), size
	return e, nil
}

// reroot maps a Docker tar member to its name inside the archive. rel is the
// path relative to the copied root, used for exclude matching. An empty name
// means the member must be skipped.
func reroot(prefix string, hdr *tar.Header) (name, link, rel string, err error) {
	comps, err := components(hdr.Name)
	if err != nil {
		return "", "", "", err
	}
	if len(comps) == 0 {
		return "", "", "", nil
	}
	isDir := hdr.Typeflag == tar.TypeDir
	switch {
	case len(comps) == 1 && !isDir: // a single copied file
		name, rel = prefix+"/"+comps[0], comps[0]
	default:
		rel = strings.Join(comps[1:], "/")
		name = prefix
		if rel != "" {
			name += "/" + rel
		}
	}
	if isDir {
		name = dirName(name)
	}
	if hdr.Typeflag == tar.TypeLink {
		lc, err := components(hdr.Linkname)
		if err != nil {
			return "", "", "", err
		}
		if len(lc) == 0 {
			return "", "", "", errUnsafePath
		}
		link = prefix
		if len(lc) > 1 {
			link += "/" + strings.Join(lc[1:], "/")
		} else {
			link += "/" + lc[0] // hard link to a single copied file
		}
	} else {
		link = hdr.Linkname
	}
	return name, link, rel, nil
}

// excluded reports whether rel or any of its parent directories matches a
// pattern.
func excluded(rel string, patterns []string) bool {
	if rel == "" || len(patterns) == 0 {
		return false
	}
	for p := rel; p != "." && p != "/"; p = path.Dir(p) {
		for _, pat := range patterns {
			if ok, _ := doublestar.Match(pat, p); ok {
				return true
			}
		}
	}
	return false
}

// Close writes m as manifest.json (the last member), then finishes tar, zstd
// and age. m.Format is forced to FormatVersion and CreatedAt is normalised to
// UTC seconds. Entries must be the values returned by AddFile/AddTree. Close
// can only be called once.
func (w *Writer) Close(m Manifest) error {
	if w.closed {
		return errClosed
	}
	w.closed = true
	if w.err != nil {
		_ = w.zw.Close() // release encoder goroutines; the archive is unusable anyway
		return w.err
	}
	m.Format = FormatVersion
	m.CreatedAt = m.CreatedAt.UTC().Truncate(time.Second)
	if m.Entries == nil {
		m.Entries = []Entry{}
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	hdr := &tar.Header{Typeflag: tar.TypeReg, Name: manifestName, Mode: 0o600, Size: int64(len(data)), ModTime: epoch}
	if err := w.tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	if _, err := w.tw.Write(data); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	if err := w.tw.Close(); err != nil {
		return fmt.Errorf("finish tar: %w", err)
	}
	if err := w.zw.Close(); err != nil {
		return fmt.Errorf("finish compression: %w", err)
	}
	if err := w.enc.Close(); err != nil {
		return fmt.Errorf("finish encryption: %w", err)
	}
	return nil
}
