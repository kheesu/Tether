package files

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/kheesu/tether/server/internal/ids"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

const maxAttachmentBytes = 50 << 20

var validAttachmentID = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,64}$`)

// Attachments stores files uploaded by clients to attach to chat messages,
// outside workspaces so git status stays clean. Each attachment lives in its
// own directory <dir>/<id>/<name>.
type Attachments struct {
	dir string
}

func NewAttachments(dir string) *Attachments {
	return &Attachments{dir: dir}
}

type uploadedAttachment struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
	Size     int64  `json:"size"`
}

// UploadHandler accepts POST /attachments?name={filename} with the raw file
// bytes as the body and returns the stored attachment's metadata as JSON.
func (a *Attachments) UploadHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := sanitizeAttachmentName(r.URL.Query().Get("name"))
		id := ids.New()
		slot := filepath.Join(a.dir, id)
		if err := os.MkdirAll(slot, 0o700); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		root, err := target.Local{}.OpenRoot(slot)
		if err != nil {
			os.RemoveAll(slot)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer root.Close()

		size, head, err := writeAtomic(root, ".", name, r.Body, maxAttachmentBytes)
		if err != nil {
			root.Close()
			os.RemoveAll(slot)
			writeUploadError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(uploadedAttachment{
			ID:       id,
			Name:     name,
			MimeType: mimeType(name, head),
			Size:     size,
		})
	})
}

// ServeHandler serves GET /attachments/{id}[?download=1].
func (a *Attachments) ServeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		att, err := a.Resolve(id)
		if err != nil {
			rawError(w, err)
			return
		}
		root, err := target.Local{}.OpenRoot(filepath.Join(a.dir, id))
		if err != nil {
			rawError(w, fileError(err))
			return
		}
		defer root.Close()
		f, err := root.Open(att.Name)
		if err != nil {
			rawError(w, fileError(err))
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			rawError(w, fileError(err))
			return
		}
		serveFile(w, r, f, info, att.Name, r.URL.Query().Get("download") == "1", "private, max-age=31536000, immutable")
	})
}

// Save writes raw bytes as a new attachment and returns its stored metadata.
func (a *Attachments) Save(rawName string, data []byte) (driver.Attachment, error) {
	name := sanitizeAttachmentName(rawName)
	id := ids.New()
	slot := filepath.Join(a.dir, id)
	if err := os.MkdirAll(slot, 0o700); err != nil {
		return driver.Attachment{}, fileError(err)
	}
	root, err := target.Local{}.OpenRoot(slot)
	if err != nil {
		os.RemoveAll(slot)
		return driver.Attachment{}, fileError(err)
	}
	size, head, err := writeAtomic(root, ".", name, bytes.NewReader(data), maxAttachmentBytes)
	root.Close()
	if err != nil {
		os.RemoveAll(slot)
		return driver.Attachment{}, err
	}
	return driver.Attachment{
		ID:       id,
		Name:     name,
		MimeType: mimeType(name, head),
		Size:     size,
		Path:     filepath.Join(slot, name),
	}, nil
}

// Resolve returns the stored attachment's metadata and absolute path on disk.
func (a *Attachments) Resolve(id string) (driver.Attachment, error) {
	if !validAttachmentID.MatchString(id) {
		return driver.Attachment{}, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid attachment id: %q"), id)
	}
	slot := filepath.Join(a.dir, id)
	entries, err := os.ReadDir(slot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return driver.Attachment{}, connect.Errorf(connect.CodeNotFound, l10n.T("Attachment not found: %s"), id)
		}
		return driver.Attachment{}, fileError(err)
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".tether-upload-") {
			continue
		}
		name := e.Name()
		abs := filepath.Join(slot, name)
		f, err := os.Open(abs)
		if err != nil {
			return driver.Attachment{}, fileError(err)
		}
		info, statErr := f.Stat()
		head := make([]byte, 512)
		n, _ := f.Read(head)
		f.Close()
		if statErr != nil {
			return driver.Attachment{}, fileError(statErr)
		}
		return driver.Attachment{
			ID:       id,
			Name:     name,
			MimeType: mimeType(name, head[:n]),
			Size:     info.Size(),
			Path:     abs,
		}, nil
	}
	return driver.Attachment{}, connect.Errorf(connect.CodeNotFound, l10n.T("Attachment not found: %s"), id)
}

// Remove deletes the attachment.
func (a *Attachments) Remove(id string) error {
	return os.RemoveAll(filepath.Join(a.dir, id))
}

// Sweep deletes the attachments uploaded before the given time that are not
// among kept: those of messages that were never sent.
func (a *Attachments) Sweep(kept []string, before time.Time) error {
	keep := make(map[string]bool, len(kept))
	for _, id := range kept {
		keep[id] = true
	}
	entries, err := os.ReadDir(a.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return err
		}
		if !keep[e.Name()] && info.ModTime().Before(before) {
			if err := a.Remove(e.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}

func sanitizeAttachmentName(raw string) string {
	// Keep only the final path segment and strip unsafe characters.
	raw = strings.ReplaceAll(raw, "\\", "/")
	if i := strings.LastIndex(raw, "/"); i >= 0 {
		raw = raw[i+1:]
	}
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\x00", ""))
	if raw == "" || raw == "." || raw == ".." || strings.HasPrefix(raw, ".tether-upload-") {
		return "file"
	}
	return raw
}
