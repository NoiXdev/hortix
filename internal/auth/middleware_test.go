package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/config"
)

func TestRequireRoles(t *testing.T) {
	s, _, _ := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "root", "root-password", RoleAdmin)
	mustCreate(t, s, "eve", "eve-password", RoleViewer)
	mustCreate(t, s, "gone", "gone-password", RoleAdmin)
	login := func(u, pw string) string {
		tok, _, err := loginToken(ctx, s, u, pw)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	adminTok, viewerTok, goneTok := login("root", "root-password"), login("eve", "eve-password"), login("gone", "gone-password")
	if _, err := s.DB.Exec(`UPDATE users SET disabled_at = 1 WHERE username = 'gone'`); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		require  Role
		cookie   string // Cookie header; "" sends none
		wantCode int
		wantBody string
		wantUser string
	}{
		{"no cookie, viewer route", RoleViewer, "", 401, "authentication required", ""},
		{"no cookie, admin route", RoleAdmin, "", 401, "authentication required", ""},
		{"empty cookie", RoleViewer, SessionCookie + "=", 401, "authentication required", ""},
		{"garbage cookie", RoleViewer, SessionCookie + "=garbage", 401, "authentication required", ""},
		{"token in another cookie", RoleViewer, "session=" + adminTok, 401, "authentication required", ""},
		{"disabled user", RoleViewer, SessionCookie + "=" + goneTok, 401, "authentication required", ""},
		{"viewer on viewer route", RoleViewer, SessionCookie + "=" + viewerTok, 200, "", "eve"},
		{"viewer on admin route", RoleAdmin, SessionCookie + "=" + viewerTok, 403, "forbidden", ""},
		{"admin on admin route", RoleAdmin, SessionCookie + "=" + adminTok, 200, "", "root"},
		{"admin on viewer route", RoleViewer, SessionCookie + "=" + adminTok, 200, "", "root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen string
			h := s.Require(tt.require)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				u, ok := UserFrom(r.Context())
				if !ok {
					t.Error("UserFrom: no user in a handler behind Require")
				}
				seen = u.Username
			}))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
			if tt.cookie != "" {
				req.Header.Set("Cookie", tt.cookie)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if seen != tt.wantUser {
				t.Errorf("handler saw user %q, want %q", seen, tt.wantUser)
			}
			if tt.wantBody == "" {
				return
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body) != 1 || body["error"] != tt.wantBody {
				t.Errorf("body = %s, want {\"error\":%q}", rec.Body, tt.wantBody)
			}
		})
	}
}

func TestUserFromWithoutUser(t *testing.T) {
	if u, ok := UserFrom(context.Background()); ok || u != (User{}) {
		t.Errorf("UserFrom(empty) = %+v, %v", u, ok)
	}
}

func TestRequireUnknownRolePanics(t *testing.T) {
	s, _, _ := newService(t)
	defer func() {
		if recover() == nil {
			t.Error("Require(\"root\") did not panic")
		}
	}()
	s.Require(Role("root"))
}

func TestRequireLogsLookupFailure(t *testing.T) {
	s, st, _ := newService(t)
	var logs bytes.Buffer
	s.Log = slog.New(slog.NewTextHandler(&logs, nil))
	mustCreate(t, s, "root", "root-password", RoleAdmin)
	tok, _, err := loginToken(context.Background(), s, "root", "root-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	h := s.Require(RoleViewer)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("handler reached although the session lookup failed")
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
	req.Header.Set("Cookie", SessionCookie+"="+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError || rec.Body.String() != `{"error":"internal error"}` {
		t.Errorf("response = %d %s, want 500 internal error", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), "session lookup failed") || !strings.Contains(logs.String(), "err=") {
		t.Errorf("log = %q, want a session lookup failure with its error", logs.String())
	}
	if strings.Contains(logs.String(), tok) {
		t.Error("log contains the session token")
	}
}

func TestRequireNilLogDiscards(t *testing.T) {
	s, st, _ := newService(t)
	mustCreate(t, s, "root", "root-password", RoleAdmin)
	tok, _, err := loginToken(context.Background(), s, "root", "root-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
	req.Header.Set("Cookie", SessionCookie+"="+tok)
	rec := httptest.NewRecorder()
	s.Require(RoleViewer)(http.NotFoundHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

// TestRequireReadsRoleLive shows why a lowered role needs no session
// revocation: Require sees the new role on the next request.
func TestRequireReadsRoleLive(t *testing.T) {
	s, _, _ := newService(t)
	ctx := context.Background()
	cfg := []config.User{{Username: "ops", Role: "admin", Password: "ops-password-1"}}
	if err := s.ReconcileUsers(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	tok, _, err := loginToken(ctx, s, "ops", "ops-password-1")
	if err != nil {
		t.Fatal(err)
	}
	serve := func() int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/x", nil)
		req.Header.Set("Cookie", SessionCookie+"="+tok)
		rec := httptest.NewRecorder()
		s.Require(RoleAdmin)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, req)
		return rec.Code
	}
	if code := serve(); code != http.StatusOK {
		t.Fatalf("admin before the change = %d, want 200", code)
	}
	cfg[0].Role = "viewer"
	if err := s.ReconcileUsers(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if code := serve(); code != http.StatusForbidden {
		t.Errorf("after lowering the role = %d, want 403 on the same session", code)
	}
}
