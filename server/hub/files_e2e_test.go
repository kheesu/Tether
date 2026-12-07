package hub_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"connectrpc.com/connect/v2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestFilesThroughHub reads a workspace's files and git state the way the
// web client does, and its bytes the way an <img> does.
func TestFilesThroughHub(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	dir := t.TempDir()
	for name, content := range map[string]string{
		"README.md":  "# hello\n",
		"docs/a.png": "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR",
		"page.html":  "<script>alert(1)</script>",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "first"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	api := th.client("/nodes/" + th.local)
	created, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	workspace := created.Workspace.Name
	fileClient := nodev1connect.NewFileServiceClient(api)
	gitClient := nodev1connect.NewGitServiceClient(api)

	list, err := fileClient.ListDirectory(th.ctx, &nodev1.ListDirectoryRequest{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	if e := list.Entries; len(e) != 4 || e[0].Path != ".git" || !e[0].Ignored || e[1].Path != "docs" || !e[1].Directory {
		t.Errorf("entries %v", e)
	}
	read, err := fileClient.ReadFile(th.ctx, &nodev1.ReadFileRequest{Workspace: workspace, Path: filepath.Join(dir, "README.md")})
	if err != nil {
		t.Fatal(err)
	}
	if read.Text != "# hello\nworld\n" || read.File.Path != "README.md" || read.Binary {
		t.Errorf("ReadFile %v", read)
	}
	if _, err := fileClient.ReadFile(th.ctx, &nodev1.ReadFileRequest{Workspace: workspace, Path: "../outside"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("ReadFile outside the workspace: %v", err)
	}
	status, err := gitClient.GetGitStatus(th.ctx, &nodev1.GetGitStatusRequest{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	if st := status.Status; !st.Repository || st.Branch != "main" || len(st.Files) != 1 || st.Files[0].Path != "README.md" || st.Insertions != 1 {
		t.Errorf("status %v", st)
	}

	t.Run("raw bytes", func(t *testing.T) {
		rawURL := th.url + "/nodes/" + th.local + "/raw?" + url.Values{"workspace": {workspace}, "path": {"docs/a.png"}}.Encode()
		get := func(header http.Header) *http.Response {
			t.Helper()
			req, err := http.NewRequest("GET", rawURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header = header
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode == http.StatusOK && len(body) != 16 {
				t.Errorf("%d bytes", len(body))
			}
			return res
		}
		if res := get(http.Header{}); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("signed out: %d", res.StatusCode)
		}
		for name, header := range map[string]http.Header{
			"bearer": {"Authorization": {"Bearer " + th.token}},
			"cookie": {"Cookie": {"tether_session=" + th.token}},
		} {
			res := get(header)
			if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" ||
				res.Header.Get("Content-Disposition") != "inline; filename*=UTF-8''a.png" ||
				res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("ETag") == "" {
				t.Errorf("%s: %d %v", name, res.StatusCode, res.Header)
			}
		}
	})

	t.Run("media outside workspace", func(t *testing.T) {
		outsideDir := t.TempDir()
		imgPath := filepath.Join(outsideDir, "icon.png")
		txtPath := filepath.Join(outsideDir, "notes.txt")
		png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
		if err := os.WriteFile(imgPath, png, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(txtPath, []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}

		mediaURL := th.url + "/nodes/" + th.local + "/media?" + url.Values{"path": {imgPath}}.Encode()
		unauth, err := http.Get(mediaURL)
		if err != nil {
			t.Fatal(err)
		}
		unauth.Body.Close()
		if unauth.StatusCode != http.StatusUnauthorized {
			t.Errorf("signed out media: %d", unauth.StatusCode)
		}

		req, _ := http.NewRequest("GET", mediaURL, nil)
		req.Header.Set("Authorization", "Bearer "+th.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || !bytes.Equal(got, png) {
			t.Errorf("media png: %d %q %d bytes", res.StatusCode, res.Header.Get("Content-Type"), len(got))
		}

		txtURL := th.url + "/nodes/" + th.local + "/media?" + url.Values{"path": {txtPath}}.Encode()
		txtReq, _ := http.NewRequest("GET", txtURL, nil)
		txtReq.Header.Set("Authorization", "Bearer "+th.token)
		txtRes, err := http.DefaultClient.Do(txtReq)
		if err != nil {
			t.Fatal(err)
		}
		txtRes.Body.Close()
		if txtRes.StatusCode != http.StatusForbidden {
			t.Errorf("media text: %d, want 403", txtRes.StatusCode)
		}
	})

	t.Run("upload workspace file and chat attachment", func(t *testing.T) {
		// 1. Upload into workspace directory through POST /nodes/local/raw.
		uploadURL := th.url + "/nodes/" + th.local + "/raw?" + url.Values{"workspace": {workspace}, "dir": {"docs"}, "name": {"uploaded.txt"}}.Encode()
		req, _ := http.NewRequest("POST", uploadURL, bytes.NewBufferString("uploaded content"))
		req.Header.Set("Authorization", "Bearer "+th.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("workspace upload: %d", res.StatusCode)
		}
		readUp, err := fileClient.ReadFile(th.ctx, &nodev1.ReadFileRequest{Workspace: workspace, Path: "docs/uploaded.txt"})
		if err != nil || readUp.Text != "uploaded content" {
			t.Fatalf("read uploaded: %v, %v", readUp, err)
		}

		// 2. Upload a chat attachment through POST /nodes/local/attachments and fetch it back.
		png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
		attReq, _ := http.NewRequest("POST", th.url+"/nodes/"+th.local+"/attachments?name=shot.png", bytes.NewReader(png))
		attReq.Header.Set("Authorization", "Bearer "+th.token)
		attRes, err := http.DefaultClient.Do(attReq)
		if err != nil {
			t.Fatal(err)
		}
		var uploaded struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			MimeType string `json:"mimeType"`
			Size     int64  `json:"size"`
		}
		json.NewDecoder(attRes.Body).Decode(&uploaded)
		attRes.Body.Close()
		if attRes.StatusCode != http.StatusOK || uploaded.ID == "" || uploaded.MimeType != "image/png" {
			t.Fatalf("attachment upload: %d %+v", attRes.StatusCode, uploaded)
		}

		// Signed-out fetch is rejected; signed-in fetch returns the bytes.
		unauth, err := http.Get(th.url + "/nodes/" + th.local + "/attachments/" + uploaded.ID)
		if err != nil {
			t.Fatal(err)
		}
		unauth.Body.Close()
		if unauth.StatusCode != http.StatusUnauthorized {
			t.Errorf("unauth attachment fetch: %d", unauth.StatusCode)
		}
		getReq, _ := http.NewRequest("GET", th.url+"/nodes/"+th.local+"/attachments/"+uploaded.ID, nil)
		getReq.Header.Set("Authorization", "Bearer "+th.token)
		getRes, err := http.DefaultClient.Do(getReq)
		if err != nil {
			t.Fatal(err)
		}
		gotBytes, _ := io.ReadAll(getRes.Body)
		getRes.Body.Close()
		if getRes.StatusCode != http.StatusOK || !bytes.Equal(gotBytes, png) {
			t.Errorf("attachment fetch: %d %d bytes", getRes.StatusCode, len(gotBytes))
		}

		// 3. Create session with attachment-only message; UserMessage stores attachment metadata.
		sessions := nodev1connect.NewSessionServiceClient(api)
		sess, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
			Workspace:   workspace,
			Agent:       "claude",
			Attachments: []string{uploaded.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		if sess.Session.Title != "shot.png" {
			t.Errorf("attachment-only session title %q", sess.Session.Title)
		}
		waitFor(t, th.events, "turn end", turnEnded(sess.Session.Name))
		view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: sess.Session.Name})
		if err != nil {
			t.Fatal(err)
		}
		if u := view.Items[0].GetUser(); u == nil || len(u.Attachments) != 1 || u.Attachments[0].Id != uploaded.ID {
			t.Errorf("user item %v", view.Items[0])
		}
	})

	t.Run("no branch switch while a session works", func(t *testing.T) {
		sessions := nodev1connect.NewSessionServiceClient(api)
		created, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{Workspace: workspace, Agent: "claude", Text: "please run it"})
		if err != nil {
			t.Fatal(err)
		}
		name := created.Session.Name
		var promptID string
		waitFor(t, th.events, "pending prompt", func(ev *hubv1.Event) bool {
			for _, it := range ev.GetNodeEvent().GetEvent().GetItems().GetUpsert() {
				if it.GetPrompt().GetState() == nodev1.PromptState_PROMPT_STATE_PENDING {
					promptID = it.Id
					return true
				}
			}
			return false
		})
		_, err = gitClient.SwitchBranch(th.ctx, &nodev1.SwitchBranchRequest{Workspace: workspace, Branch: "feature", Create: true})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("switching while the agent works: %v", err)
		}
		// Nor from another workspace in the same work tree.
		docs, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: filepath.Join(dir, "docs")})
		if err != nil {
			t.Fatal(err)
		}
		_, err = gitClient.SwitchBranch(th.ctx, &nodev1.SwitchBranchRequest{Workspace: docs.Workspace.Name, Branch: "feature", Create: true})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("switching another workspace of the work tree while the agent works: %v", err)
		}
		if _, err := sessions.AnswerPrompt(th.ctx, &nodev1.AnswerPromptRequest{Session: name, Item: promptID, Option: "allow"}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, th.events, "turn end", turnEnded(name))
		waitFor(t, th.events, "idle session", sessionIdle(name))
		switched, err := gitClient.SwitchBranch(th.ctx, &nodev1.SwitchBranchRequest{Workspace: workspace, Branch: "feature", Create: true})
		if err != nil || switched.Status.Branch != "feature" {
			t.Errorf("switching once idle: %v, %v", switched, err)
		}
	})
}
