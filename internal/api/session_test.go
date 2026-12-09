package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/auth"
)

func TestSetupFlow(t *testing.T) {
	f := newFixture(t)
	token, err := f.setup.SetupToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	type needed struct {
		Needed bool `json:"needed"`
	}
	setupBody := func(tok, user, pw string) map[string]string {
		return map[string]string{"token": tok, "username": user, "password": pw}
	}

	steps := []struct {
		name       string
		req        request
		wantStatus int
		wantDetail string
		wantNeeded *bool
	}{
		{name: "status before", req: request{method: http.MethodGet, path: "/api/v1/setup/status"}, wantStatus: http.StatusOK, wantNeeded: new(true)},
		{name: "wrong token", req: request{method: http.MethodPost, path: "/api/v1/setup", body: setupBody("nope", "root", "root-password-1")},
			wantStatus: http.StatusForbidden, wantDetail: "invalid setup token"},
		{name: "short password", req: request{method: http.MethodPost, path: "/api/v1/setup", body: setupBody(token, "root", "short")},
			wantStatus: http.StatusUnprocessableEntity, wantDetail: auth.ErrPasswordTooShort.Error()},
		{name: "bad username", req: request{method: http.MethodPost, path: "/api/v1/setup", body: setupBody(token, "ro ot", "root-password-1")},
			wantStatus: http.StatusUnprocessableEntity, wantDetail: auth.ErrInvalidUsername.Error()},
		{name: "complete", req: request{method: http.MethodPost, path: "/api/v1/setup", body: setupBody(token, "root", "root-password-1")},
			wantStatus: http.StatusNoContent},
		{name: "status after", req: request{method: http.MethodGet, path: "/api/v1/setup/status"}, wantStatus: http.StatusOK, wantNeeded: new(false)},
		{name: "token is single-use", req: request{method: http.MethodPost, path: "/api/v1/setup", body: setupBody(token, "root2", "root-password-2")},
			wantStatus: http.StatusForbidden, wantDetail: "invalid setup token"},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			w := f.do(st.req)
			if st.wantStatus >= 400 {
				wantProblem(t, w, st.wantStatus, st.wantDetail)
				return
			}
			if w.Code != st.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, st.wantStatus, w.Body)
			}
			if st.wantNeeded != nil {
				if got := decode[needed](t, w); got.Needed != *st.wantNeeded {
					t.Errorf("needed = %v, want %v", got.Needed, *st.wantNeeded)
				}
			}
		})
	}

	c := f.login("root", "root-password-1")
	w := f.do(request{method: http.MethodGet, path: "/api/v1/session", cookie: c})
	if got := decode[sessionBody](t, w); got.Username != "root" || got.Role != "admin" {
		t.Errorf("session = %+v, want root admin", got)
	}
	if got, want := f.auditRows("setup.complete"), []string{"system setup.complete root null"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("audit = %q, want %q", got, want)
	}
}

func TestLoginLogout(t *testing.T) {
	f := newFixture(t)
	f.addUser("alice", "alice-password-1", auth.RoleViewer)
	attempts := []struct {
		name       string
		user, pw   string
		wantStatus int
	}{
		{"wrong password", "alice", "wrong-password-1", http.StatusUnauthorized},
		{"unknown user", "mallory", "alice-password-1", http.StatusUnauthorized},
		{"empty body fields", "", "", http.StatusUnauthorized},
	}
	for _, a := range attempts {
		t.Run(a.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": a.user, "password": a.pw}})
			wantProblem(t, w, a.wantStatus, "invalid username or password")
			if len(w.Result().Cookies()) != 0 {
				t.Errorf("failed login set cookies %v", w.Result().Cookies())
			}
		})
	}

	w := f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": "alice", "password": "alice-password-1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	if got := decode[sessionBody](t, w); got.Username != "alice" || got.Role != "viewer" {
		t.Errorf("login body = %+v", got)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %v, want one", cookies)
	}
	c := cookies[0]
	if c.Name != auth.SessionCookie || c.Value == "" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode ||
		c.Path != "/" || c.MaxAge != int((12*time.Hour).Seconds()) || c.Secure {
		t.Errorf("cookie = %+v", c)
	}

	w = f.do(request{method: http.MethodGet, path: "/api/v1/session", cookie: c})
	if got := decode[sessionBody](t, w); w.Code != http.StatusOK || got.Username != "alice" || got.Role != "viewer" {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	w = f.do(request{method: http.MethodDelete, path: "/api/v1/session", cookie: c})
	if w.Code != http.StatusNoContent {
		t.Fatalf("logout: %d %s", w.Code, w.Body)
	}
	if out := w.Result().Cookies(); len(out) != 1 || out[0].Name != auth.SessionCookie || out[0].MaxAge >= 0 || out[0].Value != "" {
		t.Errorf("logout cookies = %+v, want the session cookie expired", out)
	}
	wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/session", cookie: c}), http.StatusUnauthorized, "authentication required")
	wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/session"}), http.StatusUnauthorized, "authentication required")

	wantAudit := map[string][]string{
		"session.login_failed": {"anonymous session.login_failed alice null", "anonymous session.login_failed mallory null", "anonymous session.login_failed  null"},
		"session.login":        {"alice session.login alice null"},
		"session.logout":       {"alice session.logout alice null"},
	}
	for action, want := range wantAudit {
		if got := f.auditRows(action); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("audit %s = %q, want %q", action, got, want)
		}
	}
}

func TestSessionCookieSecure(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		tls       bool
		want      bool
	}{
		{"plain http", "http://hortix.example", false, false},
		{"https public URL", "https://hortix.example", false, true},
		{"TLS request", "", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, withPublicURL(tt.publicURL))
			f.addUser("alice", "alice-password-1", auth.RoleAdmin)
			w := f.do(request{method: http.MethodPost, path: "/api/v1/session", tls: tt.tls,
				body: map[string]string{"username": "alice", "password": "alice-password-1"}})
			cookies := w.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Secure != tt.want {
				t.Errorf("cookies = %+v, want Secure %v", cookies, tt.want)
			}
		})
	}
}

func TestPasswordHashConcurrencyCap(t *testing.T) {
	f := newFixture(t)
	f.srv.slotWait = 50 * time.Millisecond
	// Sign in before the fake login below takes over.
	adminC := f.adminCookie()
	f.addUser("bob", "bob-password-1", auth.RoleViewer)
	bob := "/api/v1/users/" + f.userID("bob")
	entered := make(chan struct{}, hashSlots)
	release := make(chan struct{})
	f.srv.login = func(context.Context, string, string) (auth.LoginResult, error) {
		entered <- struct{}{}
		<-release
		return auth.LoginResult{}, auth.ErrBadCredentials
	}
	loginReq := request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": "a", "password": "b"}}

	var wg sync.WaitGroup
	codes := make(chan int, hashSlots)
	for range hashSlots {
		wg.Go(func() { codes <- f.do(loginReq).Code })
	}
	for range hashSlots {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("logins did not reach the password check")
		}
	}

	blocked := []struct {
		name string
		req  request
	}{
		{"login", loginReq},
		{"setup", request{method: http.MethodPost, path: "/api/v1/setup", body: map[string]string{"token": "t", "username": "root", "password": "root-password-1"}}},
		{"create user", request{method: http.MethodPost, path: "/api/v1/users", cookie: adminC,
			body: map[string]string{"username": "carol", "password": "carol-password-1", "role": "viewer"}}},
		{"set password", request{method: http.MethodPut, path: bob, cookie: adminC, body: map[string]string{"password": "bob-password-2"}}},
		{"change own password", request{method: http.MethodPut, path: "/api/v1/session/password", cookie: adminC,
			body: map[string]string{"current": adminPW, "new": "admin-password-2"}}},
		{"disable TOTP", request{method: http.MethodDelete, path: "/api/v1/session/totp", cookie: adminC,
			body: map[string]string{"password": adminPW}}},
		{"confirm TOTP", request{method: http.MethodPost, path: "/api/v1/session/totp/confirm", cookie: adminC,
			body: map[string]string{"password": adminPW, "code": "123456"}}},
	}
	for _, b := range blocked {
		t.Run(b.name, func(t *testing.T) {
			w := f.do(b.req)
			wantProblem(t, w, http.StatusTooManyRequests, "")
			if got := w.Header().Get("Retry-After"); got != "5" {
				t.Errorf("Retry-After = %q, want 5", got)
			}
		})
	}

	close(release)
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != http.StatusUnauthorized {
			t.Errorf("held login answered %d, want 401", c)
		}
	}
	// The slots are free again.
	if w := f.do(loginReq); w.Code != http.StatusUnauthorized {
		t.Errorf("login after release: %d, want 401", w.Code)
	}
}

// sessionBody is the body of GET /session and of a login.
type sessionBody struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

func TestSessionCookieRefresh(t *testing.T) {
	tests := []struct {
		name      string
		advance   time.Duration
		req       request
		wantCodes int
		// wantMaxAge is the Max-Age of the one session cookie in the
		// response; 0 means no cookie.
		wantMaxAge int
	}{
		{"fresh session sends no cookie", time.Minute, request{method: http.MethodGet, path: "/api/v1/session"}, http.StatusOK, 0},
		{"renewed session refreshes the cookie", 11*time.Hour + 30*time.Minute, request{method: http.MethodGet, path: "/api/v1/session"}, http.StatusOK, 43200},
		{"admin route refreshes too", 11*time.Hour + 30*time.Minute, request{method: http.MethodPost, path: "/api/v1/config/reload"}, http.StatusOK, 43200},
		{"logout only expires the cookie", 11*time.Hour + 30*time.Minute, request{method: http.MethodDelete, path: "/api/v1/session"}, http.StatusNoContent, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.adminCookie()
			f.clk.Add(tt.advance)
			tt.req.cookie = c
			w := f.do(tt.req)
			if w.Code != tt.wantCodes {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantCodes, w.Body)
			}
			cookies := w.Result().Cookies()
			if tt.wantMaxAge == 0 {
				if len(cookies) != 0 {
					t.Errorf("cookies = %+v, want none", cookies)
				}
				return
			}
			if len(cookies) != 1 {
				t.Fatalf("cookies = %+v, want exactly one", cookies)
			}
			got := cookies[0]
			if got.Name != auth.SessionCookie || got.MaxAge != tt.wantMaxAge || !got.HttpOnly ||
				got.SameSite != http.SameSiteLaxMode || got.Path != "/" {
				t.Errorf("cookie = %+v, want Max-Age %d", got, tt.wantMaxAge)
			}
			if tt.wantMaxAge > 0 && got.Value != c.Value {
				t.Errorf("refreshed cookie carries another token")
			}
		})
	}
}

func TestSessionConfigPath(t *testing.T) {
	tests := []struct {
		name string
		opts []option
		want string
	}{
		{"with a config file", []option{withConfigPath("/etc/hortix/hortix.yml")}, "/etc/hortix/hortix.yml"},
		{"without a config file", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, tt.opts...)
			got := decode[struct {
				ConfigPath string `json:"config_path"`
			}](t, f.do(request{method: http.MethodGet, path: "/api/v1/session", cookie: f.viewerCookie()}))
			if got.ConfigPath != tt.want {
				t.Errorf("config_path = %q, want %q", got.ConfigPath, tt.want)
			}
		})
	}
}

func TestStatusHasNoConfigPath(t *testing.T) {
	f := newFixture(t, withConfigPath("/etc/hortix/hortix.yml"))
	body := f.do(request{method: http.MethodGet, path: "/api/v1/status", cookie: f.viewerCookie()}).Body.String()
	if strings.Contains(body, "config_path") || strings.Contains(body, "/etc/hortix") {
		t.Errorf("status leaks the config path: %s", body)
	}
}

// TestSessionAccountFlags checks the account flags GET /session adds for
// the account page: each is true when it applies, else false or absent.
func TestSessionAccountFlags(t *testing.T) {
	const pw = "vic-password-1"
	tests := []struct {
		name    string
		prepare func(f *fixture) *http.Cookie
		want    map[string]bool
	}{
		{"a plain user", func(f *fixture) *http.Cookie { return f.login("vic", pw) },
			map[string]bool{"totp_enabled": false, "managed": false}},
		{"with TOTP", func(f *fixture) *http.Cookie { c, _ := f.enableTOTP("vic", pw); return c },
			map[string]bool{"totp_enabled": true, "managed": false}},
		{"managed by the config file", func(f *fixture) *http.Cookie {
			if _, err := f.db.Exec(`UPDATE users SET managed = 1 WHERE username = 'vic'`); err != nil {
				f.t.Fatal(err)
			}
			return f.login("vic", pw)
		}, map[string]bool{"totp_enabled": false, "managed": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.addUser("vic", pw, auth.RoleViewer)
			c := tt.prepare(f)
			got := decode[map[string]any](t, f.do(request{method: http.MethodGet, path: "/api/v1/session", cookie: c}))
			for key, want := range tt.want {
				v, present := got[key]
				if want && v != true {
					t.Errorf("%s = %v, want true", key, v)
				}
				if !want && present && v != false {
					t.Errorf("%s = %v, want false or absent", key, v)
				}
			}
		})
	}
}
