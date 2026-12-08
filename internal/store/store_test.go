package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenMigratesAndReopens(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hub.db")

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.PutSetting(ctx, "k", []byte("v1")); err != nil {
		t.Fatalf("PutSetting: %v", err)
	}
	if err := s.PutSetting(ctx, "k", []byte("v2")); err != nil {
		t.Fatalf("PutSetting overwrite: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = s.Close() }()

	tests := []struct {
		key    string
		want   string
		wantOK bool
	}{
		{"k", "v2", true},
		{"missing", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.key, func(t *testing.T) {
			got, ok, err := s.Setting(ctx, tc.key)
			if err != nil {
				t.Fatalf("Setting: %v", err)
			}
			if ok != tc.wantOK || string(got) != tc.want {
				t.Fatalf("got (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
			if !ok && got != nil {
				t.Fatalf("missing key must return nil value, got %q", got)
			}
		})
	}
}

func TestOpenConcurrentWriters(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)

	const writers, writes = 2, 100
	var wg sync.WaitGroup
	errs := make(chan error, writers*writes)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < writes; i++ {
				if err := s.PutSetting(ctx, fmt.Sprintf("w%d-%d", w, i), []byte("x")); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("write failed: %v", err)
	}

	var n int
	if err := s.DB().QueryRowContext(ctx, `SELECT count(*) FROM settings`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != writers*writes {
		t.Fatalf("rows = %d, want %d", n, writers*writes)
	}
}

func TestOpenPragmas(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)

	tests := []struct {
		pragma string
		want   string
	}{
		{"foreign_keys", "1"},
		{"journal_mode", "wal"},
		{"busy_timeout", "5000"},
	}
	for _, tc := range tests {
		t.Run(tc.pragma, func(t *testing.T) {
			var got string
			if err := s.DB().QueryRowContext(ctx, "PRAGMA "+tc.pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("PRAGMA %s = %q, want %q", tc.pragma, got, tc.want)
			}
		})
	}
}

func TestTx(t *testing.T) {
	ctx := context.Background()
	errBoom := errors.New("boom")

	tests := []struct {
		name      string
		fn        func(*sql.Tx) error
		wantErr   error
		wantPanic bool
		wantRow   bool
	}{
		{"commit", func(tx *sql.Tx) error { return put(tx) }, nil, false, true},
		{"rollback on error", func(tx *sql.Tx) error {
			if err := put(tx); err != nil {
				return err
			}
			return errBoom
		}, errBoom, false, false},
		{"rollback on panic", func(tx *sql.Tx) error {
			if err := put(tx); err != nil {
				return err
			}
			panic("kaboom")
		}, nil, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := openTemp(t)
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						if !tc.wantPanic {
							t.Fatalf("unexpected panic: %v", r)
						}
						if r != "kaboom" {
							t.Fatalf("panic value = %v", r)
						}
						return
					}
					if tc.wantPanic {
						t.Fatal("expected re-panic")
					}
				}()
				err = s.Tx(ctx, tc.fn)
			}()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			_, ok, gerr := s.Setting(ctx, "tx")
			if gerr != nil {
				t.Fatal(gerr)
			}
			if ok != tc.wantRow {
				t.Fatalf("row present = %v, want %v", ok, tc.wantRow)
			}
		})
	}
}

func put(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT INTO settings(key, value) VALUES('tx', x'01')`)
	return err
}
