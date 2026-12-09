// Package web serves the hub's single-page app from the binary.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// dist is the built SPA. The committed dist/index.html is a placeholder;
// `make build` and the Docker image put the real build there first.
//
//go:embed all:dist
var dist embed.FS

// csp is the Content-Security-Policy of every SPA response: the app loads
// nothing from other origins.
const csp = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; " +
	"frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

// Cache policies: the index names the current hashed assets, so it is always
// revalidated; a hashed asset never changes under its name.
const (
	cacheIndex  = "no-cache"
	cacheAssets = "public, max-age=31536000, immutable"
)

// Handler serves the embedded build. The API mounts it as its router's
// NotFound handler, so it only sees requests no API route matched.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic("web: embedded dist: " + err.Error()) // "dist" is a valid constant path
	}
	return HandlerFS(sub)
}

// HandlerFS serves the SPA from fsys, rooted at the serving root. Requests
// are handled in this order:
//  1. "/api" and anything under "/api/" 404, so a wrong API path never looks
//     like a page.
//  2. Methods other than GET and HEAD get 405.
//  3. "/" serves index.html.
//  4. A path naming a file serves that file; a directory 404s instead of
//     being listed.
//  5. A missing path under "/assets/" or with a file extension 404s, so a
//     stale hashed chunk is a real 404, not HTML parsed as JavaScript.
//  6. Any other path is a client-side route and serves index.html, except
//     that a path with a ".." segment gets 400 from http.ServeFileFS.
func HandlerFS(fsys fs.FS) http.Handler {
	files := http.FS(fsys)
	fileServer := http.FileServer(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if isAPI(p) {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if p == "/" {
			serveIndex(w, r, fsys)
			return
		}
		if f, err := files.Open(p); err == nil {
			info, statErr := f.Stat()
			_ = f.Close()
			if statErr != nil || info.IsDir() {
				http.NotFound(w, r)
				return
			}
			if strings.HasPrefix(p, "/assets/") {
				h.Set("Cache-Control", cacheAssets)
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(p, "/assets/") || hasExtension(p) {
			http.NotFound(w, r)
			return
		}
		serveIndex(w, r, fsys)
	})
}

// isAPI reports whether p is "/api" or under "/api/", before or after
// cleaning.
func isAPI(p string) bool {
	for _, c := range []string{p, path.Clean(p)} {
		if c == "/api" || strings.HasPrefix(c, "/api/") {
			return true
		}
	}
	return false
}

// serveIndex answers with index.html, the entry point of every app route.
func serveIndex(w http.ResponseWriter, r *http.Request, fsys fs.FS) {
	w.Header().Set("Cache-Control", cacheIndex)
	http.ServeFileFS(w, r, fsys, "index.html")
}

// hasExtension reports whether the last path segment contains a dot, as a
// file name does and an app route does not.
func hasExtension(p string) bool {
	return strings.Contains(p[strings.LastIndexByte(p, '/')+1:], ".")
}
