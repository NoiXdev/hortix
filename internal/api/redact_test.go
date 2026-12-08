package api

import (
	"net/http"
	"strings"
	"testing"
)

// A request value that breaks the schema must not come back in the 422
// problem: huma echoes it in errors[].value, and for an over-long password
// that is the password.
func TestSchemaErrorsDoNotEchoValues(t *testing.T) {
	password := "p" + strings.Repeat("assword-", 128) // 1025 characters, one over maxLength
	tests := []struct {
		name string
		path string
		body map[string]string
	}{
		{"login", "/api/v1/session", map[string]string{"username": "root", "password": password}},
		{"setup", "/api/v1/setup", map[string]string{"token": "tok", "username": "root", "password": password}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.do(request{method: http.MethodPost, path: tt.path, body: tt.body})
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", w.Code, w.Body)
			}
			if !strings.Contains(w.Body.String(), "password") {
				t.Fatalf("422 body does not name the field: %s", w.Body)
			}
			if strings.Contains(w.Body.String(), password) {
				t.Fatalf("422 body echoes the password: %s", w.Body)
			}
		})
	}
}
