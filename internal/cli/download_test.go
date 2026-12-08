package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
)

func TestDownloadedArchiveIsLockedUntilCleanup(t *testing.T) {
	ctx := context.Background()
	tg := targetfake.New("fake")
	if err := tg.Put(ctx, "agent-1/shop/x.tar.zst.age", strings.NewReader("archive"), 7); err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	p, cleanup, err := resolveArchive(ctx, "agent-1/shop/x.tar.zst.age", []target.Target{tg}, scratch)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(p), backup.DownloadPrefix) {
		t.Errorf("download name %q lacks %q", p, backup.DownloadPrefix)
	}
	probe := func() error {
		f, err := os.Open(p) //nolint:gosec // test path
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) //nolint:gosec // file descriptors fit in an int
	}
	if err := probe(); err == nil {
		t.Fatal("download is not locked while in use")
	}
	cleanup()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("download not removed: %v", err)
	}
}
