package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

type credentialResp struct {
	ID            string   `json:"id"`
	User          string   `json:"user"`
	PasswordSet   bool     `json:"password_set"`
	Managed       bool     `json:"managed"`
	ConfigRemoved bool     `json:"config_removed"`
	UsedBy        []string `json:"used_by"`
}

func (f *fixture) credentials(t *testing.T, c *http.Cookie) []credentialResp {
	t.Helper()
	return decode[struct {
		Credentials []credentialResp `json:"credentials"`
	}](t, f.do(request{method: http.MethodGet, path: "/api/v1/credentials", cookie: c})).Credentials
}

func TestCredentialPasswordWriteOnly(t *testing.T) {
	f := newFixture(t)
	f.seed()
	adminC := f.adminCookie()
	const newPW = "new-password-9a1b"
	secrets := []string{credPassword, newPW}

	tests := []struct {
		name string
		req  request
		code int
	}{
		{"create", request{method: http.MethodPost, path: "/api/v1/credentials", body: map[string]any{"id": "other", "user": "app", "password": newPW}}, http.StatusCreated},
		{"update keeps password", request{method: http.MethodPut, path: "/api/v1/credentials/other", body: map[string]any{"user": "app2"}}, http.StatusNoContent},
		{"update password", request{method: http.MethodPut, path: "/api/v1/credentials/other", body: map[string]any{"user": "app2", "password": newPW + "x"}}, http.StatusNoContent},
		{"bad id", request{method: http.MethodPost, path: "/api/v1/credentials", body: map[string]any{"id": "Bad ID", "user": "u", "password": newPW}}, http.StatusUnprocessableEntity},
		{"missing password", request{method: http.MethodPost, path: "/api/v1/credentials", body: map[string]any{"id": "nopw", "user": "u"}}, http.StatusUnprocessableEntity},
		{"taken id", request{method: http.MethodPost, path: "/api/v1/credentials", body: map[string]any{"id": "dbcred", "user": "u", "password": newPW}}, http.StatusUnprocessableEntity},
		{"unknown field", request{method: http.MethodPost, path: "/api/v1/credentials", body: map[string]any{"id": "x1", "user": "u", "password": newPW, "extra": 1}}, http.StatusUnprocessableEntity},
		{"list", request{method: http.MethodGet, path: "/api/v1/credentials"}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.req.cookie = adminC
			w := f.do(tt.req)
			if w.Code != tt.code {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.code, w.Body)
			}
			for _, secret := range secrets {
				if strings.Contains(w.Body.String(), secret) {
					t.Errorf("response holds %q: %s", secret, w.Body)
				}
			}
			if strings.Contains(w.Body.String(), `"password"`) {
				t.Errorf("response has a password field: %s", w.Body)
			}
		})
	}
	byID := map[string]credentialResp{}
	for _, c := range f.credentials(t, adminC) {
		byID[c.ID] = c
	}
	if c := byID["dbcred"]; !c.PasswordSet || c.User != "root" || !slices.Equal(c.UsedBy, []string{"web/shop"}) || c.Managed {
		t.Errorf("dbcred = %+v", c)
	}
	if c := byID["other"]; !c.PasswordSet || c.User != "app2" || len(c.UsedBy) != 0 {
		t.Errorf("other = %+v", c)
	}
	for _, action := range []string{"credential.create", "credential.update"} {
		rows := f.auditRows(action)
		if len(rows) == 0 || !strings.HasPrefix(rows[0], "admin "+action+" other ") {
			t.Errorf("audit rows for %s = %q", action, rows)
		}
		for _, r := range rows {
			if slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(r, s) }) {
				t.Errorf("audit row %q holds a secret", r)
			}
		}
	}
	if w := f.do(request{method: http.MethodDelete, path: "/api/v1/credentials/other", cookie: adminC}); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d %s", w.Code, w.Body)
	}
	wantProblem(t, f.do(request{method: http.MethodDelete, path: "/api/v1/credentials/other", cookie: adminC}), http.StatusNotFound, "")
	wantProblem(t, f.do(request{method: http.MethodPut, path: "/api/v1/credentials/ghost", body: map[string]any{"user": "u"}, cookie: adminC}), http.StatusNotFound, "")
	if logs := f.logs.String(); slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(logs, s) }) {
		t.Errorf("logs hold a secret: %s", logs)
	}
}
