// Package frontend serves the built Svelte workspace from the Go binary.
package frontend

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed dist
var built embed.FS

func Assets() http.Handler {
	files, err := fs.Sub(built, "dist/assets")
	if err != nil {
		panic(err)
	}
	return http.StripPrefix("/workspace-assets/assets/", http.FileServer(http.FS(files)))
}

func Workspace(w http.ResponseWriter, r *http.Request) {
	page, err := built.ReadFile("dist/index.html")
	if err != nil {
		http.Error(w, "Workspace build is unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodHead {
		_, _ = w.Write(page)
	}
}
