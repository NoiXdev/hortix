package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestSPAMount checks the router hands every path it does not know to the
// embedded SPA, while API routes keep answering and unknown API paths 404.
func TestSPAMount(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		name, method, path string
		wantStatus         int
		wantSPA            bool
	}{
		{"root", http.MethodGet, "/", http.StatusOK, true},
		{"app route", http.MethodGet, "/agents/x", http.StatusOK, true},
		{"api route", http.MethodGet, "/api/v1/status", http.StatusOK, false},
		{"openapi document", http.MethodGet, "/api/openapi.json", http.StatusOK, false},
		{"unknown api route", http.MethodGet, "/api/v1/nope", http.StatusNotFound, false},
		{"bare api", http.MethodGet, "/api", http.StatusNotFound, false},
		{"POST to an app route", http.MethodPost, "/agents", http.StatusMethodNotAllowed, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: tt.method, path: tt.path})
			if w.Code != tt.wantStatus {
				t.Fatalf("%s %s: status %d, want %d; body %q", tt.method, tt.path, w.Code, tt.wantStatus, w.Body.String())
			}
			if isSPA := strings.Contains(w.Body.String(), `<div id="root">`); isSPA != tt.wantSPA {
				t.Errorf("%s %s: SPA body %v, want %v", tt.method, tt.path, isSPA, tt.wantSPA)
			}
		})
	}
}

// TestOpenAPIJSONMatchesServedDocument pins that `hortix openapi` prints the
// document the hub serves, and that building it needs no collaborators.
func TestOpenAPIJSONMatchesServedDocument(t *testing.T) {
	f := newFixture(t)
	w := f.do(request{method: http.MethodGet, path: "/api/openapi.json"})
	if w.Code != http.StatusOK {
		t.Fatalf("openapi.json: %d", w.Code)
	}
	got, err := OpenAPIJSON(f.srv.d.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical(t, got), canonical(t, w.Body.Bytes())) {
		t.Fatalf("OpenAPIJSON differs from the served document")
	}
}

func canonical(t *testing.T, b []byte) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
