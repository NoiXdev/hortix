package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	indexBody = `<!doctype html><html><body><div id="root"></div></body></html>`
	assetBody = "console.log('app')"
)

// testFS stands in for a real build. The tests use their own fixture rather
// than the committed placeholder under dist/, which `make build` briefly
// replaces with the real build.
func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":        &fstest.MapFile{Data: []byte(indexBody)},
		"assets/app-abc.js": &fstest.MapFile{Data: []byte(assetBody)},
	}
}

func TestSPAHandler(t *testing.T) {
	tests := []struct {
		name, method, path string
		wantStatus         int
		wantBody           string // substring of the body; "" skips the check
		wantType           string // prefix of Content-Type; "" skips the check
		wantCache          string // exact Cache-Control; "" skips the check
	}{
		{"root serves the index", http.MethodGet, "/", 200, indexBody, "text/html", "no-cache"},
		{"app route falls back to the index", http.MethodGet, "/agents/x", 200, indexBody, "text/html", "no-cache"},
		{"HEAD of an app route", http.MethodHead, "/agents/x", 200, "", "text/html", "no-cache"},
		{"hashed asset", http.MethodGet, "/assets/app-abc.js", 200, assetBody, "text/javascript", "public, max-age=31536000, immutable"},
		{"missing asset", http.MethodGet, "/assets/missing.js", 404, "", "", ""},
		{"missing file with an extension", http.MethodGet, "/favicon-missing.png", 404, "", "", ""},
		{"bare api", http.MethodGet, "/api", 404, "", "", ""},
		{"api with trailing slash", http.MethodGet, "/api/", 404, "", "", ""},
		{"unknown api route", http.MethodGet, "/api/v1/nope", 404, "", "", ""},
		{"POST is refused", http.MethodPost, "/", 405, "", "", ""},
		{"assets directory is not listed", http.MethodGet, "/assets/", 404, "", "", ""},
	}
	h := HandlerFS(testFS())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))

			if rec.Code != tt.wantStatus {
				t.Fatalf("%s %s: status %d, want %d", tt.method, tt.path, rec.Code, tt.wantStatus)
			}
			body := rec.Body.String()
			if tt.wantBody != "" && !strings.Contains(body, tt.wantBody) {
				t.Errorf("body %q does not contain %q", body, tt.wantBody)
			}
			if tt.wantStatus != http.StatusOK {
				if strings.Contains(body, `<div id="root">`) || strings.Contains(body, "app-abc.js") {
					t.Errorf("%d body leaks the index or a listing: %q", rec.Code, body)
				}
				return
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, tt.wantType) {
				t.Errorf("Content-Type %q, want prefix %q", got, tt.wantType)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("Cache-Control %q, want %q", got, tt.wantCache)
			}
			for k, want := range map[string]string{
				"Content-Security-Policy": csp,
				"X-Content-Type-Options":  "nosniff",
				"Referrer-Policy":         "same-origin",
			} {
				if got := rec.Header().Get(k); got != want {
					t.Errorf("%s %q, want %q", k, got, want)
				}
			}
		})
	}
}

func TestSPAHandlerMethodNotAllowedNamesAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	HandlerFS(testFS()).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/agents", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("status %d, Allow %q; want 405, \"GET, HEAD\"", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestSPAHandlerCSPIsTheGlobalPolicy(t *testing.T) {
	want := "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; " +
		"frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
	if csp != want {
		t.Fatalf("csp = %q, want %q", csp, want)
	}
}

// TestSPAHandlerEmbedded checks that the embedded tree (the committed
// placeholder, or the real build inside `make build`) is wired up.
func TestSPAHandlerEmbedded(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<div id="root">`) {
		t.Fatalf("GET /: status %d, body %q", rec.Code, rec.Body.String())
	}
}
