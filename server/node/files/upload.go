package files

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kheesu/tether/server/internal/ids"
	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

const maxUploadBytes = 100 << 20

var errTooLarge = errors.New(l10n.T("File too large"))

type uploadResult struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType"`
}

// Upload writes a file into a workspace directory at
// POST /raw?workspace={workspace}&dir={dir}&name={name}. Writing stays inside
// the workspace's os.Root and replaces the target atomically.
func Upload(ws Workspaces, onUpload func(ctx context.Context, wsDir string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		t, wsDir, err := ws.Place(q.Get("workspace"))
		if err != nil {
			rawError(w, err)
			return
		}
		ctx := target.WithContext(r.Context(), t)
		name, err := validFilename(q.Get("name"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		root, relDir, err := openRoot(ctx, wsDir, q.Get("dir"))
		if err != nil {
			rawError(w, err)
			return
		}
		defer root.Close()
		info, err := root.Stat(relDir)
		if err != nil {
			rawError(w, fileError(err))
			return
		}
		if !info.IsDir() {
			http.Error(w, slash(relDir)+l10n.T(" isn't a directory"), http.StatusBadRequest)
			return
		}

		target := filepath.Join(relDir, name)
		size, head, err := writeAtomic(root, relDir, target, r.Body, maxUploadBytes)
		if err != nil {
			writeUploadError(w, err)
			return
		}
		if onUpload != nil {
			onUpload(ctx, wsDir)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(uploadResult{
			Path:     slash(target),
			Size:     size,
			MimeType: mimeType(name, head),
		})
	})
}

func validFilename(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", errors.New(l10n.T("Invalid file name"))
	}
	return name, nil
}

// writeAtomic streams r into a temporary file in relDir inside root and
// renames it to target. It returns the written size and up to 512 leading bytes.
func writeAtomic(root target.Root, relDir, target string, r io.Reader, limit int64) (int64, []byte, error) {
	tmp := filepath.Join(relDir, ".tether-upload-"+ids.New())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, nil, fileError(err)
	}
	keep := false
	defer func() {
		if !keep {
			f.Close()
			root.Remove(tmp)
		}
	}()

	var head [512]byte
	headLen := 0
	buf := make([]byte, 32<<10)
	var written int64
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			if written+int64(n) > limit {
				return 0, nil, errTooLarge
			}
			if headLen < len(head) {
				headLen += copy(head[headLen:], buf[:n])
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return 0, nil, fileError(err)
			}
			written += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return 0, nil, readErr
		}
	}
	if err := f.Close(); err != nil {
		return 0, nil, fileError(err)
	}
	if err := root.Rename(tmp, target); err != nil {
		return 0, nil, fileError(err)
	}
	keep = true
	return written, head[:headLen], nil
}

func writeUploadError(w http.ResponseWriter, err error) {
	if errors.Is(err, errTooLarge) {
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	rawError(w, err)
}
