// Package web is the browser app: a React program built into dist and embedded
// here, so the whole service stays one binary.
package web

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// App serves the built program.
type App struct{ files fs.FS }

// New returns the App.
func New() *App {
	sub, _ := fs.Sub(dist, "dist")
	return &App{files: sub}
}

// Built reports whether the program was built into this binary.
func (a *App) Built() bool {
	_, err := fs.Stat(a.files, "index.html")
	return err == nil
}

// Build names this build of the program, so an open page can tell that a newer
// one is being served.
func (a *App) Build() string {
	b, err := fs.ReadFile(a.files, "index.html")
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))[:12]
}

// Mount serves the app on every path nothing else claims, so a page can be
// opened by its address.
func (a *App) Mount(mux *http.ServeMux) { mux.Handle("/", a) }

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if st, err := fs.Stat(a.files, name); err != nil || st.IsDir() {
		// A missing file is a 404, not the app: answering a script request with
		// a page is how a stale tab breaks in a way nobody can read.
		if name != "" && (path.Ext(name) != "" || strings.HasPrefix(name, "api/") || strings.HasPrefix(name, ".well-known/")) {
			http.NotFound(w, r)
			return
		}
		if !a.Built() {
			http.Error(w, "The app is not built into this binary. Run: cd web && npm ci && npm run build", http.StatusServiceUnavailable)
			return
		}
		name = "index.html"
	}
	h := w.Header()
	if strings.HasPrefix(name, "assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	if name == "index.html" {
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'")
	}
	http.ServeFileFS(w, r, a.files, name)
}
