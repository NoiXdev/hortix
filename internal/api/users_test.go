package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/auth"
)

// userResp is a user as GET /users returns it.
type userResp struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	Role        string    `json:"role"`
	Managed     bool      `json:"managed"`
	Disabled    bool      `json:"disabled"`
	TOTPEnabled bool      `json:"totp_enabled"`
	CreatedAt   time.Time `json:"created_at"`
}

func (f *fixture) users(t *testing.T, c *http.Cookie) []userResp {
	t.Helper()
	w := f.do(request{method: http.MethodGet, path: "/api/v1/users", cookie: c})
	if w.Code != http.StatusOK {
		t.Fatalf("list users: %d %s", w.Code, w.Body)
	}
	return decode[struct {
		Users []userResp `json:"users"`
	}](t, w).Users
}

// userID returns the id of the user.
func (f *fixture) userID(username string) string {
	f.t.Helper()
	var id string
	if err := f.db.QueryRow(`SELECT id FROM users WHERE username = ?`, username).Scan(&id); err != nil {
		f.t.Fatalf("user %q: %v", username, err)
	}
	return id
}

// tryLogin returns the status of a login attempt.
func (f *fixture) tryLogin(username, pw string) int {
	f.t.Helper()
	return f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": username, "password": pw}}).Code
}

// sessionStatus returns the status of GET /session with the cookie.
func (f *fixture) sessionStatus(c *http.Cookie) int {
	f.t.Helper()
	return f.do(request{method: http.MethodGet, path: "/api/v1/session", cookie: c}).Code
}

func TestUsersCRUD(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie()
	const davePW, carolPW, carolPW2 = "dave-password-1", "carol-password-1", "carol-password-2"

	t.Run("create", func(t *testing.T) {
		w := f.do(request{method: http.MethodPost, path: "/api/v1/users", cookie: adminC,
			body: map[string]any{"username": "dave", "password": davePW, "role": "viewer"}})
		if w.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", w.Code, w.Body)
		}
		got := decode[userResp](t, w)
		if got.ID != f.userID("dave") || got.Username != "dave" || got.Role != "viewer" || got.Managed || got.Disabled || !got.CreatedAt.Equal(t0) {
			t.Errorf("created user = %+v", got)
		}
		if f.tryLogin("dave", davePW) != http.StatusOK {
			t.Error("created user cannot sign in")
		}
	})
	rejects := []struct {
		name   string
		body   map[string]any
		status int
		detail string
	}{
		{"duplicate in other case", map[string]any{"username": "DAVE", "password": davePW, "role": "viewer"}, http.StatusConflict, "username already exists"},
		{"bad username", map[string]any{"username": "a b", "password": davePW, "role": "viewer"}, http.StatusUnprocessableEntity, auth.ErrInvalidUsername.Error()},
		{"short password", map[string]any{"username": "erin", "password": "short", "role": "viewer"}, http.StatusUnprocessableEntity, auth.ErrPasswordTooShort.Error()},
		{"unknown role", map[string]any{"username": "erin", "password": davePW, "role": "root"}, http.StatusUnprocessableEntity, ""},
	}
	for _, r := range rejects {
		t.Run("create "+r.name, func(t *testing.T) {
			wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/users", body: r.body, cookie: adminC}), r.status, r.detail)
		})
	}

	f.addUser("carol", carolPW, auth.RoleViewer)
	carol := "/api/v1/users/" + f.userID("carol")
	var names []string
	for _, u := range f.users(t, adminC) {
		names = append(names, u.Username+":"+u.Role)
	}
	if got := strings.Join(names, ","); got != "admin:admin,carol:viewer,dave:viewer" {
		t.Errorf("users = %s", got)
	}

	updates := []struct {
		name    string
		body    map[string]any
		check   func(u userResp) bool
		revokes bool
		loginPW string // a password that must sign in afterwards; "" when none may
	}{
		{"promote", map[string]any{"role": "admin"}, func(u userResp) bool { return u.Role == "admin" }, true, carolPW},
		{"empty password keeps it", map[string]any{"password": ""}, func(u userResp) bool { return u.Role == "admin" }, false, carolPW},
		{"disable", map[string]any{"disabled": true}, func(u userResp) bool { return u.Disabled }, true, ""},
		{"enable", map[string]any{"disabled": false}, func(u userResp) bool { return !u.Disabled }, false, carolPW},
		{"password", map[string]any{"password": carolPW2}, func(userResp) bool { return true }, true, carolPW2},
	}
	for _, u := range updates {
		t.Run("update "+u.name, func(t *testing.T) {
			// Carol's password is carolPW before every update; she can sign
			// in unless she is disabled.
			var c *http.Cookie
			if u.name != "enable" {
				c = f.login("carol", carolPW)
			}
			w := f.do(request{method: http.MethodPut, path: carol, body: u.body, cookie: adminC})
			if w.Code != http.StatusNoContent {
				t.Fatalf("update: %d %s", w.Code, w.Body)
			}
			list := f.users(t, adminC)
			i := slices.IndexFunc(list, func(x userResp) bool { return x.Username == "carol" })
			if i < 0 || !u.check(list[i]) {
				t.Errorf("carol after update = %+v", list)
			}
			if c != nil {
				want := http.StatusOK
				if u.revokes {
					want = http.StatusUnauthorized
				}
				if got := f.sessionStatus(c); got != want {
					t.Errorf("carol's session after update: %d, want %d", got, want)
				}
			}
			if u.loginPW != "" && f.tryLogin("carol", u.loginPW) != http.StatusOK {
				t.Error("carol cannot sign in after the update")
			}
			if u.loginPW == "" && f.tryLogin("carol", carolPW) != http.StatusUnauthorized {
				t.Error("disabled carol can still sign in")
			}
		})
	}
	if f.tryLogin("carol", carolPW) != http.StatusUnauthorized {
		t.Error("the old password still signs in")
	}

	t.Run("delete", func(t *testing.T) {
		c := f.login("carol", carolPW2)
		if w := f.do(request{method: http.MethodDelete, path: carol, cookie: adminC}); w.Code != http.StatusNoContent {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}
		if got := f.sessionStatus(c); got != http.StatusUnauthorized {
			t.Errorf("deleted user's session: %d, want 401", got)
		}
		if slices.ContainsFunc(f.users(t, adminC), func(u userResp) bool { return u.Username == "carol" }) {
			t.Error("deleted user is still listed")
		}
	})
	for _, path := range []string{carol, "/api/v1/users/not-a-uuid"} {
		t.Run("missing "+path, func(t *testing.T) {
			wantProblem(t, f.do(request{method: http.MethodPut, path: path, body: map[string]any{"role": "viewer"}, cookie: adminC}), http.StatusNotFound, "user not found")
			wantProblem(t, f.do(request{method: http.MethodDelete, path: path, cookie: adminC}), http.StatusNotFound, "user not found")
		})
	}

	wantAudit := map[string]int{"user.create": 1, "user.update": 4, "user.delete": 1}
	for action, n := range wantAudit {
		rows := f.auditRows(action)
		if len(rows) != n {
			t.Errorf("audit %s = %q, want %d rows", action, rows, n)
		}
		for _, row := range rows {
			if !strings.HasPrefix(row, "admin "+action+" ") {
				t.Errorf("audit row %q has the wrong actor or action", row)
			}
			for _, pw := range []string{davePW, carolPW, carolPW2, "argon2"} {
				if strings.Contains(row, pw) {
					t.Errorf("audit row %q holds a password", row)
				}
			}
		}
	}
}

func TestManagedUserReadOnly(t *testing.T) {
	f := newFixture(t)
	if _, err := f.cat.Reconcile(t.Context(), managedFile()); err != nil {
		t.Fatal(err)
	}
	adminC := f.adminCookie()
	const opsPW = "ops-password-1"
	f.addUser("ops", opsPW, auth.RoleAdmin)
	if _, err := f.db.Exec(`UPDATE users SET managed = 1 WHERE username = 'ops'`); err != nil {
		t.Fatal(err)
	}
	ops := "/api/v1/users/" + f.userID("ops")
	const detail = "managed by config file /etc/hortix/hortix.yml"

	tests := []struct {
		name string
		req  request
	}{
		{"demote", request{method: http.MethodPut, path: ops, body: map[string]any{"role": "viewer"}, cookie: adminC}},
		{"disable", request{method: http.MethodPut, path: ops, body: map[string]any{"disabled": true}, cookie: adminC}},
		{"password", request{method: http.MethodPut, path: ops, body: map[string]any{"password": "other-password-1"}, cookie: adminC}},
		{"delete", request{method: http.MethodDelete, path: ops, cookie: adminC}},
		{"own password", request{method: http.MethodPut, path: "/api/v1/session/password",
			body: map[string]any{"current": opsPW, "new": "other-password-1"}, cookie: f.login("ops", opsPW)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantProblem(t, f.do(tt.req), http.StatusConflict, detail)
		})
	}
	for _, u := range f.users(t, adminC) {
		if u.Username == "ops" && (!u.Managed || u.Disabled || u.Role != "admin") {
			t.Errorf("managed user after refused changes = %+v", u)
		}
	}
	if f.tryLogin("ops", opsPW) != http.StatusOK {
		t.Error("managed user's password changed")
	}
}

func TestLastAdminProtected(t *testing.T) {
	const detail = "the last admin cannot be removed"
	tests := []struct {
		name string
		// second is the role of a second user; "" for none.
		second         auth.Role
		secondDisabled bool
		// target is the user acted on.
		target string
		method string
		body   map[string]any
		status int
	}{
		{"delete only admin", "", false, "admin", http.MethodDelete, nil, http.StatusConflict},
		{"disable only admin", "", false, "admin", http.MethodPut, map[string]any{"disabled": true}, http.StatusConflict},
		{"demote only admin", "", false, "admin", http.MethodPut, map[string]any{"role": "viewer"}, http.StatusConflict},
		{"demote only admin beside a viewer", auth.RoleViewer, false, "admin", http.MethodPut, map[string]any{"role": "viewer"}, http.StatusConflict},
		{"demote only enabled admin", auth.RoleAdmin, true, "admin", http.MethodPut, map[string]any{"role": "viewer"}, http.StatusConflict},
		{"delete one of two admins", auth.RoleAdmin, false, "second", http.MethodDelete, nil, http.StatusNoContent},
		{"disable one of two admins", auth.RoleAdmin, false, "second", http.MethodPut, map[string]any{"disabled": true}, http.StatusNoContent},
		{"demote one of two admins", auth.RoleAdmin, false, "second", http.MethodPut, map[string]any{"role": "viewer"}, http.StatusNoContent},
		{"demote self beside another admin", auth.RoleAdmin, false, "admin", http.MethodPut, map[string]any{"role": "viewer"}, http.StatusNoContent},
		{"delete a disabled admin", auth.RoleAdmin, true, "second", http.MethodDelete, nil, http.StatusNoContent},
		{"keep the only admin's role", "", false, "admin", http.MethodPut, map[string]any{"role": "admin"}, http.StatusNoContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			adminC := f.adminCookie()
			if tt.second != "" {
				f.addUser("second", "second-password-1", tt.second)
				if tt.secondDisabled {
					if _, err := f.db.Exec(`UPDATE users SET disabled_at = 1 WHERE username = 'second'`); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := f.users(t, adminC)
			w := f.do(request{method: tt.method, path: "/api/v1/users/" + f.userID(tt.target), body: tt.body, cookie: adminC})
			if tt.status == http.StatusConflict {
				wantProblem(t, w, tt.status, detail)
				if after := f.users(t, adminC); !slices.Equal(before, after) {
					t.Errorf("users changed by a refused request:\n%+v\n%+v", before, after)
				}
				return
			}
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.status, w.Body)
			}
		})
	}
}

func TestPasswordChangeRevokesOtherSessions(t *testing.T) {
	f := newFixture(t)
	const oldPW, newPW = "viewer-password-1", "viewer-password-2"
	f.addUser("vic", oldPW, auth.RoleViewer)
	current, other := f.login("vic", oldPW), f.login("vic", oldPW)
	change := func(c *http.Cookie, cur, next string) *httptest.ResponseRecorder {
		return f.do(request{method: http.MethodPut, path: "/api/v1/session/password", body: map[string]any{"current": cur, "new": next}, cookie: c})
	}

	t.Run("wrong current password", func(t *testing.T) {
		wantProblem(t, change(current, "wrong-password-1", newPW), http.StatusForbidden, "current password is wrong")
	})
	t.Run("short new password", func(t *testing.T) {
		wantProblem(t, change(current, oldPW, "short"), http.StatusUnprocessableEntity, auth.ErrPasswordTooShort.Error())
	})
	t.Run("not signed in", func(t *testing.T) {
		wantProblem(t, change(nil, oldPW, newPW), http.StatusUnauthorized, "authentication required")
	})
	if f.sessionStatus(other) != http.StatusOK {
		t.Fatal("a refused change revoked the other session")
	}

	if w := change(current, oldPW, newPW); w.Code != http.StatusNoContent {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	if got := f.sessionStatus(current); got != http.StatusOK {
		t.Errorf("current session after change: %d, want 200", got)
	}
	if got := f.sessionStatus(other); got != http.StatusUnauthorized {
		t.Errorf("other session after change: %d, want 401", got)
	}
	if f.tryLogin("vic", oldPW) != http.StatusUnauthorized {
		t.Error("old password still signs in")
	}
	if f.tryLogin("vic", newPW) != http.StatusOK {
		t.Error("new password does not sign in")
	}
	rows := f.auditRows("session.password_change")
	if len(rows) != 1 || !strings.HasPrefix(rows[0], "vic session.password_change vic ") {
		t.Errorf("audit rows = %q", rows)
	}
	for _, row := range rows {
		if strings.Contains(row, oldPW) || strings.Contains(row, newPW) {
			t.Errorf("audit row %q holds a password", row)
		}
	}
}

func TestUserSecretsNeverReturned(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie()
	const pw = "secret-password-77"
	var responses []string
	w := f.do(request{method: http.MethodPost, path: "/api/v1/users", body: map[string]any{"username": "sam", "password": pw, "role": "admin"}, cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	responses = append(responses, w.Body.String())
	sam := "/api/v1/users/" + f.userID("sam")
	for _, r := range []request{
		{method: http.MethodPut, path: sam, body: map[string]any{"password": pw + "x"}},
		{method: http.MethodPut, path: "/api/v1/session/password", body: map[string]any{"current": "wrong-password-1", "new": pw}},
		{method: http.MethodGet, path: "/api/v1/users"},
	} {
		r.cookie = adminC
		responses = append(responses, f.do(r).Body.String())
	}
	for _, body := range responses {
		for _, secret := range []string{pw, adminPW, "argon2", "password_hash", `"password"`} {
			if strings.Contains(body, secret) {
				t.Errorf("response holds %q: %s", secret, body)
			}
		}
	}
	if logs := f.logs.String(); strings.Contains(logs, pw) || strings.Contains(logs, "argon2") {
		t.Errorf("logs hold a secret: %s", logs)
	}
}
