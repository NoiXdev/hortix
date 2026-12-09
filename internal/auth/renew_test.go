package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRequireReportsRenewal(t *testing.T) {
	s, _, clk := newService(t)
	mustCreate(t, s, "root", "root-password", RoleAdmin)
	tok, _, err := loginToken(context.Background(), s, "root", "root-password")
	if err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		name    string
		advance time.Duration
		want    bool
	}{
		{"fresh session", 0, false},
		{"still more than 11h left", 59 * time.Minute, false},
		{"less than 11h left slides", 2 * time.Minute, true},
		{"just slid", time.Minute, false},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			clk.Add(st.advance)
			var got, called bool
			h := s.Require(RoleViewer)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				called, got = true, SessionRenewed(r.Context())
			}))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
			req.Header.Set("Cookie", SessionCookie+"="+tok)
			h.ServeHTTP(httptest.NewRecorder(), req)
			if !called {
				t.Fatal("Require refused the session")
			}
			if got != st.want {
				t.Errorf("SessionRenewed = %v, want %v", got, st.want)
			}
		})
	}
}
