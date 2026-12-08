package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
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

	const writers, writes = 4, 100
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

	// Hold several connections at once so the pool opens distinct ones.
	var conns []*sql.Conn
	for i := 0; i < 3; i++ {
		c, err := s.DB().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		conns = append(conns, c)
	}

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
			for i, c := range conns {
				var got string
				if err := c.QueryRowContext(ctx, "PRAGMA "+tc.pragma).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != tc.want {
					t.Fatalf("conn %d: PRAGMA %s = %q, want %q", i, tc.pragma, got, tc.want)
				}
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

func TestTxNestedAccess(t *testing.T) {
	s := openTemp(t)
	base := context.Background()
	if err := s.PutSetting(base, "seed", []byte("committed")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(base, 10*time.Second)
	defer cancel()

	tests := []struct {
		name string
		call func() error
		want func(t *testing.T, err error)
	}{
		{"outer read sees committed data", func() error {
			v, ok, err := s.Setting(ctx, "seed")
			if err == nil && (!ok || string(v) != "committed") {
				return fmt.Errorf("got (%q, %v)", v, ok)
			}
			return err
		}, func(t *testing.T, err error) {
			if err != nil {
				t.Fatalf("outer read: %v", err)
			}
		}},
		{"outer write fails instead of hanging", func() error {
			return s.PutSetting(ctx, "other", []byte("x"))
		}, func(t *testing.T, err error) {
			if err == nil {
				t.Fatal("outer write succeeded while Tx held the write lock")
			}
			if ctx.Err() != nil {
				t.Fatalf("outer write hung until the guard deadline: %v", err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			err := s.Tx(ctx, func(tx *sql.Tx) error {
				if err := put(tx); err != nil {
					return err
				}
				tc.want(t, tc.call())
				return errors.New("rollback")
			})
			if err == nil {
				t.Fatal("expected rollback error")
			}
			if d := time.Since(start); d > 9*time.Second {
				t.Fatalf("took %v", d)
			}
		})
	}
}

func TestCreateSetting(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	for _, tt := range []struct {
		name, value string
		want        bool
		stored      string
	}{
		{"absent is created", "first", true, "first"},
		{"present is left unchanged", "second", false, "first"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			created, err := s.CreateSetting(ctx, "k", []byte(tt.value))
			if err != nil || created != tt.want {
				t.Fatalf("created = %v, err = %v, want %v", created, err, tt.want)
			}
			got, ok, err := s.Setting(ctx, "k")
			if err != nil || !ok || string(got) != tt.stored {
				t.Errorf("stored = %q, %v, %v, want %q", got, ok, err, tt.stored)
			}
		})
	}
}

func TestSwapSetting(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name    string
		seed    *string
		old     string
		want    bool
		wantVal string
	}{
		{"matching old swaps", ptr("a"), "a", true, "b"},
		{"different old is left unchanged", ptr("x"), "a", false, "x"},
		{"absent key does not swap", nil, "a", false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := openTemp(t)
			if tt.seed != nil {
				if err := s.PutSetting(ctx, "k", []byte(*tt.seed)); err != nil {
					t.Fatal(err)
				}
			}
			swapped, err := s.SwapSetting(ctx, "k", []byte(tt.old), []byte("b"))
			if err != nil || swapped != tt.want {
				t.Fatalf("swapped = %v, err = %v, want %v", swapped, err, tt.want)
			}
			got, ok, err := s.Setting(ctx, "k")
			if err != nil || ok != (tt.seed != nil) || string(got) != tt.wantVal {
				t.Errorf("stored = %q, %v, %v, want %q", got, ok, err, tt.wantVal)
			}
		})
	}
}

func TestDeleteSetting(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if err := s.PutSetting(ctx, "k", []byte("v")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"present key is removed", "absent key is not an error"} {
		t.Run(name, func(t *testing.T) {
			if err := s.DeleteSetting(ctx, "k"); err != nil {
				t.Fatalf("DeleteSetting: %v", err)
			}
			if _, ok, err := s.Setting(ctx, "k"); err != nil || ok {
				t.Errorf("after delete: ok = %v, err = %v", ok, err)
			}
		})
	}
}

func ptr(s string) *string { return &s }
