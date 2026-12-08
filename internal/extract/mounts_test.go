package extract

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sameDevice makes every file look like it lives on one device, as local
// named volumes and same-filesystem bind mounts do.
func sameDevice(fs.FileInfo) uint64 { return 1 }

// mountinfoFor returns a mountinfo source listing dest itself plus the given
// mount points (relative to dest, already escaped as the kernel does).
func mountinfoFor(t *testing.T, dest string, rels ...string) func() ([]byte, error) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dest)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	line := func(id int, mp string) {
		fmt.Fprintf(&b, "%d 1 0:%d / %s rw,relatime shared:1 - ext4 /dev/sda1 rw\n", id, id, mp)
	}
	line(20, "/")
	line(21, resolved)
	line(22, resolved+"x") // a sibling sharing the name prefix, not below dest
	for i, r := range rels {
		line(30+i, resolved+"/"+r)
	}
	return func() ([]byte, error) { return []byte(b.String()), nil }
}

func walk(t *testing.T, dest string) []string {
	t.Helper()
	var left []string
	err := filepath.WalkDir(dest, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dest, p)
		if rel != "." {
			left = append(left, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return left
}

func populate(t *testing.T, dest string, dirs, files []string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(dest, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dest, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIntoCleanKeepsMountinfoMountsOnSameDevice(t *testing.T) {
	dest := t.TempDir()
	populate(t, dest,
		[]string{"cache", "with space", "deep/a/mnt", "plain/sub"},
		[]string{"cache/precious", "with space/f", "deep/a/mnt/x", "deep/a/other", "plain/sub/f", "bound.conf", "top"})
	opt := options{devOf: sameDevice, mountinfo: mountinfoFor(t, dest, "cache", `with\040space`, "deep/a/mnt", "bound.conf")}
	if err := into(dest, buildTar(t), Options{Clean: true}, opt); err != nil {
		t.Fatalf("into: %v", err)
	}
	want := []string{"bound.conf", "cache", "cache/precious", "deep", "deep/a", "deep/a/mnt", "deep/a/mnt/x", "with space", "with space/f"}
	if got := walk(t, dest); !slices.Equal(got, want) {
		t.Fatalf("left after clean = %v\nwant %v", got, want)
	}
}

func TestIntoSkipsEntriesAtOrBelowMountinfoMounts(t *testing.T) {
	dest := t.TempDir()
	populate(t, dest, []string{"cache"}, []string{"bound.conf"})
	if err := os.WriteFile(filepath.Join(dest, "bound.conf"), []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := buildTar(t,
		dir("cache/", 0o755),
		file("cache/f", "skipped", 0o644),
		dir("cache/sub/", 0o755),
		symlink("cache/l", "x"),
		file("bound.conf", "archived", 0o644),
		file("ok", "kept", 0o644),
	)
	opt := options{devOf: sameDevice, mountinfo: mountinfoFor(t, dest, "cache", "bound.conf")}
	if err := into(dest, tr, Options{}, opt); err != nil {
		t.Fatalf("into: %v", err)
	}
	if got := names(t, filepath.Join(dest, "cache")); len(got) != 0 {
		t.Fatalf("mount point gained entries: %v", got)
	}
	if got := readFile(t, filepath.Join(dest, "bound.conf")); got != "live" {
		t.Fatalf("mounted file = %q, want untouched", got)
	}
	if got := readFile(t, filepath.Join(dest, "ok")); got != "kept" {
		t.Fatalf("ok = %q", got)
	}
}

func TestIntoMountinfoErrors(t *testing.T) {
	t.Run("missing file means no mounts", func(t *testing.T) {
		dest := t.TempDir()
		populate(t, dest, []string{"cache"}, []string{"cache/f"})
		missing := func() ([]byte, error) { return nil, fs.ErrNotExist }
		if err := into(dest, buildTar(t), Options{Clean: true}, options{devOf: sameDevice, mountinfo: missing}); err != nil {
			t.Fatalf("into: %v", err)
		}
		if got := walk(t, dest); len(got) != 0 {
			t.Fatalf("left = %v, want everything cleaned", got)
		}
	})
	t.Run("other read errors fail before anything is removed", func(t *testing.T) {
		dest := t.TempDir()
		populate(t, dest, nil, []string{"f"})
		boom := errors.New("permission denied")
		err := into(dest, buildTar(t), Options{Clean: true}, options{devOf: sameDevice, mountinfo: func() ([]byte, error) { return nil, boom }})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
		if got := walk(t, dest); len(got) != 1 {
			t.Fatalf("left = %v, want f untouched", got)
		}
	})
}

func TestParseMountinfo(t *testing.T) {
	in := "36 35 98:0 /mnt1 /mnt/parent rw,noatime master:1 - ext3 /dev/root rw,errors=continue\n" +
		`37 36 0:5 / /data/with\040space\011tab\134slash rw - tmpfs tmpfs rw` + "\n" +
		"\n" +
		"short line\n"
	got, err := parseMountinfo([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/mnt/parent", "/data/with space\ttab\\slash"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
