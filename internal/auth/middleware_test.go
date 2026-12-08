package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireRoles(t *testing.T) {
	s, _, _ := newService(t)
	ctx := context.Background()
	mustCreate(t, s, "root", "root-password", RoleAdmin)
	mustCreate(t, s, "eve", "eve-password", RoleViewer)
	mustCreate(t, s, "gone", "gone-password", RoleAdmin)
	login := func(u, pw string) string {
		tok, _, err := s.Login(ctx, u, pw)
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
