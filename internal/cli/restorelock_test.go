package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/dockerx"
)

func TestRestoreRefusesBusyJob(t *testing.T) {
	h := newHarness(t, false, appContainer())
	id, rec := h.keygen()
	arch := h.backupLocal("shop", rec)
	l, err := backup.LockJob(filepath.Join(h.data, "scratch"), "shop")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Unlock() }()
	before, _ := os.ReadDir(filepath.Join(h.data, "scratch"))

	h.stdin = "shop\n"
	code, out, errOut := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id)
	if code != 1 || !strings.Contains(errOut, "job shop is busy (a backup or restore is running); nothing was changed") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "Type the job name to confirm:") {
		t.Error("lock was taken before the confirmation")
	}
	if mutated(h) {
		t.Errorf("busy restore changed containers: %v", h.eng.CallLog())
	}
	after, _ := os.ReadDir(filepath.Join(h.data, "scratch"))
	if len(after) != len(before) {
		t.Errorf("scratch changed: %d -> %d entries (safety backup ran?)", len(before), len(after))
	}
}

func TestRestoreHoldsJobLockThroughExecute(t *testing.T) {
	h := newHarness(t, false, appContainer())
	id, rec := h.keygen()
	arch := h.backupLocal("shop", rec)
	var lockErr error
	inner := h.eng.RunHelperFunc
	h.eng.RunHelperFunc = func(hs dockerx.HelperSpec) (dockerx.ExecResult, error) {
		l, err := backup.LockJob(filepath.Join(h.data, "scratch"), "shop")
		if err == nil {
			_ = l.Unlock()
		}
		lockErr = err
		return inner(hs)
	}
	code, out, errOut := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id, "--yes")
	if code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "safety backup kept at") {
		t.Errorf("safety backup did not run under the held lock: %q", out)
	}
	if !errors.Is(lockErr, backup.ErrJobBusy) {
		t.Errorf("job lock during the restore: %v, want ErrJobBusy", lockErr)
	}
	l, err := backup.LockJob(filepath.Join(h.data, "scratch"), "shop")
	if err != nil {
		t.Fatalf("lock not released after the restore: %v", err)
	}
	_ = l.Unlock()
}
