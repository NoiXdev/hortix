package archive

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"filippo.io/age"
)

const maxManifestSize = 64 << 20

// DecodeManifest decodes a manifest.json document and checks its format
// version.
func DecodeManifest(r io.Reader) (Manifest, error) {
	var m Manifest
	if err := json.NewDecoder(io.LimitReader(r, maxManifestSize)).Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest: %w", err)
	}
	if m.Format != FormatVersion {
		return Manifest{}, fmt.Errorf("unsupported archive format %d", m.Format)
	}
	return m, nil
}

// ReadManifest decrypts the archive and returns its manifest, which is the
// last tar member. A wrong key yields an error wrapping age's
// NoIdentityMatchError ("no identity matched ...").
func ReadManifest(r io.Reader, ids []age.Identity) (Manifest, error) {
	plain, closeFn, err := open(r, ids)
	if err != nil {
		return Manifest{}, err
	}
	defer closeFn()
	tr := tar.NewReader(plain)
	var m Manifest
	found := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, fmt.Errorf("read archive: %w", err)
		}
		if isSparse(hdr) {
			return Manifest{}, fmt.Errorf("read archive: member %s is sparse; Hortix archives have no sparse members", hdr.Name)
		}
		if hdr.Name != manifestName {
			continue
		}
		if m, err = DecodeManifest(tr); err != nil {
			return Manifest{}, err
		}
		found = true
	}
	if !found {
		return Manifest{}, errors.New("archive has no manifest.json")
	}
	if _, err := io.Copy(io.Discard, plain); err != nil {
		return Manifest{}, fmt.Errorf("read archive: %w", err)
	}
	return m, nil
}

type result struct {
	raw, content string
	size         int64
}

type verifier struct {
	manifest Manifest
	hasMan   bool
	results  map[string]result
}

func (v *verifier) member(key string, _ *group, hdr *tar.Header, content io.Reader) error {
	if key != "" || hdr.Name != manifestName {
		return nil
	}
	m, err := DecodeManifest(content)
	if err != nil {
		return err
	}
	v.manifest, v.hasMan = m, true
	return nil
}

func (v *verifier) end(g *group) error {
	v.results[g.key] = result{
		raw:     g.sum(KindPath),
		content: g.sum(KindDB),
		size:    g.size,
	}
	return nil
}

// Verify reads the whole archive, recomputes the checksum and size of every
// manifest entry and returns the manifest. It fails with
// "checksum mismatch for <path>" or "entry <path> missing from archive".
// Restore calls it before writing anything.
func Verify(r io.Reader, ids []age.Identity) (Manifest, error) {
	v := &verifier{results: map[string]result{}}
	if err := scan(r, ids, v); err != nil {
		return Manifest{}, err
	}
	if !v.hasMan {
		return Manifest{}, errors.New("archive has no manifest.json")
	}
	for _, e := range v.manifest.Entries {
		res, ok := v.results[e.Path]
		if !ok {
			return Manifest{}, fmt.Errorf("entry %s missing from archive", e.Path)
		}
		sum := res.raw
		if e.Kind.isFile() {
			sum = res.content
		}
		if sum != e.SHA256 || res.size != e.Size {
			return Manifest{}, fmt.Errorf("checksum mismatch for %s", e.Path)
		}
	}
	return v.manifest, nil
}

var errConsumerDone = errors.New("entry consumer finished")

// active is the wanted entry currently being delivered to fn.
type active struct {
	entry Entry
	// tree entries only
	pr   *io.PipeReader
	pw   *io.PipeWriter
	tw   *tar.Writer
	done chan error
	gone bool  // fn has returned (consumer no longer reads)
	res  error // fn's result once gone
	sent int64 // content bytes delivered so far
}

// errOversize stops an entry that delivers more than its manifest size;
// Verify would only find the mismatch after everything was written.
func errOversize(path string) error {
	return fmt.Errorf("entry %s is larger than the manifest says", path)
}

// bounded passes at most a.entry.Size content bytes of the entry on and
// fails beyond that.
type bounded struct {
	r io.Reader
	a *active
}

func (b *bounded) Read(p []byte) (int, error) {
	if room := b.a.entry.Size - b.a.sent; int64(len(p)) > room+1 {
		p = p[:room+1]
	}
	n, err := b.r.Read(p)
	b.a.sent += int64(n)
	if b.a.sent > b.a.entry.Size {
		return n - int(b.a.sent-b.a.entry.Size), errOversize(b.a.entry.Path)
	}
	return n, err
}

// wait blocks until fn has returned and memoises its result.
func (a *active) wait() error {
	if !a.gone {
		a.res = <-a.done
		a.gone = true
	}
	return a.res
}

type extractor struct {
	entries map[string]Entry
	want    func(Entry) bool
	fn      func(Entry, io.Reader) error
	cur     *active
	found   map[string]bool
}

func (x *extractor) member(key string, g *group, hdr *tar.Header, content io.Reader) error {
	if _, err := components(hdr.Name); err != nil {
		return fmt.Errorf("%s: %w", hdr.Name, err)
	}
	e, ok := x.entries[key]
	if !ok || (x.want != nil && !x.want(e)) {
		return nil
	}
	x.found[key] = true
	if e.Kind.isFile() {
		if g.members > 1 {
			return fmt.Errorf("entry %s has more than one member", e.Path)
		}
		x.cur = &active{entry: e}
		if err := x.fn(e, &bounded{r: content, a: x.cur}); err != nil {
			return fmt.Errorf("extract %s: %w", e.Path, err)
		}
		return nil
	}
	if x.cur == nil {
		pr, pw := io.Pipe()
		a := &active{entry: e, pr: pr, pw: pw, tw: tar.NewWriter(pw), done: make(chan error, 1)}
		go func() {
			err := x.fn(e, pr)
			_ = pr.CloseWithError(errConsumerDone)
			a.done <- err
		}()
		x.cur = a
	}
	return x.deliver(hdr, content)
}

// deliver writes one member, relative to the entry root, to the consumer.
func (x *extractor) deliver(hdr *tar.Header, content io.Reader) error {
	a := x.cur
	if a.gone {
		return nil
	}
	prefix := a.entry.Path + "/"
	name := strings.TrimPrefix(dirName(hdr.Name), prefix)
	if name == "" || name == "/" || name == dirName(a.entry.Path) {
		return nil // the entry root itself
	}
	link := hdr.Linkname
	if hdr.Typeflag == tar.TypeLink {
		link = strings.TrimPrefix(link, prefix)
	}
	if hdr.Typeflag != tar.TypeDir {
		name = strings.TrimSuffix(name, "/")
	}
	err := a.tw.WriteHeader(portable(hdr, name, link))
	if err == nil && contentSize(hdr) > 0 {
		_, err = io.Copy(a.tw, &bounded{r: content, a: a})
	}
	if errors.Is(err, errConsumerDone) {
		if ferr := a.wait(); ferr != nil {
			return fmt.Errorf("extract %s: %w", a.entry.Path, ferr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("extract %s: %w", a.entry.Path, err)
	}
	return nil
}

func (x *extractor) end(g *group) error {
	a := x.cur
	if a == nil || a.entry.Path != g.key {
		return nil
	}
	x.cur = nil
	if a.pw != nil {
		if !a.gone {
			_ = a.tw.Close()
			_ = a.pw.Close()
		}
		if err := a.wait(); err != nil {
			return fmt.Errorf("extract %s: %w", a.entry.Path, err)
		}
	}
	if g.sum(a.entry.Kind) != a.entry.SHA256 || g.size != a.entry.Size {
		return fmt.Errorf("checksum mismatch for %s", a.entry.Path)
	}
	return nil
}

// abort stops a consumer that is still running after the scan failed.
func (x *extractor) abort(err error) {
	if a := x.cur; a != nil && a.pw != nil && !a.gone {
		_ = a.pw.CloseWithError(err)
		_ = a.wait()
	}
}

// Extract streams the entries of m accepted by want (nil: all) to fn. For db
// entries fn receives the dump as a single stream; for volume and path entries
// it receives a tar stream whose names are relative to the entry root. Each
// entry's checksum is verified once fn has consumed it; a mismatch is returned
// as "checksum mismatch for <path>", a wanted entry without members as
// "entry <path> missing from archive". The archive is read once, front to
// back.
func Extract(r io.Reader, ids []age.Identity, want func(Entry) bool, m Manifest, fn func(e Entry, content io.Reader) error) error {
	x := &extractor{entries: map[string]Entry{}, want: want, fn: fn, found: map[string]bool{}}
	for _, e := range m.Entries {
		x.entries[e.Path] = e
	}
	if err := scan(r, ids, x); err != nil {
		x.abort(err)
		return err
	}
	for _, e := range m.Entries {
		if (want == nil || want(e)) && !x.found[e.Path] {
			return fmt.Errorf("entry %s missing from archive", e.Path)
		}
	}
	return nil
}
