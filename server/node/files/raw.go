package files

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

// Workspaces finds where a workspace's files are by its name: its target
// and its directory there.
type Workspaces interface {
	Place(name string) (target.Target, string, error)
}

// inline are the types shown in the browser rather than downloaded.
var inline = []string{"image/", "video/", "audio/", "application/pdf", "text/plain"}

// mediaAllowed restricts GET /media (outside-workspace preview) strictly to safe media types.
var mediaAllowed = []string{"image/", "video/", "audio/", "application/pdf"}

// Raw serves a workspace file's bytes at
// ?workspace={workspace}&path={path}[&download=1]. Files are served from the
// app's own origin, so only media and plain text are shown inline, and even
// those in a sandbox.
func Raw(ws Workspaces) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		t, dir, err := ws.Place(q.Get("workspace"))
		if err != nil {
			rawError(w, err)
			return
		}
		root, rel, err := openRoot(target.WithContext(r.Context(), t), dir, q.Get("path"))
		if err != nil {
			rawError(w, err)
			return
		}
		defer root.Close()
		f, err := open(root, rel)
		if err != nil {
			rawError(w, err)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			rawError(w, fileError(err))
			return
		}
		if info.IsDir() {
			http.Error(w, rel+l10n.T(" is a directory"), http.StatusBadRequest)
			return
		}
		serveFile(w, r, f, info, filepath.Base(rel), q.Get("download") == "1", "private, no-cache")
	})
}

// Media serves an absolute media file on the node at
// ?path={absPath}[&download=1] so clients can preview images/videos/PDFs
// referenced by agents outside the active workspace (e.g. ~/.gemini/... or /tmp/...).
// Only regular files with a media MIME type (image/*, video/*, audio/*, application/pdf)
// are served; arbitrary text or secret files are rejected with 403.
func Media() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		rawPath := strings.TrimSpace(q.Get("path"))
		if rawPath == "" {
			http.Error(w, l10n.T("The path parameter is missing"), http.StatusBadRequest)
			return
		}
		if strings.HasPrefix(rawPath, "~/") || rawPath == "~" {
			home, err := os.UserHomeDir()
			if err != nil {
				http.Error(w, l10n.T("Can't resolve the home directory"), http.StatusBadRequest)
				return
			}
			rawPath = filepath.Join(home, strings.TrimPrefix(rawPath, "~"))
		}
		cleaned := filepath.Clean(filepath.FromSlash(rawPath))
		if !filepath.IsAbs(cleaned) {
			http.Error(w, l10n.T("path must be absolute"), http.StatusBadRequest)
			return
		}
		info, err := os.Stat(cleaned)
		if err != nil {
			rawError(w, fileError(err))
			return
		}
		if !info.Mode().IsRegular() {
			http.Error(w, l10n.T("Only regular files can be previewed"), http.StatusBadRequest)
			return
		}
		f, err := os.Open(cleaned)
		if err != nil {
			rawError(w, fileError(err))
			return
		}
		defer f.Close()

		name := filepath.Base(cleaned)
		head := make([]byte, 512)
		n, _ := f.ReadAt(head, 0)
		ctype := mimeType(name, head[:n])
		if !slices.ContainsFunc(mediaAllowed, func(prefix string) bool { return strings.HasPrefix(ctype, prefix) }) {
			http.Error(w, l10n.T("Only images or media files can be previewed"), http.StatusForbidden)
			return
		}
		serveFile(w, r, f, info, name, q.Get("download") == "1", "private, no-cache")
	})
}

// serveFile writes a regular file's bytes with headers safe to serve from the
// app's own origin: only media and plain text inline, and inside a sandbox.
func serveFile(w http.ResponseWriter, r *http.Request, f target.File, info fs.FileInfo, name string, download bool, cacheControl string) {
	head := make([]byte, 512)
	n, _ := f.ReadAt(head, 0)
	ctype := mimeType(name, head[:n])
	disposition := "attachment"
	if !download && slices.ContainsFunc(inline, func(prefix string) bool { return strings.HasPrefix(ctype, prefix) }) {
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", disposition+"; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(name), "+", "%20"))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", cacheControl)
	h.Set("ETag", fmt.Sprintf(`W/"%d-%d"`, info.Size(), info.ModTime().UnixNano()))
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// rawError answers with the HTTP status of a Connect error.
func rawError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if connect.CodeOf(err) == connect.CodeNotFound {
		status = http.StatusNotFound
	}
	http.Error(w, err.Error(), status)
}
