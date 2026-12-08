package files

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
)

func TestUploadWorkspaceFile(t *testing.T) {
	dir := workspace(t, map[string]string{
		"sub/existing.txt": "old",
	})
	var invalidated []string
	srv := httptest.NewServer(Upload(workspaces{"workspaces/w": dir}, func(_ context.Context, wsDir string) {
		invalidated = append(invalidated, wsDir)
	}))
	defer srv.Close()

	post := func(q url.Values, body string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest("POST", srv.URL+"?"+q.Encode(), strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res, string(raw)
	}

	res, raw := post(url.Values{"workspace": {"workspaces/w"}, "dir": {"sub"}, "name": {"pic.png"}}, "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("upload: %d %s", res.StatusCode, raw)
	}
	var got uploadResult
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got.Path != "sub/pic.png" || got.Size != 16 || got.MimeType != "image/png" {
		t.Errorf("result %+v", got)
	}
	if len(invalidated) != 1 || invalidated[0] != dir {
		t.Errorf("invalidated %v", invalidated)
	}
	disk, err := os.ReadFile(filepath.Join(dir, "sub", "pic.png"))
	if err != nil || len(disk) != 16 {
		t.Errorf("on disk: %d bytes, %v", len(disk), err)
	}

	for _, tc := range []struct {
		name   string
		query  url.Values
		status int
	}{
		{"bad name slash", url.Values{"workspace": {"workspaces/w"}, "name": {"a/b.txt"}}, http.StatusBadRequest},
		{"bad name dotdot", url.Values{"workspace": {"workspaces/w"}, "name": {".."}}, http.StatusBadRequest},
		{"bad dir escape", url.Values{"workspace": {"workspaces/w"}, "dir": {"../out"}, "name": {"a.txt"}}, http.StatusBadRequest},
		{"dir is file", url.Values{"workspace": {"workspaces/w"}, "dir": {"sub/existing.txt"}, "name": {"a.txt"}}, http.StatusBadRequest},
		{"missing workspace", url.Values{"workspace": {"workspaces/none"}, "name": {"a.txt"}}, http.StatusNotFound},
	} {
		if res, _ := post(tc.query, "x"); res.StatusCode != tc.status {
			t.Errorf("%s: %d, want %d", tc.name, res.StatusCode, tc.status)
		}
	}
}

func TestAttachmentsUploadResolveServe(t *testing.T) {
	store := NewAttachments(filepath.Join(t.TempDir(), "attachments"))
	mux := http.NewServeMux()
	mux.Handle("POST /attachments", store.UploadHandler())
	mux.Handle("GET /attachments/{id}", store.ServeHandler())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	res, err := http.Post(srv.URL+"/attachments?name="+url.QueryEscape("dir/screen shot.png"), "application/octet-stream", bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("upload: %d", res.StatusCode)
	}
	var uploaded uploadedAttachment
	if err := json.NewDecoder(res.Body).Decode(&uploaded); err != nil {
		t.Fatal(err)
	}
	if uploaded.ID == "" || uploaded.Name != "screen shot.png" || uploaded.MimeType != "image/png" || uploaded.Size != int64(len(png)) {
		t.Fatalf("uploaded %+v", uploaded)
	}

	att, err := store.Resolve(uploaded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if att.Name != "screen shot.png" || att.MimeType != "image/png" || att.Size != int64(len(png)) || !filepath.IsAbs(att.Path) {
		t.Errorf("resolved %+v", att)
	}

	getRes, err := http.Get(srv.URL + "/attachments/" + uploaded.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer getRes.Body.Close()
	body, _ := io.ReadAll(getRes.Body)
	if getRes.StatusCode != http.StatusOK || !bytes.Equal(body, png) ||
		getRes.Header.Get("Content-Type") != "image/png" ||
		getRes.Header.Get("Content-Disposition") != "inline; filename*=UTF-8''screen%20shot.png" ||
		!strings.Contains(getRes.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("serve: %d %v", getRes.StatusCode, getRes.Header)
	}

	if _, err := store.Resolve("../bad"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad id: %v", err)
	}
	if _, err := store.Resolve("missing12345"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("missing id: %v", err)
	}
}

// TestAttachmentsSweep removes the uploads no session has, once they are
// old enough that their message is not being written any more.
func TestAttachmentsSweep(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "attachments")
	store := NewAttachments(dir)
	if err := store.Sweep(nil, time.Now()); err != nil {
		t.Fatalf("with no upload yet: %v", err)
	}
	old := time.Now().Add(-48 * time.Hour)
	for id, at := range map[string]time.Time{"sent-0001": old, "unsent-001": old, "draft-0001": time.Now()} {
		slot := filepath.Join(dir, id)
		if err := cmp.Or(os.MkdirAll(slot, 0o700), os.WriteFile(filepath.Join(slot, "a.png"), []byte("png"), 0o600), os.Chtimes(slot, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Sweep([]string{"sent-0001"}, time.Now().Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if !slices.Equal(left, []string{"draft-0001", "sent-0001"}) {
		t.Errorf("left %v", left)
	}
}
