package extract

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// liveFile creates dest/app.conf holding "live" and returns its path.
func liveFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "app.conf")
	if err := os.WriteFile(p, []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestIntoRegularFileDestRestoresInPlace(t *testing.T) {
	dest := liveFile(t)
	before, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	mtime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f := file("app.conf", "restored", 0o640)
	f.hdr.ModTime = mtime
	// Clean is ignored for a file destination.
	if err := Into(dest, buildTar(t, f), Options{Clean: true}); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := readFile(t, dest); got != "restored" {
		t.Fatalf("content = %q", got)
	}
	after, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("file was replaced instead of written in place")
	}
	if after.Mode() != 0o640 {
		t.Errorf("mode = %v, want 0640", after.Mode())
	}
	if !after.ModTime().Equal(mtime) {
		t.Errorf("mtime = %v, want %v", after.ModTime(), mtime)
	}
}

func TestIntoRegularFileDestRejectsOtherStreams(t *testing.T) {
	tests := []struct {
		name    string
		entries []entry
	}{
		{"empty stream", nil},
		{"other name", []entry{file("other.conf", "x", 0o644)}},
		{"nested name", []entry{file("sub/app.conf", "x", 0o644)}},
		{"directory", []entry{dir("app.conf/", 0o755)}},
		{"symlink", []entry{symlink("app.conf", "/etc/passwd")}},
		{"hardlink", []entry{hardlink("app.conf", "app.conf")}},
		{"absolute", []entry{file("/app.conf", "x", 0o644)}},
		{"two entries", []entry{file("app.conf", "x", 0o644), file("app.conf", "y", 0o644)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dest := liveFile(t)
			err := Into(dest, buildTar(t, tt.entries...), Options{})
			if !errors.Is(err, errUnsafe) {
				t.Fatalf("err = %v, want unsafe path in archive", err)
			}
			if tt.name != "two entries" { // detected only once the first is written
				if got := readFile(t, dest); got != "live" {
					t.Errorf("dest changed to %q", got)
				}
			}
		})
	}
}

func TestIntoSymlinkDestRefused(t *testing.T) {
	o := newOutside(t)
	link := filepath.Join(t.TempDir(), "app.conf")
	if err := os.Symlink(o.sentinel, link); err != nil {
		t.Fatal(err)
	}
	err := Into(link, buildTar(t, file("app.conf", "evil", 0o644)), Options{})
	if err == nil || !strings.Contains(err.Error(), "is a symlink") {
		t.Fatalf("err = %v, want symlink refusal", err)
	}
	o.assertIntact(t)
}

func TestIntoRegularFileDestKept(t *testing.T) {
	dest := liveFile(t)
	if err := Into(dest, buildTar(t, file("app.conf", "restored", 0o644)), Options{Keep: []string{"*.conf"}}); err != nil {
		t.Fatalf("Into: %v", err)
	}
	if got := readFile(t, dest); got != "live" {
		t.Fatalf("kept file was written: %q", got)
	}
}

func TestIntoFileExcludedEmptyStream(t *testing.T) {
	tests := []struct {
		name    string
		keep    []string
		wantErr bool
	}{
		{"base name matches keep", []string{"*.conf"}, false},
		{"exact name matches keep", []string{"app.conf"}, false},
		{"no matching keep", []string{"*.log"}, true},
		{"no keep at all", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dest := liveFile(t)
			err := Into(dest, buildTar(t), Options{Keep: tt.keep})
			if tt.wantErr != errors.Is(err, errUnsafe) || (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v (unsafe path in archive)", err, tt.wantErr)
			}
			if got := readFile(t, dest); got != "live" {
				t.Errorf("dest changed to %q", got)
			}
		})
	}
}
