package store

import (
	"context"
	"database/sql"
	"io/fs"
	"net/url"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pressly/goose/v3"
)

// openAt opens path and applies the embedded migrations up to version.
func openAt(t *testing.T, path string, version int64) *sql.DB {
	t.Helper()
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(on)")
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Opaque: path, RawQuery: q.Encode()}).String())
	if err != nil {
		t.Fatal(err)
	}
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	return db
}

// Migration 16 releases every credential that a present job of an active
// agent already used, so existing setups keep backing up after the upgrade,
// and releases nothing else.
func TestMigrationCredentialBindingsGrandfathers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db := openAt(t, path, 15)
	seed := []string{
		`INSERT INTO agents (id, name, enrolled_at) VALUES ('a-web', 'web', 1)`,
		`INSERT INTO agents (id, name, enrolled_at, revoked_at) VALUES ('a-gone', 'gone', 1, 2)`,
		`INSERT INTO credentials (id, username, password_sealed, created_at, updated_at) VALUES ('shop-db', 'u', x'01', 1, 1)`,
		`INSERT INTO credentials (id, username, password_sealed, created_at, updated_at) VALUES ('idle-db', 'u', x'01', 1, 1)`,
		`INSERT INTO orphans (agent_id, problems_json, updated_at) VALUES ('a-web', '[]', 20)`,
		`INSERT INTO orphans (agent_id, problems_json, updated_at) VALUES ('a-gone', '[]', 20)`,
		// present job naming a known credential twice and an unknown one
		`INSERT INTO jobs VALUES ('a-web', 'shop', '{"name":"shop","members":[{"service":"db","credential":"shop-db"},{"service":"db2","credential":"shop-db"},{"service":"x","credential":"missing-db"}]}', '[]', 1, 20)`,
		// present job without credentials
		`INSERT INTO jobs VALUES ('a-web', 'blog', '{"name":"blog","members":[{"service":"web"}]}', '[]', 1, 20)`,
		// job that is no longer present
		`INSERT INTO jobs VALUES ('a-web', 'old', '{"name":"old","members":[{"service":"db","credential":"idle-db"}]}', '[]', 1, 10)`,
		// present job of a revoked agent
		`INSERT INTO jobs VALUES ('a-gone', 'shop', '{"name":"shop","members":[{"service":"db","credential":"shop-db"}]}', '[]', 1, 20)`,
	}
	for _, q := range seed {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	rows, err := s.DB().Query(`SELECT credential_id, agent_id, job FROM credential_bindings ORDER BY 1, 2, 3`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got [][3]string
	for rows.Next() {
		var b [3]string
		if err := rows.Scan(&b[0], &b[1], &b[2]); err != nil {
			t.Fatal(err)
		}
		got = append(got, b)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := [][3]string{{"shop-db", "a-web", "shop"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %v, want %v", got, want)
	}
}
