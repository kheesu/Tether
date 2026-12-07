// Package webui serves the built web client. Release builds embed it with
// the embedweb build tag; development builds point the browser at Vite.
package webui

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// dist is the built web client, or nil when it is not embedded.
var dist fs.FS

// Handler serves the web client's files and answers every other path with
// index.html, so client-side routes load the app.
func Handler() http.Handler {
	if dist == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte(l10n.T("This hub has no embedded web interface: for development run `pnpm --filter @trizano/web dev`, or build with -tags embedweb.\n")))
		})
	}
	files := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if _, err := fs.Stat(dist, path); path == "" || err != nil {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, dist, "index.html")
			return
		}
		if strings.HasPrefix(path, "assets/") {
			w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}
