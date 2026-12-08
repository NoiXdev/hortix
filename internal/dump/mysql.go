package dump

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// mysql drives MariaDB and MySQL through mariadb-dump/mysqldump and the
// mariadb/mysql client. It connects over the default socket (no -h) so
// root@localhost works in the official images.
type mysql struct{ *base }

var systemSchemas = []string{"information_schema", "performance_schema", "mysql", "sys"}

// identRe guards charset and collation names read back from the server
// before they are used in SQL.
var identRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

func (m *mysql) Ext() string { return ".sql" }

// RestorePrecheck is a no-op for MySQL and MariaDB.
func (m *mysql) RestorePrecheck(context.Context) error { return nil }

func (m *mysql) env() []string { return []string{"MYSQL_PWD=" + m.cred.Password} }

func (m *mysql) client(ctx context.Context) (string, error) {
	return m.binary(ctx, "mariadb", "mysql")
}

func (m *mysql) ListDatabases(ctx context.Context) ([]string, error) {
	out, err := m.sql(ctx, "list", "", "SHOW DATABASES")
	if err != nil {
		return nil, err
	}
	var dbs []string
	for _, n := range lines(out) {
		if !slices.Contains(systemSchemas, n) {
			dbs = append(dbs, n)
		}
	}
	slices.Sort(dbs)
	return dbs, nil
}

// sql runs one statement through the client and returns its batch output.
func (m *mysql) sql(ctx context.Context, op, db, stmt string) (string, error) {
	bin, err := m.client(ctx)
	if err != nil {
		return "", err
	}
	cmd := append([]string{bin}, userArgs("-u", m.cred.User)...)
	cmd = append(cmd, "-N", "-B", "-e", stmt)
	var sb strings.Builder
	if err := m.run(ctx, op, db, cmd, m.env(), nil, &sb); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// Dump writes a dump without CREATE DATABASE/USE, so it imports into
// whichever database the restore has just recreated.
func (m *mysql) Dump(ctx context.Context, db string, w io.Writer) error {
	if err := validateName(db); err != nil {
		return err
	}
	bin, err := m.binary(ctx, "mariadb-dump", "mysqldump")
	if err != nil {
		return err
	}
	cmd := append([]string{bin}, userArgs("-u", m.cred.User)...)
	cmd = append(cmd, "--single-transaction", "--routines", "--events", "--triggers", "--no-tablespaces", "--", db)
	return m.run(ctx, "dump", db, cmd, m.env(), nil, w)
}

func (m *mysql) Globals(context.Context, io.Writer) (bool, error) { return false, nil }

func (m *mysql) RestoreGlobals(context.Context, io.Reader) error { return nil }

// Restore drops and recreates db, keeping its previous default character set
// and collation when it existed, then imports the dump.
func (m *mysql) Restore(ctx context.Context, db string, r io.Reader) error {
	if err := validateName(db); err != nil {
		return err
	}
	bin, err := m.client(ctx)
	if err != nil {
		return err
	}
	create := "CREATE DATABASE `" + db + "`"
	q := fmt.Sprintf("SELECT DEFAULT_CHARACTER_SET_NAME, DEFAULT_COLLATION_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = '%s'", db)
	out, err := m.sql(ctx, "restore", db, q)
	if err != nil {
		return err
	}
	if f := strings.Fields(out); len(f) == 2 && identRe.MatchString(f[0]) && identRe.MatchString(f[1]) {
		create += " CHARACTER SET " + f[0] + " COLLATE " + f[1]
	}
	if err := m.killSessions(ctx, db); err != nil {
		return err
	}
	// lock_wait_timeout makes a DROP that is still blocked fail cleanly
	// instead of waiting (default: one year) and running after we gave up.
	drop := "SET SESSION lock_wait_timeout=60; DROP DATABASE IF EXISTS `" + db + "`; " + create + ";"
	if _, err := m.sql(ctx, "restore", db, drop); err != nil {
		return err
	}
	cmd := append([]string{bin}, userArgs("-u", m.cred.User)...)
	cmd = append(cmd, "-D", db)
	return m.run(ctx, "restore", db, cmd, m.env(), r, io.Discard)
}

// killSessions terminates all other sessions that use db so the DROP does
// not block on their metadata locks. A session that ends by itself in the
// meantime is not an error.
func (m *mysql) killSessions(ctx context.Context, db string) error {
	q := fmt.Sprintf("SELECT id FROM information_schema.PROCESSLIST WHERE db = '%s' AND id <> CONNECTION_ID()", db)
	out, err := m.sql(ctx, "restore", db, q)
	if err != nil {
		return err
	}
	for _, id := range lines(out) {
		if _, err := strconv.ParseUint(id, 10, 64); err != nil {
			continue
		}
		_, _ = m.sql(ctx, "restore", db, "KILL "+id)
	}
	return nil
}
