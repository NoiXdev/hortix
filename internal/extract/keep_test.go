package extract

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestIntoCleanKeepsExcludedPaths(t *testing.T) {
	dest := t.TempDir()
	populate(t, dest,
		[]string{"tmp/sub", "logs", "other"},
		[]string{"tmp/a", "tmp/sub/b", "logs/x.log", "logs/y.txt", "top.log", "other/f", "plain"})
	keep := []string{"tmp", "**/*.log"}
	if err := into(dest, buildTar(t), Options{Clean: true, Keep: keep}, options{devOf: sameDevice}); err != nil {
		t.Fatalf("into: %v", err)
	}
	want := []string{"logs", "logs/x.log", "tmp", "tmp/a", "tmp/sub", "tmp/sub/b", "top.log"}
	if got := walk(t, dest); !slices.Equal(got, want) {
		t.Fatalf("left = %v\nwant %v", got, want)
	}
}

func TestIntoSkipsKeptEntries(t *testing.T) {
	dest := t.TempDir()
	populate(t, dest, []string{"tmp"}, nil)
	if err := os.WriteFile(filepath.Join(dest, "tmp", "a"), []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := buildTar(t,
		dir("tmp/", 0o700),
		file("tmp/a", "archived", 0o644),
		file("tmp/new", "archived", 0o644),
		file("x.log", "archived", 0o644),
		file("ok", "written", 0o644),
	)
	if err := Into(dest, tr, Options{Keep: []string{"tmp", "*.log"}}); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := readFile(t, filepath.Join(dest, "tmp", "a")); got != "live" {
		t.Errorf("tmp/a = %q, want live", got)
	}
	want := []string{"ok", "tmp", "tmp/a"}
	if got := walk(t, dest); !slices.Equal(got, want) {
		t.Errorf("entries = %v, want %v", got, want)
	}
}

func TestIntoInvalidKeepPatternChangesNothing(t *testing.T) {
	dest := t.TempDir()
	populate(t, dest, nil, []string{"f"})
	err := Into(dest, buildTar(t), Options{Clean: true, Keep: []string{"[bad"}})
	if err == nil || err.Error() != `invalid exclude pattern "[bad"` {
		t.Fatalf("err = %v", err)
	}
	if got := walk(t, dest); len(got) != 1 {
		t.Fatalf("left = %v", got)
	}
}
