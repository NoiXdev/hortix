package archive

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/klauspost/compress/zstd"
)

// rawTarHeader is a ustar header block, for members tar.Writer refuses to
// write.
func rawTarHeader(name string, typ byte, size int) []byte {
	b := make([]byte, 512)
	copy(b[0:], name)
	copy(b[100:], "0000600\x00")
	copy(b[108:], "0000000\x00")
	copy(b[116:], "0000000\x00")
	copy(b[124:], fmt.Sprintf("%011o\x00", size))
	copy(b[136:], "00000000000\x00")
	b[156] = typ
	copy(b[257:], "ustar\x0000")
	for i := 148; i < 156; i++ {
		b[i] = ' '
	}
	sum := 0
	for _, c := range b {
		sum += int(c)
	}
	copy(b[148:], fmt.Sprintf("%06o\x00 ", sum))
	return b
}

func paxRecord(k, v string) string {
	s := " " + k + "=" + v + "\n"
	n := len(s)
	for l := len(fmt.Sprint(n)) + len(s); l != n; l = len(fmt.Sprint(n)) + len(s) {
		n = l
	}
	return fmt.Sprint(n) + s
}

// sparseArchive holds a volume entry whose one member is a GNU sparse file:
// one byte in the archive, logical bytes when read.
func sparseArchive(t *testing.T, id *age.HybridIdentity, logical int) ([]byte, Manifest) {
	t.Helper()
	e := volEntry("v")
	e.Size, e.SHA256 = 1, sumHex("x")
	m := Manifest{Format: 1, Entries: []Entry{e}}
	var tarBuf bytes.Buffer
	recs := paxRecord("GNU.sparse.map", fmt.Sprintf("%d,1", logical-1)) + paxRecord("GNU.sparse.numblocks", "1") +
		paxRecord("GNU.sparse.size", fmt.Sprint(logical))
	tarBuf.Write(rawTarHeader("PaxHeaders/big", 'x', len(recs)))
	body := make([]byte, (len(recs)+511)/512*512)
	copy(body, recs)
	tarBuf.Write(body)
	tw := tar.NewWriter(&tarBuf)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: e.Path + "/big", Mode: 0o600, Size: 1}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte("X"))
	mj, _ := json.Marshal(m)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: manifestName, Mode: 0o600, Size: int64(len(mj))}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write(mj)
	_ = tw.Close()

	var out bytes.Buffer
	enc, _ := age.Encrypt(&out, id.Recipient())
	zw, _ := zstd.NewWriter(enc)
	_, _ = zw.Write(tarBuf.Bytes())
	_ = zw.Close()
	_ = enc.Close()
	return out.Bytes(), m
}

// A sparse member expands far beyond its bytes in the archive; Hortix
// never writes one, so every reader refuses it (finding 8).
func TestSparseMembersRefused(t *testing.T) {
	id := newKey(t)
	data, m := sparseArchive(t, id, 1<<20)
	ids := []age.Identity{id}

	if _, err := Verify(bytes.NewReader(data), ids); err == nil || !strings.Contains(err.Error(), "sparse") {
		t.Fatalf("Verify err = %v, want a sparse refusal", err)
	}
	if _, err := ReadManifest(bytes.NewReader(data), ids); err == nil || !strings.Contains(err.Error(), "sparse") {
		t.Fatalf("ReadManifest err = %v, want a sparse refusal", err)
	}
	delivered := 0
	err := Extract(bytes.NewReader(data), ids, nil, m, func(_ Entry, c io.Reader) error {
		n, err := io.Copy(io.Discard, c)
		delivered += int(n)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "sparse") {
		t.Fatalf("Extract err = %v, want a sparse refusal", err)
	}
	if delivered > 1024 {
		t.Errorf("delivered %d bytes of a sparse member", delivered)
	}
}

// Extract stops an entry at its manifest size instead of delivering more
// and finding the mismatch at the end.
func TestExtractStopsAtManifestSize(t *testing.T) {
	id := newKey(t)
	body := strings.Repeat("A", 4096)
	e := Entry{Kind: KindDB, Service: "db", Name: "x", Path: "db/db/x.sql", SHA256: sumHex("AAA"), Size: 3}
	m := Manifest{Format: 1, Entries: []Entry{e}}
	data := handmade(t, id, m, map[string]string{e.Path: body}, []string{e.Path})

	delivered := 0
	err := Extract(bytes.NewReader(data), []age.Identity{id}, nil, m, func(_ Entry, c io.Reader) error {
		n, err := io.Copy(io.Discard, c)
		delivered += int(n)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "larger than the manifest says") {
		t.Fatalf("Extract err = %v", err)
	}
	if delivered > 3 {
		t.Errorf("delivered %d bytes, manifest size 3", delivered)
	}
}

// A frame that asks for a huge decoding window is refused instead of
// making the reader allocate it.
func TestHugeZstdWindowRefused(t *testing.T) {
	id := newKey(t)
	payload := []byte("hortix")
	// A zstd frame by hand: no single segment, window log 28 (256 MiB), one
	// last raw block. zstd allows up to 512 MiB by default.
	frame := []byte{0x28, 0xB5, 0x2F, 0xFD, 0x00, 18 << 3}
	frame = append(frame, 6<<3|1, 0, 0) // block header: last, raw, 6 bytes
	if len(payload) != 6 {
		t.Fatal("the block header assumes a 6-byte payload")
	}
	frame = append(frame, payload...)
	var out bytes.Buffer
	enc, _ := age.Encrypt(&out, id.Recipient())
	_, _ = enc.Write(frame)
	_ = enc.Close()
	if _, err := ReadManifest(bytes.NewReader(out.Bytes()), []age.Identity{id}); err == nil || !strings.Contains(err.Error(), "window") {
		t.Fatalf("ReadManifest err = %v, want a window refusal", err)
	}
}
