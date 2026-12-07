package files

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
)

func TestReadExternal(t *testing.T) {
	home := workspace(t, map[string]string{
		".gemini/antigravity-cli/brain/b1/plan.md": "# Plan\n",
		".claude/plans/p.md":                       "steps",
		".claude/.credentials.json":                `{"token":"x"}`,
		".codex/auth.json":                         `{"key":"x"}`,
		".ssh/config":                              "Host *",
		".agents/notes/server.key":                 "-----BEGIN",
		".agents/notes/.env.local":                 "SECRET=1",
		".agents/big.log":                          strings.Repeat("a", maxText+1),
		".agents/pic.png":                          "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR",
		"private/diary.txt":                        "not for agents",
	})
	ws := workspace(t, map[string]string{"src/a.go": "package a\n"})
	roots := []string{
		filepath.Join(home, ".gemini"), filepath.Join(home, ".claude"), filepath.Join(home, ".codex"),
		filepath.Join(home, ".agents"), filepath.Join(home, "missing"), ws,
	}
	link := func(name, target string) string {
		t.Helper()
		p := filepath.Join(home, ".agents", name)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	toDiary := link("diary.md", filepath.Join(home, "private/diary.txt"))
	toSSH := link("cfg.md", filepath.Join(home, ".ssh/config"))
	toPlan := link("plan.md", filepath.Join(home, ".claude/plans/p.md"))

	for _, tc := range []struct {
		name, path, text string
		code             connect.Code
		binary, symlink  bool
	}{
		{name: "home relative", path: "~/.gemini/antigravity-cli/brain/b1/plan.md", text: "# Plan\n"},
		{name: "absolute", path: filepath.Join(home, ".claude/plans/p.md"), text: "steps"},
		{name: "workspace", path: filepath.Join(ws, "src/a.go"), text: "package a\n"},
		{name: "unclean", path: filepath.Join(home, ".claude/plans/../plans/p.md"), text: "steps"},
		{name: "symlink inside", path: toPlan, text: "steps", symlink: true},
		{name: "binary", path: filepath.Join(home, ".agents/pic.png"), binary: true},
		{name: "relative", path: "plans/p.md", code: connect.CodeInvalidArgument},
		{name: "missing", path: "~/.claude/nope.md", code: connect.CodeNotFound},
		{name: "directory", path: "~/.claude/plans", code: connect.CodeFailedPrecondition},
		{name: "too long", path: "~/.agents/big.log", code: connect.CodeFailedPrecondition},
		{name: "outside roots", path: "~/private/diary.txt", code: connect.CodePermissionDenied},
		{name: "escape by dots", path: "~/.claude/../private/diary.txt", code: connect.CodePermissionDenied},
		{name: "symlink out of roots", path: toDiary, code: connect.CodePermissionDenied},
		{name: "symlink to ssh", path: toSSH, code: connect.CodePermissionDenied},
		{name: "ssh", path: "~/.ssh/config", code: connect.CodePermissionDenied},
		{name: "claude credentials", path: "~/.claude/.credentials.json", code: connect.CodePermissionDenied},
		{name: "codex auth", path: "~/.codex/auth.json", code: connect.CodePermissionDenied},
		{name: "key", path: "~/.agents/notes/server.key", code: connect.CodePermissionDenied},
		{name: "env", path: "~/.agents/notes/.env.local", code: connect.CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ReadExternal(home, tc.path, roots)
			if tc.code != 0 {
				if connect.CodeOf(err) != tc.code {
					t.Fatalf("err = %v, want code %v", err, tc.code)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != tc.text || res.Binary != tc.binary || res.File.Symlink != tc.symlink {
				t.Errorf("got text %q binary %v symlink %v", res.Text, res.Binary, res.File.Symlink)
			}
			if !filepath.IsAbs(res.File.Path) || strings.Contains(res.File.Path, "~") {
				t.Errorf("path = %q, want it absolute", res.File.Path)
			}
			wantSHA := SHA256([]byte(tc.text))
			if tc.binary {
				wantSHA = ""
			}
			if res.Sha256 != wantSHA {
				t.Errorf("sha256 = %q, want %q", res.Sha256, wantSHA)
			}
		})
	}
}

func TestSecret(t *testing.T) {
	for path, want := range map[string]bool{
		"/home/u/.ssh/id_ed25519":          true,
		"/etc/shadow":                      true,
		"/srv/app/.env":                    true,
		"/srv/app/.envrc":                  true,
		"/srv/app/tls/cert.PEM":            true,
		"/home/u/backup/id_rsa.old":        true,
		"/home/u/.aws/config":              true,
		"/home/u/.gemini/oauth_creds.json": true,
		"/home/u/.claude/plans/env.md":     false,
		"/tmp/report.md":                   false,
		"/home/u/.ssh-notes.md":            false,
		"/home/u/keys/readme.md":           false,
		// A case-insensitive filesystem, as macOS's and Windows' are, opens
		// these as .env, .aws and auth.json.
		"/Users/u/app/.ENV":           true,
		"/Users/u/.AWS/config":        true,
		"C:/Users/u/.codex/Auth.json": true,
	} {
		if got := secret(path); got != want {
			t.Errorf("secret(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestWriteExternal(t *testing.T) {
	home := workspace(t, map[string]string{
		".claude/CLAUDE.md": "v1\n",
		"private/diary.txt": "nope",
	})
	roots := WritableAgentDirs(home)
	if err := os.Symlink(filepath.Join(home, "private"), filepath.Join(home, ".claude", "escape")); err != nil {
		t.Fatal(err)
	}

	// Create new file when root directory does not exist yet (creates parent dirs).
	created, err := WriteExternal(home, "~/.config/opencode/AGENTS.md", "# OpenCode\n", "", roots)
	if err != nil {
		t.Fatalf("create in missing root: %v", err)
	}
	if created.Sha256 != SHA256([]byte("# OpenCode\n")) {
		t.Fatalf("sha256 = %q", created.Sha256)
	}

	// Empty expected_sha256 rejects existing file.
	if _, err := WriteExternal(home, "~/.claude/CLAUDE.md", "overwrite", "", roots); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("empty sha on existing: err = %v, want FailedPrecondition", err)
	}

	// Wrong expected_sha256 rejects update.
	if _, err := WriteExternal(home, "~/.claude/CLAUDE.md", "v2\n", "deadbeef", roots); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("wrong sha: err = %v, want FailedPrecondition", err)
	}

	// Non-empty expected_sha256 rejects missing file (without creating missing root).
	if _, err := WriteExternal(home, "~/.codex/AGENTS.md", "v1\n", "deadbeef", roots); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("non-empty sha on missing: err = %v, want FailedPrecondition", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatalf("missing root ~/.codex was created on failed precondition")
	}

	// Valid update with expected_sha256 from ReadExternal.
	readRes, err := ReadExternal(home, "~/.claude/CLAUDE.md", AgentDirs(home))
	if err != nil {
		t.Fatal(err)
	}
	updated, err := WriteExternal(home, "~/.claude/CLAUDE.md", "v2\n", readRes.Sha256, roots)
	if err != nil {
		t.Fatalf("update with valid sha: %v", err)
	}
	if updated.Sha256 != SHA256([]byte("v2\n")) {
		t.Fatalf("updated sha = %q", updated.Sha256)
	}

	// Directory restrictions, credentials, relative paths and symlink escapes.
	for _, tc := range []struct {
		name string
		path string
		code connect.Code
	}{
		{name: "relative", path: ".claude/CLAUDE.md", code: connect.CodeInvalidArgument},
		{name: "outside agent dirs", path: "~/private/new.md", code: connect.CodePermissionDenied},
		{name: "tmp not writable", path: "/tmp/tether-test-note.md", code: connect.CodePermissionDenied},
		{name: "escape by dots", path: "~/.claude/../private/new.md", code: connect.CodePermissionDenied},
		{name: "symlink escape", path: "~/.claude/escape/new.md", code: connect.CodePermissionDenied},
		{name: "ssh dir", path: "~/.ssh/config", code: connect.CodePermissionDenied},
		{name: "claude credentials", path: "~/.claude/.credentials.json", code: connect.CodePermissionDenied},
		{name: "codex auth", path: "~/.codex/auth.json", code: connect.CodePermissionDenied},
		{name: "env file", path: "~/.agents/.env.local", code: connect.CodePermissionDenied},
		{name: "key file", path: "~/.agents/server.key", code: connect.CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := WriteExternal(home, tc.path, "x", "", roots); connect.CodeOf(err) != tc.code {
				t.Fatalf("WriteExternal(%q): err = %v, want %v", tc.path, err, tc.code)
			}
		})
	}
}
