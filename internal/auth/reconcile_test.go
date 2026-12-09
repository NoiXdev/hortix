package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/config"
)

// userRow is a users row as the tests see it.
type userRow struct {
	id, username, hash, role string
	managed                  bool
	disabled                 bool
}

func readUser(t *testing.T, db *sql.DB, username string) userRow {
	t.Helper()
	var r userRow
	var disabledAt sql.NullInt64
	err := db.QueryRow(`SELECT id, username, password_hash, role, managed, disabled_at FROM users WHERE username = ?`, username).
		Scan(&r.id, &r.username, &r.hash, &r.role, &r.managed, &disabledAt)
	if err != nil {
		t.Fatalf("read user %q: %v", username, err)
	}
	r.disabled = disabledAt.Valid
	return r
}

func TestReconcileUsersKeepsHashIfUnchanged(t *testing.T) {
	s, st, _ := newService(t)
	ctx := context.Background()
	users := []config.User{{Username: "ops", Role: "admin", Password: "ops-password-1"}}

	if err := s.ReconcileUsers(ctx, users); err != nil {
		t.Fatal(err)
	}
	first := readUser(t, st.DB(), "ops")
	if !first.managed || first.role != "admin" || first.disabled {
		t.Fatalf("reconciled user = %+v, want a managed enabled admin", first)
	}
	if ok, err := CheckPassword(first.hash, "ops-password-1"); err != nil || !ok {
		t.Fatalf("stored hash does not verify the config password: %v %v", ok, err)
	}

	tok, _, err := loginToken(ctx, s, "ops", "ops-password-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileUsers(ctx, users); err != nil {
		t.Fatal(err)
	}
	if again := readUser(t, st.DB(), "ops"); again.hash != first.hash || again.id != first.id {
		t.Errorf("unchanged password: hash or id replaced (%+v -> %+v)", first, again)
	}
	if _, err := s.Session(ctx, tok); err != nil {
		t.Errorf("session after an unchanged reconcile = %v, want it kept", err)
	}

	users[0].Password = "ops-password-2"
	if err := s.ReconcileUsers(ctx, users); err != nil {
		t.Fatal(err)
	}
	changed := readUser(t, st.DB(), "ops")
	if changed.hash == first.hash || changed.id != first.id {
		t.Errorf("changed password: hash kept or id replaced")
	}
	if ok, err := CheckPassword(changed.hash, "ops-password-2"); err != nil || !ok {
		t.Errorf("new hash does not verify the new password: %v %v", ok, err)
	}
	if _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("session after a password change = %v, want ErrNoSession (revoked)", err)
	}
}

func TestReconcileUsers(t *testing.T) {
	s, st, clk := newService(t)
	ctx := context.Background()
	db := st.DB()

	// A UI-created user the config adopts, and one it never mentions.
	mustCreate(t, s, "Adopted", "ui-password-1", RoleViewer)
	mustCreate(t, s, "local", "local-password", RoleViewer)
	adoptedTok, _, err := loginToken(ctx, s, "Adopted", "ui-password-1")
	if err != nil {
		t.Fatal(err)
	}
	localTok, _, err := loginToken(ctx, s, "local", "local-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileUsers(ctx, []config.User{
		{Username: "ops", Role: "admin", Password: "ops-password-1"},
		{Username: "adopted", Role: "admin", Password: "cfg-password-1"},
	}); err != nil {
		t.Fatal(err)
	}
	adopted := readUser(t, db, "adopted")
	if !adopted.managed || adopted.role != "admin" || adopted.username != "adopted" {
		t.Errorf("adopted user = %+v, want managed admin named as in the config", adopted)
	}
	if ok, _ := CheckPassword(adopted.hash, "cfg-password-1"); !ok {
		t.Error("adopted user does not have the config password")
	}
	local := readUser(t, db, "local")
	if _, err := s.Session(ctx, adoptedTok); !errors.Is(err, ErrNoSession) {
		t.Errorf("adopted user's UI session = %v, want ErrNoSession (revoked)", err)
	}
	if _, err := s.Session(ctx, localTok); err != nil {
		t.Errorf("unmanaged user's session = %v, want it kept", err)
	}

	// ops logs in, then disappears from the config.
	tok, _, err := loginToken(ctx, s, "ops", "ops-password-1")
	if err != nil {
		t.Fatal(err)
	}
	clk.Add(1e9)
	if err := s.ReconcileUsers(ctx, []config.User{{Username: "adopted", Role: "viewer", Password: "cfg-password-1"}}); err != nil {
		t.Fatal(err)
	}
	ops := readUser(t, db, "ops")
	if !ops.disabled || !ops.managed {
		t.Errorf("removed managed user = %+v, want disabled", ops)
	}
	if _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("removed user's session = %v, want ErrNoSession", err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM sessions WHERE user_id = ?`, ops.id); n != 0 {
		t.Errorf("sessions = %d, want the removed user's sessions deleted", n)
	}
	if _, _, err := loginToken(ctx, s, "ops", "ops-password-1"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("removed user login = %v, want ErrBadCredentials", err)
	}
	if r := readUser(t, db, "adopted"); r.role != "viewer" {
		t.Errorf("role change not applied: %q", r.role)
	}
	if got := readUser(t, db, "local"); got != local {
		t.Errorf("unmanaged user touched: %+v -> %+v", local, got)
	}

	// ops comes back.
	if err := s.ReconcileUsers(ctx, []config.User{{Username: "ops", Role: "viewer", Password: "ops-password-1"}}); err != nil {
		t.Fatal(err)
	}
	if back := readUser(t, db, "ops"); back.disabled || back.role != "viewer" || back.id != ops.id || back.hash != ops.hash {
		t.Errorf("returning user = %+v, want re-enabled viewer with the same id and hash", back)
	}
	if _, _, err := loginToken(ctx, s, "ops", "ops-password-1"); err != nil {
		t.Errorf("returning user login = %v", err)
	}
	if got := readUser(t, db, "local"); got != local {
		t.Errorf("unmanaged user touched: %+v -> %+v", local, got)
	}

	// The audit log names the config as actor and never carries a password
	// or a hash.
	rows, err := db.Query(`SELECT actor, action, object, detail_json FROM audit ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var actions []string
	for rows.Next() {
		var actor, action, object, detail string
		if err := rows.Scan(&actor, &action, &object, &detail); err != nil {
			t.Fatal(err)
		}
		if actor != "config" {
			t.Errorf("audit actor = %q, want config", actor)
		}
		if strings.Contains(detail, "password-") || strings.Contains(detail, "$argon2") {
			t.Errorf("audit detail %s carries a secret", detail)
		}
		actions = append(actions, action+" "+object)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := "user.create ops,user.update adopted,user.update adopted,user.disable ops,user.update ops,user.disable adopted"
	if got := strings.Join(actions, ","); got != want {
		t.Errorf("audit = %s\nwant    %s", got, want)
	}
}

func TestReconcileUsersRejects(t *testing.T) {
	tests := []struct {
		name  string
		users []config.User
		want  error
	}{
		{"bad username", []config.User{{Username: "a b", Role: "admin", Password: "0123456789"}}, ErrInvalidUsername},
		{"bad role", []config.User{{Username: "ops", Role: "root", Password: "0123456789"}}, ErrInvalidRole},
		{"short password", []config.User{{Username: "ops", Role: "admin", Password: "secret-1"}}, ErrPasswordTooShort},
		{"duplicate in other case", []config.User{
			{Username: "ops", Role: "admin", Password: "0123456789"},
			{Username: "OPS", Role: "viewer", Password: "0123456789"},
		}, ErrUserExists},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, st, _ := newService(t)
			mustCreate(t, s, "local", "local-password", RoleViewer)
			err := s.ReconcileUsers(context.Background(), append([]config.User{{Username: "fine", Role: "admin", Password: "fine-password"}}, tt.users...))
			if !errors.Is(err, tt.want) {
				t.Fatalf("ReconcileUsers err = %v, want %v", err, tt.want)
			}
			for _, u := range tt.users {
				if strings.Contains(err.Error(), u.Password) {
					t.Errorf("error %q contains a password", err)
				}
			}
			if n := countRows(t, st.DB(), `SELECT count(*) FROM users`); n != 1 {
				t.Errorf("users = %d, want nothing written", n)
			}
		})
	}
}
