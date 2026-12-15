package archive

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/klauspost/compress/zstd"
)

type member struct {
	name, link string
	typ        byte
	body       string
	mode       int64
}

// dockerTar builds a tar like Docker's container archive endpoint.
func dockerTar(t *testing.T, members ...member) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range members {
		typ := m.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		mode := m.mode
		if mode == 0 {
			mode = 0o644
		}
		h := &tar.Header{
			Typeflag: typ, Name: m.name, Linkname: m.link, Mode: mode, Uid: 1000, Gid: 1001,
			ModTime: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		}
		if typ == tar.TypeReg {
			h.Size = int64(len(m.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := tw.Write([]byte(m.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func newKey(t *testing.T) *age.HybridIdentity {
	t.Helper()
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func sumHex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func volEntry(label string) Entry {
	return Entry{Kind: KindVolume, Service: "app", Name: label, Path: VolumePath("app", label)}
}

func sampleTree(t *testing.T) *bytes.Buffer {
	return dockerTar(t,
		member{name: "data/", typ: tar.TypeDir, mode: 0o755},
		member{name: "data/a", body: "alpha"},
		member{name: "data/sub/", typ: tar.TypeDir, mode: 0o750},
		member{name: "data/sub/b", body: strings.Repeat("b", 1500)},
	)
}

func writeSample(t *testing.T, id *age.HybridIdentity) ([]byte, Manifest) {
	t.Helper()
	var out bytes.Buffer
	w, err := NewWriter(&out, []age.Recipient{id.Recipient()})
	if err != nil {
		t.Fatal(err)
	}
	db, err := w.AddFile(Entry{Kind: KindDB, Service: "db", Name: "shop", Path: DBPath("db", "shop", ".sql")}, strings.NewReader("SELECT 1;\n"))
	if err != nil {
		t.Fatal(err)
	}
	vol, err := w.AddTree(volEntry("data"), sampleTree(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	m := Manifest{
		HortixVersion: "test", AgentID: "a1", AgentName: "agent", Job: "shop",
		CreatedAt: time.Date(2026, 12, 8, 3, 0, 0, 0, time.FixedZone("x", 3600)),
		Entries:   []Entry{db, vol},
	}
	if err := w.Close(m); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), m
}

func readTree(t *testing.T, r io.Reader) map[string]string {
	t.Helper()
	got := map[string]string{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return got
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		got[h.Name] = string(b)
	}
}

func TestRoundTrip(t *testing.T) {
	id := newKey(t)
	data, _ := writeSample(t, id)

	m, err := ReadManifest(bytes.NewReader(data), []age.Identity{id})
	if err != nil {
		t.Fatal(err)
	}
	if m.Format != 1 || len(m.Entries) != 2 || m.CreatedAt.Location() != time.UTC || m.CreatedAt.Hour() != 2 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	for _, e := range m.Entries {
		if e.SHA256 == "" || e.Size == 0 {
			t.Fatalf("entry without checksum: %+v", e)
		}
	}
	if m.Entries[0].SHA256 != sumHex("SELECT 1;\n") || m.Entries[0].Size != 10 {
		t.Fatalf("db checksum must be sha256 of the content: %+v", m.Entries[0])
	}
	if m.Entries[1].Size != 1505 {
		t.Fatalf("tree size = %d", m.Entries[1].Size)
	}

	var dump string
	tree := map[string]string{}
	err = Extract(bytes.NewReader(data), []age.Identity{id}, nil, m, func(e Entry, c io.Reader) error {
		if e.Kind == KindDB {
			b, err := io.ReadAll(c)
			dump = string(b)
			return err
		}
		tree = readTree(t, c)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if dump != "SELECT 1;\n" {
		t.Fatalf("dump = %q", dump)
	}
	want := map[string]string{"a": "alpha", "sub/": "", "sub/b": strings.Repeat("b", 1500)}
	if fmt.Sprint(tree) != fmt.Sprint(want) {
		t.Fatalf("tree = %v", tree)
	}

	if _, err := Verify(bytes.NewReader(data), []age.Identity{id}); err != nil {
		t.Fatal(err)
	}
}

func TestExtractWantFilterAndEarlyReturn(t *testing.T) {
	id := newKey(t)
	data, m := writeSample(t, id)
	var seen []string
	err := Extract(bytes.NewReader(data), []age.Identity{id}, func(e Entry) bool { return e.Kind == KindVolume }, m,
		func(e Entry, _ io.Reader) error { seen = append(seen, e.Path); return nil }) // never reads
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != "volumes/app/data" {
		t.Fatalf("seen = %v", seen)
	}
	boom := errors.New("boom")
	err = Extract(bytes.NewReader(data), []age.Identity{id}, nil, m, func(Entry, io.Reader) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestExclude(t *testing.T) {
	id := newKey(t)
	var out bytes.Buffer
	w, _ := NewWriter(&out, []age.Recipient{id.Recipient()})
	src := dockerTar(t,
		member{name: "data/", typ: tar.TypeDir},
		member{name: "data/cache/", typ: tar.TypeDir},
		member{name: "data/cache/x", body: "x"},
		member{name: "data/keep/", typ: tar.TypeDir},
		member{name: "data/keep/y", body: "y"},
	)
	e, err := w.AddTree(volEntry("data"), src, []string{"cache/**"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(Manifest{Entries: []Entry{e}}); err != nil {
		t.Fatal(err)
	}
	m, err := Verify(bytes.NewReader(out.Bytes()), []age.Identity{id})
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]string
	_ = Extract(bytes.NewReader(out.Bytes()), []age.Identity{id}, nil, m, func(_ Entry, c io.Reader) error {
		tree = readTree(t, c)
		return nil
	})
	if fmt.Sprint(tree) != fmt.Sprint(map[string]string{"keep/": "", "keep/y": "y"}) {
		t.Fatalf("tree = %v", tree)
	}
}

func TestAddTreeSingleFileAndLinks(t *testing.T) {
	id := newKey(t)
	var out bytes.Buffer
	w, _ := NewWriter(&out, []age.Recipient{id.Recipient()})
	file, err := w.AddTree(Entry{Kind: KindPath, Service: "app", Name: "/etc/app.conf", Path: PathPath("app", "/etc/app.conf")},
		dockerTar(t, member{name: "app.conf", body: "k=v"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := w.AddTree(Entry{Kind: KindPath, Service: "app", Name: "/srv", Path: PathPath("app", "/srv")},
		dockerTar(t,
			member{name: "srv/", typ: tar.TypeDir},
			member{name: "srv/one", body: "1"},
			member{name: "srv/link", typ: tar.TypeSymlink, link: "one"},
			member{name: "srv/hard", typ: tar.TypeLink, link: "srv/one"},
		), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(Manifest{Entries: []Entry{file, tree}}); err != nil {
		t.Fatal(err)
	}

	plain := decrypt(t, out.Bytes(), id)
	tr := tar.NewReader(bytes.NewReader(plain))
	var names []string
	links := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		links[h.Name] = h.Linkname
		if h.Name == "paths/app/srv/one" && (h.Mode != 0o644 || h.Uid != 1000 || h.Gid != 1001 || h.ModTime.Year() != 2026) {
			t.Fatalf("header not preserved: %+v", h)
		}
	}
	want := "paths/app/etc__app.conf/app.conf paths/app/srv/ paths/app/srv/one paths/app/srv/link paths/app/srv/hard manifest.json"
	if strings.Join(names, " ") != want {
		t.Fatalf("names = %v", names)
	}
	if links["paths/app/srv/hard"] != "paths/app/srv/one" || links["paths/app/srv/link"] != "one" {
		t.Fatalf("links = %v", links)
	}
	if _, err := Verify(bytes.NewReader(out.Bytes()), []age.Identity{id}); err != nil {
		t.Fatal(err)
	}
}

func decrypt(t *testing.T, data []byte, id *age.HybridIdentity) []byte {
	t.Helper()
	ar, err := age.Decrypt(bytes.NewReader(data), id)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zstd.NewReader(ar)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAddTreeRejectsUnsafePaths(t *testing.T) {
	id := newKey(t)
	for _, name := range []string{"data/../../etc/passwd", "/etc/passwd"} {
		var out bytes.Buffer
		w, _ := NewWriter(&out, []age.Recipient{id.Recipient()})
		_, err := w.AddTree(volEntry("data"), dockerTar(t, member{name: name, body: "x"}), nil)
		if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestWrongKey(t *testing.T) {
	id := newKey(t)
	data, _ := writeSample(t, id)
	other := []age.Identity{newKey(t)}
	if _, err := ReadManifest(bytes.NewReader(data), other); err == nil || !strings.Contains(err.Error(), "no identity matched") {
		t.Fatalf("ReadManifest err = %v", err)
	}
	if _, err := Verify(bytes.NewReader(data), other); err == nil || !strings.Contains(err.Error(), "no identity matched") {
		t.Fatalf("Verify err = %v", err)
	}
}

// handmade writes an archive with arbitrary members and manifest.
func handmade(t *testing.T, id *age.HybridIdentity, m Manifest, members map[string]string, order []string) []byte {
	t.Helper()
	var out bytes.Buffer
	enc, _ := age.Encrypt(&out, id.Recipient())
	zw, _ := zstd.NewWriter(enc)
	tw := tar.NewWriter(zw)
	put := func(name, body string) {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	for _, n := range order {
		put(n, members[n])
	}
	mj, _ := json.Marshal(m)
	put(manifestName, string(mj))
	_ = tw.Close()
	_ = zw.Close()
	_ = enc.Close()
	return out.Bytes()
}

func TestChecksumMismatch(t *testing.T) {
	id := newKey(t)
	e := Entry{Kind: KindDB, Service: "db", Name: "x", Path: "db/db/x.sql", SHA256: sumHex("original"), Size: 8}
	m := Manifest{Format: 1, Entries: []Entry{e}}
	data := handmade(t, id, m, map[string]string{"db/db/x.sql": "tampered"}, []string{"db/db/x.sql"})

	consumed := false
	err := Extract(bytes.NewReader(data), []age.Identity{id}, nil, m, func(_ Entry, c io.Reader) error {
		_, err := io.Copy(io.Discard, c)
		consumed = true
		return err
	})
	if err == nil || err.Error() != "checksum mismatch for db/db/x.sql" || !consumed {
		t.Fatalf("Extract err = %v (consumed %v)", err, consumed)
	}
	if _, err := Verify(bytes.NewReader(data), []age.Identity{id}); err == nil || err.Error() != "checksum mismatch for db/db/x.sql" {
		t.Fatalf("Verify err = %v", err)
	}
}

func TestVerifyTreeTamperedAndMissing(t *testing.T) {
	id := newKey(t)
	data, m := writeSample(t, id)

	// Same tree, one byte of content different, manifest copied from the original.
	var out bytes.Buffer
	w, _ := NewWriter(&out, []age.Recipient{id.Recipient()})
	_, _ = w.AddFile(m.Entries[0], strings.NewReader("SELECT 1;\n"))
	_, err := w.AddTree(volEntry("data"), dockerTar(t,
		member{name: "data/", typ: tar.TypeDir, mode: 0o755},
		member{name: "data/a", body: "alphA"},
		member{name: "data/sub/", typ: tar.TypeDir, mode: 0o750},
		member{name: "data/sub/b", body: strings.Repeat("b", 1500)},
	), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(m); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(bytes.NewReader(out.Bytes()), []age.Identity{id}); err == nil || err.Error() != "checksum mismatch for volumes/app/data" {
		t.Fatalf("err = %v", err)
	}

	// Manifest entry without members.
	m.Format = 1
	m.Entries = append(m.Entries, Entry{Kind: KindVolume, Path: "volumes/app/gone", SHA256: "00"})
	missing := handmade(t, id, m, map[string]string{}, nil)
	if _, err := Verify(bytes.NewReader(missing), []age.Identity{id}); err == nil || err.Error() != "entry db/db/shop.sql missing from archive" {
		t.Fatalf("err = %v", err)
	}
	if _, err := Verify(bytes.NewReader(data), []age.Identity{id}); err != nil {
		t.Fatal(err)
	}
}

func TestWriterLifecycle(t *testing.T) {
	id := newKey(t)
	var out bytes.Buffer
	w, _ := NewWriter(&out, []age.Recipient{id.Recipient()})
	if err := w.Close(Manifest{}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(Manifest{}); err == nil {
		t.Fatal("second Close must fail")
	}
	e := Entry{Kind: KindDB, Path: "db/a/b.sql"}
	if _, err := w.AddFile(e, strings.NewReader("x")); err == nil {
		t.Fatal("AddFile after Close must fail")
	}
	if _, err := w.AddTree(volEntry("x"), strings.NewReader(""), nil); err == nil {
		t.Fatal("AddTree after Close must fail")
	}
	m, err := ReadManifest(bytes.NewReader(out.Bytes()), []age.Identity{id})
	if err != nil || m.Format != 1 || m.Entries == nil {
		t.Fatalf("m = %+v, err = %v", m, err)
	}
}

func TestManifestJSONFields(t *testing.T) {
	b, err := json.Marshal(Manifest{Entries: []Entry{{Kind: KindDB}}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, f := range []string{`"format"`, `"hortix_version"`, `"agent_id"`, `"agent_name"`, `"job"`, `"created_at"`, `"entries"`, `"kind"`, `"service"`, `"name"`, `"path"`, `"sha256"`, `"size"`} {
		if !strings.Contains(s, f) {
			t.Errorf("missing %s in %s", f, s)
		}
	}
	for _, f := range []string{`"image"`, `"db_kind"`, `"volume_name"`, `"mount_destination"`, `"recipients"`} {
		if strings.Contains(s, f) {
			t.Errorf("%s must be omitted when empty", f)
		}
	}
}

func TestManifestRecipientsJSON(t *testing.T) {
	b, err := json.Marshal(Manifest{Recipients: []string{"age1abc"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"recipients":["age1abc"]`) {
		t.Errorf("recipients missing in %s", b)
	}
}

type failWriter struct {
	n   int
	err error
}

func (f *failWriter) Write(p []byte) (int, error) {
	if f.n <= 0 {
		return 0, f.err
	}
	n := min(len(p), f.n)
	f.n -= n
	if n < len(p) {
		return n, f.err
	}
	return n, nil
}

func TestENOSPCPropagates(t *testing.T) {
	id := newKey(t)
	fw := &failWriter{n: 4000, err: fmt.Errorf("write scratch: %w", syscall.ENOSPC)}
	w, err := NewWriter(fw, []age.Recipient{id.Recipient()})
	if err != nil {
		t.Fatal(err)
	}
	var rnd bytes.Buffer
	for i := range 200000 {
		fmt.Fprintf(&rnd, "%d-%x\n", i, sha256.Sum256([]byte{byte(i), byte(i >> 8), byte(i >> 16)}))
	}
	_, err = w.AddFile(Entry{Kind: KindDB, Path: "db/a/b.sql"}, &rnd)
	if err == nil {
		err = w.Close(Manifest{})
	}
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("err = %v", err)
	}
}

func TestName(t *testing.T) {
	ts := time.Date(2026, 12, 8, 3, 0, 0, 0, time.FixedZone("CET", 3600))
	n := Name("shop", ts)
	if n != "shop-20261208T020000Z.tar.zst.age" {
		t.Fatal(n)
	}
	job, got, ok := ParseName(n)
	if !ok || job != "shop" || !got.Equal(ts) {
		t.Fatalf("ParseName = %q %v %v", job, got, ok)
	}
	job, _, ok = ParseName(Name("my-shop_2", ts))
	if !ok || job != "my-shop_2" {
		t.Fatalf("hyphenated job: %q %v", job, ok)
	}
	for _, bad := range []string{"shop-garbage", "shop-20261208T020000Z.tar.zst", "-20261208T020000Z.tar.zst.age", "shop-20261308T020000Z.tar.zst.age", ""} {
		if _, _, ok := ParseName(bad); ok {
			t.Errorf("ParseName(%q) must fail", bad)
		}
	}
}

func TestPaths(t *testing.T) {
	if got := PathPath("app", "/var/www/storage"); got != "paths/app/var__www__storage" {
		t.Fatal(got)
	}
	if DBPath("db", "shop", ".sql") != "db/db/shop.sql" || GlobalsPath("db") != "db/db/_globals.sql" || VolumePath("app", "data") != "volumes/app/data" {
		t.Fatal("path helpers")
	}
}

func TestClassicX25519RoundTrip(t *testing.T) {
	id, err := age.ParseX25519Identity("AGE-SECRET-KEY-1FRT9JE8YVNFQLXKVG64WAG5G3A37PFQ79EXDZ7UPTQ2TWWV6YYPSHVGLRJ")
	if err != nil {
		t.Fatal(err)
	}
	rcpt, err := age.ParseX25519Recipient("age1hwz5ggp5g5z0tzvyc9wexh3ane5gdchjykfgz5z49dtgl8f8pe5sewg7sr") //nolint:staticcheck // production keys are classic X25519; covered on purpose
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, err := NewWriter(&out, []age.Recipient{rcpt})
	if err != nil {
		t.Fatal(err)
	}
	e, err := w.AddFile(Entry{Kind: KindDB, Path: DBPath("db", "x", ".sql")}, strings.NewReader("dump"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(Manifest{Entries: []Entry{e}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(bytes.NewReader(out.Bytes()), []age.Identity{id}); err != nil {
		t.Fatal(err)
	}
}

// spyReader lists the spool directory while AddFile is reading from it.
type spyReader struct {
	dir   string
	seen  []string
	read  bool
	inner io.Reader
}

func (s *spyReader) Read(p []byte) (int, error) {
	if !s.read {
		s.read = true
		entries, _ := os.ReadDir(s.dir)
		for _, e := range entries {
			s.seen = append(s.seen, e.Name())
		}
	}
	return s.inner.Read(p)
}

func TestAddFileSpoolDir(t *testing.T) {
	id := newKey(t)
	dir := t.TempDir()
	var out bytes.Buffer
	w, _ := NewWriter(&out, []age.Recipient{id.Recipient()})
	w.SpoolDir = dir
	spy := &spyReader{dir: dir, inner: strings.NewReader("dump")}
	if _, err := w.AddFile(Entry{Kind: KindDB, Path: DBPath("db", "x", ".sql")}, spy); err != nil {
		t.Fatal(err)
	}
	if len(spy.seen) != 1 || !strings.HasPrefix(spy.seen[0], "hortix-spool-") {
		t.Fatalf("spool file not created in SpoolDir while reading: %v", spy.seen)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("spool file not removed: %v", left)
	}
}
