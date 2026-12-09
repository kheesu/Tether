package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/store"
	wstarget "github.com/kheesu/tether/server/node/target"
)

func TestScriptManifest(t *testing.T) {
	dir := t.TempDir()

	// Missing file means no scripts.
	got, err := loadScriptManifest(t.Context(), wstarget.Local{}.FS(), filepath.Join(dir, "missing.json"), "repo:", nodev1.ScriptSource_SCRIPT_SOURCE_REPOSITORY)
	if err != nil || len(got) != 0 {
		t.Fatalf("missing manifest = %v, %v; want empty", got, err)
	}

	// Valid manifest.
	validPath := filepath.Join(dir, "valid.json")
	if err := os.WriteFile(validPath, []byte(`{
		"scripts": [
			{"id": "run-py", "name": "运行 Python", "command": "python3 ${file}", "extensions": [".py"]},
			{"id": "go-test", "name": "测试", "command": "go test ./...", "extensions": [".go"], "icon": "test"}
		]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = loadScriptManifest(t.Context(), wstarget.Local{}.FS(), validPath, "repo:", nodev1.ScriptSource_SCRIPT_SOURCE_REPOSITORY)
	if err != nil {
		t.Fatalf("valid manifest: %v", err)
	}
	if len(got) != 2 ||
		got[0].Id != "repo:run-py" || got[0].Icon != nodev1.ScriptIcon_SCRIPT_ICON_UNSPECIFIED ||
		got[0].Source != nodev1.ScriptSource_SCRIPT_SOURCE_REPOSITORY ||
		len(got[0].Extensions) != 1 || got[0].Extensions[0] != ".py" ||
		got[1].Id != "repo:go-test" || got[1].Icon != nodev1.ScriptIcon_SCRIPT_ICON_TEST {
		t.Fatalf("unexpected scripts: %+v", got)
	}

	cases := []struct {
		name, body, wantSub string
	}{
		{"missing id", `{"scripts":[{"name":"x","command":"echo 1"}]}`, "id"},
		{"missing name", `{"scripts":[{"id":"a","command":"echo 1"}]}`, "name"},
		{"missing command", `{"scripts":[{"id":"a","name":"x"}]}`, "command"},
		{"duplicate id", `{"scripts":[{"id":"dup","name":"a","command":"echo 1"},{"id":"dup","name":"b","command":"echo 2"}]}`, "重复"},
		{"not json", `not json at all`, "JSON"},
		{"json array", `[]`, "JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
			if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := loadScriptManifest(t.Context(), wstarget.Local{}.FS(), p, "repo:", nodev1.ScriptSource_SCRIPT_SOURCE_REPOSITORY)
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("code = %v (%v), want InvalidArgument", connect.CodeOf(err), err)
			}
			msg := err.Error()
			if !strings.Contains(msg, filepath.ToSlash(p)) || !strings.Contains(msg, tc.wantSub) {
				t.Errorf("error %q should mention file %q and %q", msg, filepath.ToSlash(p), tc.wantSub)
			}
		})
	}
}

func TestListScriptsMerge(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	nodeScriptsPath := filepath.Join(t.TempDir(), "scripts.json")
	if err := os.WriteFile(nodeScriptsPath, []byte(`{
		"scripts": [{"id": "fmt", "name": "格式化", "command": "gofmt -w ${file}", "extensions": [".go"], "icon": "lint"}]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	w, err := loadWorkspaces(st, func(*nodev1.Event) {}, nodeScriptsPath, wstarget.NewRegistry(nil))
	if err != nil {
		t.Fatal(err)
	}
	wsDir := t.TempDir()
	ws, err := w.create(wsDir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.update(ws.Name, nil, &nodev1.ProjectScripts{Scripts: []*nodev1.ProjectScript{
		{Id: "dev", Name: "开发", Command: "pnpm dev"},
	}}); err != nil {
		t.Fatal(err)
	}

	repoManifestDir := filepath.Join(wsDir, ".tether")
	if err := os.MkdirAll(repoManifestDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoManifestDir, "scripts.json"), []byte(`{
		"scripts": [{"id": "py", "name": "运行 Python", "command": "python3 ${file}", "extensions": [".py"]}]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	list, err := w.listScripts(t.Context(), ws.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("len = %d (%v), want 3", len(list), list)
	}
	want := []struct {
		id     string
		source nodev1.ScriptSource
	}{
		{"dev", nodev1.ScriptSource_SCRIPT_SOURCE_UNSPECIFIED},
		{"repo:py", nodev1.ScriptSource_SCRIPT_SOURCE_REPOSITORY},
		{"node:fmt", nodev1.ScriptSource_SCRIPT_SOURCE_NODE},
	}
	for i, exp := range want {
		if list[i].Id != exp.id || list[i].Source != exp.source {
			t.Errorf("list[%d] = (%q, %v), want (%q, %v)", i, list[i].Id, list[i].Source, exp.id, exp.source)
		}
		sc, err := w.script(t.Context(), ws.Name, exp.id)
		if err != nil || sc.Id != exp.id {
			t.Errorf("script(%q) = %v, %v", exp.id, sc, err)
		}
	}
}
