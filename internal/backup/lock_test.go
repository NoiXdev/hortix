package backup

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockJob(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "scratch") // created on demand
	l, err := LockJob(dir, "shop")
	if err != nil {
		t.Fatalf("LockJob: %v", err)
	}
	if _, err := LockJob(dir, "shop"); !errors.Is(err, ErrJobBusy) {
		t.Fatalf("second LockJob = %v, want ErrJobBusy", err)
	}
	other, err := LockJob(dir, "blog")
	if err != nil {
		t.Fatalf("other job: %v", err)
	}
	if err := other.Unlock(); err != nil {
		t.Fatal(err)
	}
	if err := l.Unlock(); err != nil {
		t.Fatalf("Unlock: %v", err)
	}
	if err := l.Unlock(); err != nil {
		t.Fatalf("second Unlock: %v", err)
	}
	again, err := LockJob(dir, "shop")
	if err != nil {
		t.Fatalf("LockJob after Unlock: %v", err)
	}
	_ = again.Unlock()
	if _, err := LockJob(dir, "../shop"); err == nil {
		t.Fatal("invalid job name accepted")
	}
}

func TestRunWithHeldLock(t *testing.T) {
	fx := newFixture(t, dbContainer(), appContainer())
	job := fx.job()
	l, err := LockJob(fx.dir, "shop")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Unlock() }()

	if _, err := fx.runner().Run(context.Background(), job); !errors.Is(err, ErrJobBusy) {
		t.Fatalf("Run without the held lock = %v, want ErrJobBusy", err)
	}
	r := fx.runner()
	r.opts.HeldLock = l
	if _, err := r.Run(context.Background(), job); err != nil {
		t.Fatalf("Run with the held lock: %v", err)
	}
	if _, err := LockJob(fx.dir, "shop"); !errors.Is(err, ErrJobBusy) {
		t.Fatalf("Run released the caller's lock: %v", err)
	}

	other, err := LockJob(fx.dir, "blog")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Unlock() }()
	r.opts.HeldLock = other
	if _, err := r.Run(context.Background(), job); err == nil || !strings.Contains(err.Error(), `held lock is for job "blog", not "shop"`) {
		t.Fatalf("Run with another job's lock = %v", err)
	}

	elsewhere, err := LockJob(t.TempDir(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = elsewhere.Unlock() }()
	r.opts.HeldLock = elsewhere
	if _, err := r.Run(context.Background(), job); err == nil || !strings.Contains(err.Error(), "held lock is for another scratch directory") {
		t.Fatalf("Run with a lock of another scratch dir = %v", err)
	}

	_ = l.Unlock()
	r.opts.HeldLock = l
	if _, err := r.Run(context.Background(), job); err == nil || !strings.Contains(err.Error(), "held lock was released") {
		t.Fatalf("Run with a released lock = %v", err)
	}
}
