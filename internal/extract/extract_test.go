package extract

import (
	"archive/tar"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type entry struct {
	hdr  tar.Header
	body string
}

func buildTar(t *testing.T, entries ...entry) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := e.hdr
		if h.Typeflag == tar.TypeReg || h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func file(name, body string, mode int64) entry {
	return entry{hdr: tar.Header{Name: name, Mode: mode, Typeflag: tar.TypeReg}, body: body}
}

func dir(name string, mode int64) entry {
	return entry{hdr: tar.Header{Name: name, Mode: mode, Typeflag: tar.TypeDir}}
}

func symlink(name, target string) entry {
	return entry{hdr: tar.Header{Name: name, Linkname: target, Typeflag: tar.TypeSymlink, Mode: 0o777}}
}

func hardlink(name, target string) entry {
	return entry{hdr: tar.Header{Name: name, Linkname: target, Typeflag: tar.TypeLink}}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // test helper reads t.TempDir paths
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// outside is a directory beside dest holding a sentinel file; symlinks
// pointing at it let tests prove that nothing is ever written through a link.
type outside struct {
	dir, sentinel string
}

func newOutside(t *testing.T) outside {
	t.Helper()
	o := outside{dir: t.TempDir()}
	o.sentinel = filepath.Join(o.dir, "sentinel")
	if err := os.WriteFile(o.sentinel, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(o.sentinel, time.Unix(1000, 0), time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	return o
}

func (o outside) assertIntact(t *testing.T) {
	t.Helper()
	if got := readFile(t, o.sentinel); got != "precious" {
		t.Errorf("sentinel content = %q", got)
	}
	fi, err := os.Stat(o.sentinel)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode() != 0o600 {
		t.Errorf("sentinel mode = %v, want 0600", fi.Mode())
	}
	if !fi.ModTime().Equal(time.Unix(1000, 0)) {
		t.Errorf("sentinel mtime = %v", fi.ModTime())
	}
	if got := names(t, o.dir); len(got) != 1 {
		t.Errorf("outside dir entries = %v, want only sentinel", got)
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range des {
		out = append(out, d.Name())
	}
	return out
}

func TestIntoCleanReplacesContents(t *testing.T) {
	dest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dest, "old", "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "old", "sub", "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := newOutside(t)
	if err := os.Symlink(outside.dir, filepath.Join(dest, "oldlink")); err != nil {
		t.Fatal(err)
	}
	tr := buildTar(t, dir("data/", 0o755), file("data/a.txt", "hello", 0o644))
	if err := Into(dest, tr, Options{Clean: true}); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := names(t, dest); len(got) != 1 || got[0] != "data" {
		t.Fatalf("dest entries = %v, want [data]", got)
	}
	if got := readFile(t, filepath.Join(dest, "data", "a.txt")); got != "hello" {
		t.Fatalf("content = %q", got)
	}
	outside.assertIntact(t)
}

func TestIntoWithoutCleanKeepsExisting(t *testing.T) {
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dest, "keep"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Into(dest, buildTar(t, file("new", "n", 0o644)), Options{}); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dest); len(got) != 2 {
		t.Fatalf("entries = %v, want keep and new", got)
	}
}

func TestIntoCleanKeepsDestItself(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "mount")
	if err := os.Mkdir(dest, 0o750); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Into(dest, buildTar(t), Options{Clean: true}); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("dest removed: %v", err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("dest was recreated")
	}
	if got := names(t, dest); len(got) != 0 {
		t.Fatalf("dest not emptied: %v", got)
	}
}

func TestIntoDestMustExist(t *testing.T) {
	base := t.TempDir()
	notDir := filepath.Join(base, "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, dest := range map[string]string{
		"missing":                 filepath.Join(base, "missing"),
		"file with a tree stream": notDir,
	} {
		t.Run(name, func(t *testing.T) {
			if err := Into(dest, buildTar(t, file("a", "a", 0o644)), Options{}); err == nil {
				t.Fatal("expected error")
			}
		})
	}
	if _, err := os.Lstat(filepath.Join(base, "missing")); err == nil {
		t.Fatal("missing dest was created")
	}
}

func TestIntoRejectsUnsafeNames(t *testing.T) {
	tests := []struct {
		name  string
		entry entry
	}{
		{"dotdot", file("../evil", "x", 0o644)},
		{"nested dotdot", file("a/../../evil", "x", 0o644)},
		{"absolute", file("/abs/evil", "x", 0o644)},
		{"dotdot dir", dir("../evildir/", 0o755)},
		{"dotdot symlink", symlink("../evil", "x")},
		{"hardlink dotdot linkname", hardlink("l", "../outside")},
		{"hardlink absolute linkname", hardlink("l", "/etc/passwd")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parent := t.TempDir()
			dest := filepath.Join(parent, "dest")
			if err := os.Mkdir(dest, 0o750); err != nil {
				t.Fatal(err)
			}
			err := Into(dest, buildTar(t, tt.entry, file("after", "x", 0o644)), Options{})
			if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
				t.Fatalf("err = %v, want unsafe path in archive", err)
			}
			if got := names(t, parent); len(got) != 1 {
				t.Fatalf("parent gained entries: %v", got)
			}
			if got := names(t, dest); len(got) != 0 {
				t.Fatalf("dest gained entries: %v", got)
			}
		})
	}
}

func TestIntoSymlinkEscapeNotFollowed(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "dest")
	outside := filepath.Join(parent, "outside")
	for _, d := range []string{dest, outside} {
		if err := os.Mkdir(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name   string
		target string
	}{
		{"outside", outside},
		{"inside", dest},
		{"relative", "../outside"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := buildTar(t, symlink("link", tt.target), file("link/pwned", "x", 0o644))
			err := Into(dest, tr, Options{Clean: true})
			if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
				t.Fatalf("err = %v, want unsafe path in archive", err)
			}
			got, lerr := os.Readlink(filepath.Join(dest, "link"))
			if lerr != nil || got != tt.target {
				t.Fatalf("symlink = %q, %v; want created verbatim as %q", got, lerr, tt.target)
			}
			if got := names(t, outside); len(got) != 0 {
				t.Fatalf("write went through link: %v", got)
			}
		})
	}
}

func TestIntoEntryBelowExistingSymlinkRejected(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "dest")
	if err := os.MkdirAll(filepath.Join(dest, "real"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dest, "alias")); err != nil {
		t.Fatal(err)
	}
	err := Into(dest, buildTar(t, file("alias/f", "x", 0o644)), Options{})
	if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
		t.Fatalf("err = %v, want unsafe path in archive", err)
	}
	if got := names(t, filepath.Join(dest, "real")); len(got) != 0 {
		t.Fatalf("write went through inside-pointing symlink: %v", got)
	}
}

func TestIntoHardlinks(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		dest := t.TempDir()
		tr := buildTar(t, file("a", "same", 0o644), hardlink("b", "a"))
		if err := Into(dest, tr, Options{}); err != nil {
			t.Fatal(err)
		}
		ai, _ := os.Stat(filepath.Join(dest, "a"))
		bi, err := os.Stat(filepath.Join(dest, "b"))
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(ai, bi) {
			t.Fatal("b is not a hardlink to a")
		}
	})
	t.Run("target missing", func(t *testing.T) {
		dest := t.TempDir()
		err := Into(dest, buildTar(t, hardlink("b", "nope")), Options{})
		if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("target is symlink", func(t *testing.T) {
		dest := t.TempDir()
		tr := buildTar(t, symlink("s", "/etc/passwd"), hardlink("b", "s"))
		err := Into(dest, tr, Options{})
		if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("linkname below symlink", func(t *testing.T) {
		dest := t.TempDir()
		tr := buildTar(t, symlink("s", "/etc"), hardlink("b", "s/passwd"))
		err := Into(dest, tr, Options{})
		if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestIntoSkipsSpecialFiles(t *testing.T) {
	dest := t.TempDir()
	tr := buildTar(t,
		entry{hdr: tar.Header{Name: "fifo", Typeflag: tar.TypeFifo, Mode: 0o644}},
		entry{hdr: tar.Header{Name: "chr", Typeflag: tar.TypeChar, Mode: 0o644, Devmajor: 1, Devminor: 3}},
		entry{hdr: tar.Header{Name: "blk", Typeflag: tar.TypeBlock, Mode: 0o644}},
		file("regular", "r", 0o644),
	)
	if err := Into(dest, tr, Options{}); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := names(t, dest); len(got) != 1 || got[0] != "regular" {
		t.Fatalf("entries = %v, want [regular]", got)
	}
}

func TestIntoPreservesModeAndMtime(t *testing.T) {
	dest := t.TempDir()
	fileTime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	dirTime := time.Date(2019, 6, 7, 8, 9, 10, 0, time.UTC)
	f := file("d/f", "x", 0o4755)
	f.hdr.ModTime = fileTime
	d := dir("d/", 0o750)
	d.hdr.ModTime = dirTime
	if err := Into(dest, buildTar(t, d, f), Options{}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dest, "d", "f"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fi.Mode(), os.FileMode(0o755)|os.ModeSetuid; got != want {
		t.Errorf("file mode = %v, want %v", got, want)
	}
	if !fi.ModTime().Equal(fileTime) {
		t.Errorf("file mtime = %v, want %v", fi.ModTime(), fileTime)
	}
	di, err := os.Stat(filepath.Join(dest, "d"))
	if err != nil {
		t.Fatal(err)
	}
	if got := di.Mode().Perm(); got != 0o750 {
		t.Errorf("dir mode = %v, want 0750", got)
	}
	if !di.ModTime().Equal(dirTime) {
		t.Errorf("dir mtime = %v, want %v (children bumped it?)", di.ModTime(), dirTime)
	}
}

func TestIntoMasksNoUmask(t *testing.T) {
	dest := t.TempDir()
	if err := Into(dest, buildTar(t, file("f", "x", 0o666)), Options{}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dest, "f"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o666 {
		t.Fatalf("mode = %v, want 0666", got)
	}
}

func TestIntoReplacesExistingAndKeepsExistingDir(t *testing.T) {
	dest := t.TempDir()
	out := newOutside(t)
	if err := os.WriteFile(filepath.Join(dest, "f"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out.sentinel, filepath.Join(dest, "l")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dest, "d"), 0o700); err != nil {
		t.Fatal(err)
	}
	tr := buildTar(t, dir("./", 0o755), dir("d/", 0o755), dir("d/", 0o755),
		file("f", "new", 0o644), file("l", "now a file", 0o644))
	if err := Into(dest, tr, Options{}); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := readFile(t, filepath.Join(dest, "f")); got != "new" {
		t.Fatalf("f = %q", got)
	}
	fi, err := os.Lstat(filepath.Join(dest, "l"))
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("l not replaced by regular file: %v %v", fi, err)
	}
	if got := readFile(t, filepath.Join(dest, "l")); got != "now a file" {
		t.Fatalf("l = %q", got)
	}
	di, err := os.Lstat(filepath.Join(dest, "d"))
	if err != nil || !di.IsDir() || di.Mode().Perm() != 0o755 {
		t.Fatalf("d = %v, %v; want directory 0755", di, err)
	}
	out.assertIntact(t)
}

func TestIntoDirReplacedLaterKeepsMetadataInside(t *testing.T) {
	dirTime := time.Date(2019, 6, 7, 8, 9, 10, 0, time.UTC)
	fileTime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	mkDir := func(name string, mode int64) entry {
		d := dir(name, mode)
		d.hdr.ModTime = dirTime
		return d
	}
	tests := []struct {
		name    string
		entries func(o outside) []entry
		check   func(t *testing.T, dest string)
	}{
		{
			name: "final component replaced by symlink to file",
			entries: func(o outside) []entry {
				return []entry{mkDir("d/", 0o4777), symlink("d", o.sentinel)}
			},
		},
		{
			name: "final component replaced by symlink to dir",
			entries: func(o outside) []entry {
				return []entry{mkDir("d/", 0o4777), symlink("d", o.dir)}
			},
		},
		{
			name: "final component replaced by symlink to nonexistent absolute path",
			entries: func(_ outside) []entry {
				return []entry{mkDir("d/", 0o4777), symlink("d", "/nonexistent-hortix-target")}
			},
		},
		{
			name: "ancestor replaced by symlink",
			entries: func(o outside) []entry {
				return []entry{mkDir("d/", 0o755), mkDir("d/sub/", 0o4777), symlink("d", o.dir)}
			},
		},
		{
			name: "final component replaced by hardlink",
			entries: func(_ outside) []entry {
				return []entry{file("src", "s", 0o600), mkDir("d/", 0o4777), hardlink("d", "src")}
			},
			check: func(t *testing.T, dest string) {
				fi, err := os.Stat(filepath.Join(dest, "d"))
				if err != nil || fi.Mode().Perm() != 0o600 {
					t.Errorf("hardlink mode = %v, %v; want 0600", fi, err)
				}
			},
		},
		{
			name: "final component replaced by regular file",
			entries: func(_ outside) []entry {
				f := file("d", "x", 0o600)
				f.hdr.ModTime = fileTime
				return []entry{mkDir("d/", 0o755), f}
			},
			check: func(t *testing.T, dest string) {
				fi, err := os.Lstat(filepath.Join(dest, "d"))
				if err != nil || !fi.Mode().IsRegular() {
					t.Fatalf("d = %v, %v", fi, err)
				}
				if fi.Mode().Perm() != 0o600 || !fi.ModTime().Equal(fileTime) {
					t.Errorf("file metadata = %v %v, want 0600 %v", fi.Mode(), fi.ModTime(), fileTime)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dest := t.TempDir()
			o := newOutside(t)
			if err := Into(dest, buildTar(t, tt.entries(o)...), Options{}); err != nil {
				t.Fatalf("Into: %v", err)
			}
			o.assertIntact(t)
			if tt.check != nil {
				tt.check(t, dest)
			}
		})
	}
}

func TestIntoChownErrorsOnlyFatalWhenPrivileged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs an unprivileged user to provoke a chown failure")
	}
	// An unprivileged user cannot hand a file to uid 0.
	f := file("f", "x", 0o644)
	f.hdr.Uid, f.hdr.Gid = 0, 0
	devOf := func(fs.FileInfo) uint64 { return 0 }

	t.Run("privileged propagates", func(t *testing.T) {
		err := into(t.TempDir(), buildTar(t, f), Options{}, options{devOf: devOf, chownErrors: true})
		if err == nil || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("err = %v, want permission error", err)
		}
	})
	t.Run("unprivileged ignores", func(t *testing.T) {
		if err := into(t.TempDir(), buildTar(t, f), Options{}, options{devOf: devOf}); err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
	})
}

// fakeMount makes every directory named "mnt" look like a nested mount on
// another device.
func fakeMount(fi fs.FileInfo) uint64 {
	if fi.Name() == "mnt" {
		return 99
	}
	return 1
}

func TestIntoCleanKeepsNestedMounts(t *testing.T) {
	dest := t.TempDir()
	for _, d := range []string{"mnt", "keepdir/mnt", "plain/inner", "outer"} {
		if err := os.MkdirAll(filepath.Join(dest, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"mnt/data", "keepdir/mnt/data", "keepdir/other", "plain/inner/f", "top", "outer/f"} {
		if err := os.WriteFile(filepath.Join(dest, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("mnt", filepath.Join(dest, "ln")); err != nil {
		t.Fatal(err)
	}
	opt := options{devOf: fakeMount}
	if err := into(dest, buildTar(t), Options{Clean: true}, opt); err != nil {
		t.Fatal(err)
	}
	var left []string
	_ = filepath.WalkDir(dest, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dest, p)
		if rel != "." {
			left = append(left, rel)
		}
		return nil
	})
	want := []string{"keepdir", filepath.Join("keepdir", "mnt"), filepath.Join("keepdir", "mnt", "data"), "mnt", filepath.Join("mnt", "data")}
	if strings.Join(left, ",") != strings.Join(want, ",") {
		t.Fatalf("left after clean = %v, want %v", left, want)
	}
}

func TestIntoSkipsEntriesBelowNestedMounts(t *testing.T) {
	dest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dest, "a", "mnt"), 0o750); err != nil {
		t.Fatal(err)
	}
	tr := buildTar(t,
		dir("a/mnt/", 0o755),
		file("a/mnt/f", "skipped", 0o644),
		dir("a/mnt/sub/", 0o755),
		symlink("a/mnt/l", "x"),
		file("a/ok", "kept", 0o644),
		file("plain/f", "kept", 0o644),
	)
	if err := into(dest, tr, Options{}, options{devOf: fakeMount}); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := names(t, filepath.Join(dest, "a", "mnt")); len(got) != 0 {
		t.Fatalf("mount point gained entries: %v", got)
	}
	if got := readFile(t, filepath.Join(dest, "a", "ok")); got != "kept" {
		t.Fatalf("a/ok = %q", got)
	}
	if got := readFile(t, filepath.Join(dest, "plain", "f")); got != "kept" {
		t.Fatalf("plain/f = %q", got)
	}
}

func TestIntoSameDeviceDirsBehaveAsBefore(t *testing.T) {
	dest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dest, "old", "deep"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "old", "deep", "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tr := buildTar(t, file("new/f", "n", 0o644))
	if err := into(dest, tr, Options{Clean: true}, options{devOf: fakeMount}); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dest); len(got) != 1 || got[0] != "new" {
		t.Fatalf("entries = %v, want [new]", got)
	}
}
