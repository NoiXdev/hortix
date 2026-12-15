package archive

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"

	"filippo.io/age"
	"github.com/klauspost/compress/zstd"
)

// maxZstdWindow bounds the decoding window a frame may ask for. The writer
// uses zstd's default level (an 8 MiB window); a larger request is refused
// instead of allocated.
const maxZstdWindow = 64 << 20

// open decrypts and decompresses r. The returned func must be called to
// release the decoder.
func open(r io.Reader, ids []age.Identity) (io.Reader, func(), error) {
	ar, err := age.Decrypt(r, ids...)
	if err != nil {
		var noMatch *age.NoIdentityMatchError
		if errors.As(err, &noMatch) {
			return nil, nil, fmt.Errorf("decrypt archive: no identity matched: %w", err)
		}
		return nil, nil, fmt.Errorf("decrypt archive: %w", err)
	}
	zr, err := zstd.NewReader(ar, zstd.WithDecoderMaxWindow(maxZstdWindow))
	if err != nil {
		return nil, nil, fmt.Errorf("decompress archive: %w", err)
	}
	return zr, zr.Close, nil
}

// group accumulates the checksums of one entry while the stream is scanned.
type group struct {
	key     string
	raw     hash.Hash // over tar member bytes (trees)
	content hash.Hash // over content bytes (db files)
	size    int64     // content bytes
	members int
}

func (g *group) write(p []byte) {
	g.raw.Write(p)
	g.content.Write(p)
	g.size += int64(len(p))
}

func (g *group) sum(k EntryKind) string {
	h := g.raw
	if k.isFile() {
		h = g.content
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// recorder sits between the decompressed stream and tar.Reader. While
// capturing it keeps the bytes tar.Reader consumes (padding and headers);
// otherwise it feeds them to the current group.
type recorder struct {
	r       io.Reader
	capture bool
	buf     bytes.Buffer
	cur     *group
}

func (c *recorder) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	switch {
	case n == 0:
	case c.capture:
		c.buf.Write(p[:n])
	case c.cur != nil:
		c.cur.write(p[:n])
	}
	return n, err
}

// visitor receives the members of an archive.
type visitor interface {
	// member is called for every member; key is the entry path it belongs to
	// ("" for non-entry members such as the manifest). content yields the
	// member's content; whatever is left unread is drained afterwards.
	member(key string, g *group, hdr *tar.Header, content io.Reader) error
	// end is called once all bytes of an entry have been seen.
	end(g *group) error
}

// scan walks the whole archive, computes entry checksums and drives v. After
// the tar trailer it reads the stream to its end so that age and zstd can
// authenticate everything.
func scan(r io.Reader, ids []age.Identity, v visitor) error {
	plain, closeFn, err := open(r, ids)
	if err != nil {
		return err
	}
	defer closeFn()
	rec := &recorder{r: plain}
	tr := tar.NewReader(rec)
	seen := map[string]bool{}
	var cur *group
	prevPad := 0
	finish := func() error {
		g := cur
		cur, rec.cur = nil, nil
		if g == nil {
			return nil
		}
		return v.end(g)
	}
	for {
		rec.capture = true
		rec.buf.Reset()
		hdr, err := tr.Next()
		data := rec.buf.Bytes()
		pad := min(prevPad, len(data))
		if cur != nil {
			cur.raw.Write(data[:pad])
		}
		head := data[pad:]
		prevPad = 0
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		if isSparse(hdr) {
			// A sparse member reads as far more bytes than the archive
			// holds, past the manifest's size check; Hortix never writes one.
			return fmt.Errorf("read archive: member %s is sparse; Hortix archives have no sparse members", hdr.Name)
		}
		key := entryKey(hdr.Name)
		if cur != nil && cur.key != key {
			if err := finish(); err != nil {
				return err
			}
		}
		if key != "" && cur == nil {
			if seen[key] {
				return fmt.Errorf("members of entry %s are not contiguous", key)
			}
			seen[key] = true
			cur = &group{key: key, raw: sha256.New(), content: sha256.New()}
		}
		if cur != nil {
			cur.raw.Write(head)
			cur.members++
		}
		rec.cur, rec.capture = cur, false
		if err := v.member(key, cur, hdr, tr); err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, tr); err != nil { //nolint:gosec // streamed to Discard
			return fmt.Errorf("read archive: %w", err)
		}
		prevPad = blockPadding(contentSize(hdr))
	}
	if err := finish(); err != nil {
		return err
	}
	rec.cur = nil
	if _, err := io.Copy(io.Discard, plain); err != nil {
		return fmt.Errorf("read archive: %w", err)
	}
	return nil
}
