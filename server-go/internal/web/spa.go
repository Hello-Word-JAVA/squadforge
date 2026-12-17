package web

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"
)

//go:embed all:dist
var embeddedDist embed.FS

// NewSPAHandler serves the embedded React 18 production build (`dist/`) and falls back to `index.html`
// for SPA client-side routes (e.g. `/login`, `/register`, `/workspaces/...`), while returning 404 for unknown `/api/*` paths.
func NewSPAHandler() http.Handler {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upath := r.URL.Path
		if strings.HasPrefix(upath, "/api/") || strings.HasPrefix(upath, "/ws") || strings.HasPrefix(upath, "/s3/") {
			http.NotFound(w, r)
			return
		}
		cleaned := strings.TrimPrefix(path.Clean("/"+upath), "/")
		if cleaned == "" {
			cleaned = "index.html"
		}
		if f, err := sub.Open(cleaned); err == nil {
			stat, stErr := f.Stat()
			_ = f.Close()
			if stErr == nil && !stat.IsDir() {
				if strings.HasPrefix(cleaned, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		// If requesting a static asset extension that does not exist, return 404 instead of HTML
		if ext := filepath.Ext(cleaned); ext != "" && ext != ".html" {
			if mime.TypeByExtension(ext) != "" {
				http.NotFound(w, r)
				return
			}
		}

		indexBytes, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	})
}
