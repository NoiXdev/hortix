// Package store is the hub's SQLite persistence layer.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo)
)

// Store wraps the hub database.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the SQLite database at path and applies
// all embedded migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(on)")
	// Every transaction starts with BEGIN IMMEDIATE: the write lock is taken
	// up front, so a read-to-write upgrade can never deadlock.
	q.Add("_txlock", "immediate")
	dsn := (&url.URL{Scheme: "file", Opaque: path, RawQuery: q.Encode()}).String()

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", path, err)
	}
	// Under WAL, readers never block writers. Writers are serialized by
	// SQLite; a competing writer waits up to busy_timeout and then fails with
	// a busy error instead of hanging.
	db.SetMaxOpenConns(8)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite %q: %w", path, err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// DB returns the underlying connection pool. Transactions begun on it take
// the write lock immediately; a competing writer waits up to busy_timeout
// (5s) and then fails with a busy error. Do not use it while inside Tx.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the database.
func (s *Store) Close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("close sqlite: %w", err)
	}
	return nil
}

// Tx runs fn in a transaction. It commits when fn returns nil and rolls back
// when fn returns an error or panics (the panic is re-raised).
//
// The transaction holds the write lock from the start. Inside fn use only the
// *sql.Tx: reads through the Store or DB() run on another connection and see
// committed data only, and any write through them fails with a busy error
// after the busy timeout (5s) because the Tx holds the write lock.
func (s *Store) Tx(ctx context.Context, fn func(*sql.Tx) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			panic(r)
		}
	}()
	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return fmt.Errorf("rollback tx: %v (original: %w)", rbErr, err)
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// Setting returns the value stored under key. A missing key yields
// (nil, false, nil).
func (s *Store) Setting(ctx context.Context, key string) ([]byte, bool, error) {
	var v []byte
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read setting %q: %w", key, err)
	}
	return v, true, nil
}

// PutSetting stores v under key, replacing any existing value.
func (s *Store) PutSetting(ctx context.Context, key string, v []byte) error {
	if v == nil {
		v = []byte{}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, v)
	if err != nil {
		return fmt.Errorf("write setting %q: %w", key, err)
	}
	return nil
}

// CreateSetting stores v under key only if the key is absent. It reports
// whether it created the row; an existing value is left unchanged.
func (s *Store) CreateSetting(ctx context.Context, key string, v []byte) (bool, error) {
	if v == nil {
		v = []byte{}
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO NOTHING`, key, v)
	if err != nil {
		return false, fmt.Errorf("create setting %q: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("create setting %q: rows affected: %w", key, err)
	}
	return n == 1, nil
}

// SwapSetting replaces the value under key with replacement only if it currently
// equals old. It reports whether the swap happened.
func (s *Store) SwapSetting(ctx context.Context, key string, old, replacement []byte) (bool, error) {
	if old == nil {
		old = []byte{}
	}
	if replacement == nil {
		replacement = []byte{}
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE settings SET value = ? WHERE key = ? AND value = ?`, replacement, key, old)
	if err != nil {
		return false, fmt.Errorf("swap setting %q: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("swap setting %q: rows affected: %w", key, err)
	}
	return n == 1, nil
}

// DeleteSetting removes key. Deleting an absent key is not an error.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("delete setting %q: %w", key, err)
	}
	return nil
}
