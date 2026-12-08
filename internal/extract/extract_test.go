package extract

import (
	"archive/tar"
	"bytes"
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
	if err := os.Symlink("/etc", filepath.Join(dest, "oldlink")); err != nil {
		t.Fatal(err)
	}
	tr := buildTar(t, dir("data/", 0o755), file("data/a.txt", "hello", 0o644))
	if err := Into(dest, tr, true); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := names(t, dest); len(got) != 1 || got[0] != "data" {
		t.Fatalf("dest entries = %v, want [data]", got)
	}
	if got := readFile(t, filepath.Join(dest, "data", "a.txt")); got != "hello" {
		t.Fatalf("content = %q", got)
	}
	if _, err := os.Lstat("/etc/passwd"); err != nil {
		t.Fatalf("clean followed a symlink: %v", err)
	}
}

func TestIntoWithoutCleanKeepsExisting(t *testing.T) {
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dest, "keep"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Into(dest, buildTar(t, file("new", "n", 0o644)), false); err != nil {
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
	if err := Into(dest, buildTar(t), true); err != nil {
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

func TestIntoDestMustExistAsDir(t *testing.T) {
	base := t.TempDir()
	notDir := filepath.Join(base, "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, dest := range map[string]string{
		"missing":   filepath.Join(base, "missing"),
		"not-a-dir": notDir,
	} {
		t.Run(name, func(t *testing.T) {
			if err := Into(dest, buildTar(t, file("a", "a", 0o644)), false); err == nil {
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
			err := Into(dest, buildTar(t, tt.entry, file("after", "x", 0o644)), false)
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
			err := Into(dest, tr, true)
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
	err := Into(dest, buildTar(t, file("alias/f", "x", 0o644)), false)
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
		if err := Into(dest, tr, false); err != nil {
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
		err := Into(dest, buildTar(t, hardlink("b", "nope")), false)
		if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("target is symlink", func(t *testing.T) {
		dest := t.TempDir()
		tr := buildTar(t, symlink("s", "/etc/passwd"), hardlink("b", "s"))
		err := Into(dest, tr, false)
		if err == nil || !strings.Contains(err.Error(), "unsafe path in archive") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("linkname below symlink", func(t *testing.T) {
		dest := t.TempDir()
		tr := buildTar(t, symlink("s", "/etc"), hardlink("b", "s/passwd"))
		err := Into(dest, tr, false)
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
	if err := Into(dest, tr, false); err != nil {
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
	if err := Into(dest, buildTar(t, d, f), false); err != nil {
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
	if err := Into(dest, buildTar(t, file("f", "x", 0o666)), false); err != nil {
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
	if err := os.WriteFile(filepath.Join(dest, "f"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(dest, "l")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dest, "d"), 0o700); err != nil {
		t.Fatal(err)
	}
	tr := buildTar(t, dir("./", 0o755), dir("d/", 0o755), dir("d/", 0o755),
		file("f", "new", 0o644), file("l", "now a file", 0o644))
	if err := Into(dest, tr, false); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := readFile(t, filepath.Join(dest, "f")); got != "new" {
		t.Fatalf("f = %q", got)
	}
	fi, err := os.Lstat(filepath.Join(dest, "l"))
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("l not replaced by regular file: %v %v", fi, err)
	}
	if got := readFile(t, "/etc/hosts"); got == "now a file" {
		t.Fatal("wrote through symlink")
	}
}
