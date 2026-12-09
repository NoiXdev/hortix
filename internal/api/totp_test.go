package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/noixdev/hortix/internal/auth"
)

// totpKeyResp is the body of POST /session/totp/setup.
type totpKeyResp struct {
	Secret     string `json:"secret"`
	OTPAuthURL string `json:"otpauth_url"`
}

// loginResp is the body of POST /session.
type loginResp struct {
	Username     string `json:"username"`
	Role         string `json:"role"`
	TOTPRequired bool   `json:"totp_required"`
	Challenge    string `json:"challenge"`
}

// totpCode returns the TOTP code of secret at the instant.
func totpCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := totp.GenerateCodeCustom(secret, at, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// badCode returns a code valid for no step within the skew of now.
func badCode(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	valid := map[string]bool{}
	for _, d := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		valid[totpCode(t, secret, now.Add(d))] = true
	}
	for _, c := range []string{"000000", "111111", "222222"} {
		if !valid[c] {
			return c
		}
	}
	t.Fatal("no bad code found")
	return ""
}

// setupTOTP starts a TOTP setup with the cookie.
func (f *fixture) setupTOTP(c *http.Cookie) totpKeyResp {
	f.t.Helper()
	w := f.do(request{method: http.MethodPost, path: "/api/v1/session/totp/setup", cookie: c})
	if w.Code != http.StatusOK {
		f.t.Fatalf("setup TOTP: %d %s", w.Code, w.Body)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		f.t.Errorf("setup TOTP: Cache-Control = %q, want no-store", cc)
	}
	return decode[totpKeyResp](f.t, w)
}

// confirmTOTP confirms the pending setup with the password and code.
func (f *fixture) confirmTOTP(c *http.Cookie, pw, code string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(request{method: http.MethodPost, path: "/api/v1/session/totp/confirm", body: map[string]string{"password": pw, "code": code}, cookie: c})
}

// enableTOTP signs the user in, enables TOTP and advances the clock past
// the step the confirmation spent. It returns the session and the secret.
func (f *fixture) enableTOTP(username, pw string) (*http.Cookie, string) {
	f.t.Helper()
	c := f.login(username, pw)
	key := f.setupTOTP(c)
	if w := f.confirmTOTP(c, pw, totpCode(f.t, key.Secret, f.clk.Now())); w.Code != http.StatusNoContent {
		f.t.Fatalf("confirm TOTP: %d %s", w.Code, w.Body)
	}
	f.clk.Add(30 * time.Second)
	return c, key.Secret
}

// passwordStep posts the password and returns the challenge.
func (f *fixture) passwordStep(username, pw string) string {
	f.t.Helper()
	w := f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": username, "password": pw}})
	if w.Code != http.StatusOK {
		f.t.Fatalf("login %s: %d %s", username, w.Code, w.Body)
	}
	body := decode[loginResp](f.t, w)
	if !body.TOTPRequired || body.Challenge == "" {
		f.t.Fatalf("login %s: body %s, want a challenge", username, w.Body)
	}
	return body.Challenge
}

// codeStep answers a challenge.
func (f *fixture) codeStep(challenge, code string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(request{method: http.MethodPost, path: "/api/v1/session/totp", body: map[string]string{"challenge": challenge, "code": code}})
}

// wantNoSetCookie fails when the response has a Set-Cookie header at all,
// even an empty one.
func wantNoSetCookie(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if v, ok := w.Header()["Set-Cookie"]; ok {
		t.Errorf("response sets cookies %q, want no Set-Cookie header", v)
	}
}

func TestTOTPLoginFlow(t *testing.T) {
	f := newFixture(t)
	const pw = "alice-password-1"
	f.addUser("alice", pw, auth.RoleViewer)

	t.Run("a password-only login keeps its response", func(t *testing.T) {
		w := f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": "alice", "password": pw}})
		if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
			t.Fatalf("login: %d %v %s", w.Code, w.Result().Cookies(), w.Body)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"totp_required", "challenge"} {
			if _, ok := body[k]; ok {
				t.Errorf("password-only login body has %q: %s", k, w.Body)
			}
		}
	})

	_, secret := f.enableTOTP("alice", pw)
	var challenge string
	t.Run("the password alone sets no cookie", func(t *testing.T) {
		w := f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": "alice", "password": pw}})
		if w.Code != http.StatusOK {
			t.Fatalf("login: %d %s", w.Code, w.Body)
		}
		wantNoSetCookie(t, w)
		body := decode[loginResp](t, w)
		if !body.TOTPRequired || body.Challenge == "" || body.Username != "alice" || body.Role != "viewer" {
			t.Fatalf("body = %s", w.Body)
		}
		challenge = body.Challenge
	})
	t.Run("a wrong password is still refused", func(t *testing.T) {
		wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": "alice", "password": "wrong-password-1"}}),
			http.StatusUnauthorized, "invalid username or password")
	})
	wrong := badCode(t, secret, f.clk.Now())
	t.Run("a wrong code", func(t *testing.T) {
		w := f.codeStep(challenge, wrong)
		wantProblem(t, w, http.StatusUnauthorized, "invalid code")
		wantNoSetCookie(t, w)
		rows := f.auditRows("session.login_failed")
		if len(rows) != 2 || rows[1] != `anonymous session.login_failed alice {"reason":"invalid code"}` {
			t.Errorf("audit rows = %q", rows)
		}
	})
	t.Run("the right code signs in", func(t *testing.T) {
		w := f.codeStep(challenge, totpCode(t, secret, f.clk.Now()))
		if w.Code != http.StatusOK {
			t.Fatalf("code: %d %s", w.Code, w.Body)
		}
		if got := decode[sessionBody](t, w); got.Username != "alice" || got.Role != "viewer" {
			t.Errorf("body = %s", w.Body)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("cookies = %v, want one", cookies)
		}
		c := cookies[0]
		if c.Name != auth.SessionCookie || c.Value == "" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode ||
			c.Path != "/" || c.MaxAge != int((12*time.Hour).Seconds()) {
			t.Errorf("cookie = %+v", c)
		}
		if got := f.sessionStatus(c); got != http.StatusOK {
			t.Errorf("session: %d", got)
		}
		rows := f.auditRows("session.login")
		if len(rows) == 0 || rows[len(rows)-1] != `alice session.login alice {"second_factor":"totp"}` {
			t.Errorf("audit rows = %q", rows)
		}
	})
	t.Run("the challenge is single-use", func(t *testing.T) {
		f.clk.Add(30 * time.Second)
		wantProblem(t, f.codeStep(challenge, totpCode(t, secret, f.clk.Now())), http.StatusUnauthorized, "invalid or expired challenge")
	})
	t.Run("an expired challenge", func(t *testing.T) {
		ch := f.passwordStep("alice", pw)
		f.clk.Add(5 * time.Minute)
		wantProblem(t, f.codeStep(ch, totpCode(t, secret, f.clk.Now())), http.StatusUnauthorized, "invalid or expired challenge")
	})
	for _, leak := range []string{secret, wrong, "otpauth"} {
		if logs := f.logs.String(); strings.Contains(logs, leak) {
			t.Errorf("logs hold %q: %s", leak, logs)
		}
	}
	for _, row := range append(f.auditRows("session.login_failed"), f.auditRows("session.login")...) {
		if strings.Contains(row, secret) || strings.Contains(row, wrong) {
			t.Errorf("audit row %q holds the secret or the code", row)
		}
	}
}

func TestTOTPSetupConfirmDisable(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie()
	const pw = "vic-password-1"
	f.addUser("vic", pw, auth.RoleViewer)
	c, other := f.login("vic", pw), f.login("vic", pw)
	enabled := func() bool {
		for _, u := range f.users(t, adminC) {
			if u.Username == "vic" {
				return u.TOTPEnabled
			}
		}
		t.Fatal("vic not listed")
		return false
	}
	disable := func(c *http.Cookie, password string) *httptest.ResponseRecorder {
		return f.do(request{method: http.MethodDelete, path: "/api/v1/session/totp", body: map[string]string{"password": password}, cookie: c})
	}

	wantProblem(t, f.confirmTOTP(c, pw, "123456"), http.StatusConflict, "no TOTP setup in progress")
	wantProblem(t, disable(c, pw), http.StatusConflict, "TOTP is not enabled")

	first := f.setupTOTP(c)
	u, err := url.Parse(first.OTPAuthURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/Hortix:vic" || q.Get("issuer") != "Hortix" || q.Get("secret") != first.Secret ||
		q.Get("algorithm") != "SHA1" || q.Get("digits") != "6" || q.Get("period") != "30" {
		t.Errorf("otpauth URL = %q", first.OTPAuthURL)
	}
	if enabled() {
		t.Error("a pending setup shows as enabled")
	}
	second := f.setupTOTP(c)
	if second.Secret == first.Secret {
		t.Fatal("a second setup kept the secret")
	}
	if rows := f.auditRows("session.totp_enable"); len(rows) != 0 {
		t.Errorf("setup wrote %q", rows)
	}

	t.Run("the replaced secret no longer confirms", func(t *testing.T) {
		wantProblem(t, f.confirmTOTP(c, pw, totpCode(t, first.Secret, f.clk.Now())), http.StatusUnprocessableEntity, "invalid code")
	})
	t.Run("a wrong code", func(t *testing.T) {
		wantProblem(t, f.confirmTOTP(c, pw, badCode(t, second.Secret, f.clk.Now())), http.StatusUnprocessableEntity, "invalid code")
	})
	if f.sessionStatus(other) != http.StatusOK {
		t.Fatal("a refused confirmation ended the other session")
	}
	t.Run("a wrong password", func(t *testing.T) {
		wantProblem(t, f.confirmTOTP(c, "wrong-password-1", totpCode(t, second.Secret, f.clk.Now())), http.StatusForbidden, "current password is wrong")
		if enabled() {
			t.Error("a wrong password enabled TOTP")
		}
	})
	t.Run("confirm", func(t *testing.T) {
		if w := f.confirmTOTP(c, pw, totpCode(t, second.Secret, f.clk.Now())); w.Code != http.StatusNoContent {
			t.Fatalf("confirm: %d %s", w.Code, w.Body)
		}
		if !enabled() {
			t.Error("user does not show TOTP as enabled")
		}
		if f.sessionStatus(c) != http.StatusOK || f.sessionStatus(other) != http.StatusUnauthorized {
			t.Error("enabling must keep the current session and end the others")
		}
		if rows := f.auditRows("session.totp_enable"); len(rows) != 1 || rows[0] != "vic session.totp_enable vic null" {
			t.Errorf("audit rows = %q", rows)
		}
	})
	t.Run("setup while enabled is refused", func(t *testing.T) {
		wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/session/totp/setup", cookie: c}), http.StatusConflict, "TOTP is already enabled; disable it first")
		wantProblem(t, f.confirmTOTP(c, pw, totpCode(t, second.Secret, f.clk.Now())), http.StatusConflict, "TOTP is already enabled; disable it first")
	})
	t.Run("disable needs the password", func(t *testing.T) {
		wantProblem(t, disable(c, "wrong-password-1"), http.StatusForbidden, "current password is wrong")
		wantProblem(t, disable(nil, pw), http.StatusUnauthorized, "authentication required")
		if !enabled() {
			t.Error("a refused disable turned TOTP off")
		}
	})
	t.Run("disable", func(t *testing.T) {
		f.clk.Add(30 * time.Second) // past the step the confirmation used
		other := f.loginWithTOTP("vic", pw, second.Secret)
		if w := disable(c, pw); w.Code != http.StatusNoContent {
			t.Fatalf("disable: %d %s", w.Code, w.Body)
		}
		if enabled() {
			t.Error("TOTP still enabled")
		}
		if f.sessionStatus(c) != http.StatusOK || f.sessionStatus(other) != http.StatusUnauthorized {
			t.Error("disabling must keep the current session and end the others")
		}
		if rows := f.auditRows("session.totp_disable"); len(rows) != 1 || rows[0] != "vic session.totp_disable vic null" {
			t.Errorf("audit rows = %q", rows)
		}
		f.login("vic", pw) // password-only again
	})
	t.Run("a viewer may set up TOTP again", func(*testing.T) {
		f.setupTOTP(c)
	})
}

// loginWithTOTP signs a TOTP user in with the current code and advances the
// clock past its step.
func (f *fixture) loginWithTOTP(username, pw, secret string) *http.Cookie {
	f.t.Helper()
	w := f.codeStep(f.passwordStep(username, pw), totpCode(f.t, secret, f.clk.Now()))
	if w.Code != http.StatusOK {
		f.t.Fatalf("TOTP login %s: %d %s", username, w.Code, w.Body)
	}
	f.clk.Add(30 * time.Second)
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			return c
		}
	}
	f.t.Fatalf("TOTP login %s: no session cookie", username)
	return nil
}

func TestAdminResetTOTP(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie()
	const pw = "bob-password-1"
	f.addUser("bob", pw, auth.RoleViewer)
	bobC, _ := f.enableTOTP("bob", pw)
	pending := f.passwordStep("bob", pw)
	bob := "/api/v1/users/" + f.userID("bob") + "/totp"
	// The config file does not own TOTP: a managed user is reset as well.
	if _, err := f.db.Exec(`UPDATE users SET managed = 1 WHERE username = 'bob'`); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		path   string
		status int
		detail string
	}{
		{"unknown user", "/api/v1/users/" + anyUserID + "/totp", http.StatusNotFound, "user not found"},
		{"malformed id", "/api/v1/users/nope/totp", http.StatusNotFound, "user not found"},
		{"own TOTP", "/api/v1/users/" + f.userID("admin") + "/totp", http.StatusConflict, "use DELETE /api/v1/session/totp to disable your own TOTP"},
		{"reset", bob, http.StatusNoContent, ""},
		{"reset again is a no-op", bob, http.StatusNoContent, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodDelete, path: tt.path, cookie: adminC})
			if tt.status >= 400 {
				wantProblem(t, w, tt.status, tt.detail)
				return
			}
			if w.Code != tt.status {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
		})
	}
	for _, u := range f.users(t, adminC) {
		if u.Username == "bob" && u.TOTPEnabled {
			t.Error("bob still has TOTP")
		}
	}
	if f.sessionStatus(bobC) != http.StatusUnauthorized {
		t.Error("the reset kept bob's session")
	}
	if f.sessionStatus(adminC) != http.StatusOK {
		t.Error("the reset ended the admin's session")
	}
	wantProblem(t, f.codeStep(pending, "123456"), http.StatusUnauthorized, "invalid or expired challenge")
	f.login("bob", pw) // password-only again
	rows := f.auditRows("user.totp_reset")
	if len(rows) != 2 || !strings.HasPrefix(rows[0], "admin user.totp_reset bob ") {
		t.Errorf("audit rows = %q", rows)
	}
}
