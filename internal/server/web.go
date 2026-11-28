package server

import (
	"embed"
	"io"
	"io/fs"
	"net/http"
)

// dist holds the dashboard built from web/. A checkout that has not built it
// holds only a placeholder, so that the Go code builds and tests without Node.
//
//go:embed all:dist
var dist embed.FS

// dashboard serves the built files.
func dashboard() http.Handler {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the directory is embedded
	}
	return dashboardFrom(files)
}

func dashboardFrom(files fs.FS) http.Handler {
	if _, err := fs.Stat(files, "index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, "The AgentPulse dashboard was not built. Run `make build` and restart.\n")
		})
	}
	return http.FileServerFS(files)
}
