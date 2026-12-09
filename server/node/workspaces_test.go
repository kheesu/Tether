package node

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/store"
	wstarget "github.com/kheesu/tether/server/node/target"
)

// A workspace is at its real path: a link to it names the same workspace.
func TestWorkspaceRealPath(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w, err := loadWorkspaces(st, func(*nodev1.Event) {}, filepath.Join(t.TempDir(), "scripts.json"), wstarget.NewRegistry(nil))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	ws, err := w.create(link, "", "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := w.create(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Path != dir || again.Name != ws.Name {
		t.Errorf("created %v, then %v", ws, again)
	}
}

func TestUpdateWorkspace(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var events []*nodev1.Event
	w, err := loadWorkspaces(st, func(ev *nodev1.Event) { events = append(events, ev) }, filepath.Join(t.TempDir(), "scripts.json"), wstarget.NewRegistry(nil))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := w.create(t.TempDir(), "", "")
	if err != nil {
		t.Fatal(err)
	}

	title := "网站"
	scripts := &nodev1.ProjectScripts{Scripts: []*nodev1.ProjectScript{
		{Name: "开发", Command: "npm run dev"},
		{Id: "kept", Name: "测试", Command: "npm test", Icon: nodev1.ScriptIcon_SCRIPT_ICON_TEST},
	}}
	updated, err := w.update(ws.Name, &title, scripts)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "网站" || len(updated.Scripts) != 2 || updated.Scripts[0].Id == "" || updated.Scripts[1].Id != "kept" {
		t.Errorf("updated %v", updated)
	}
	if got := events[len(events)-1].GetWorkspace().GetWorkspace(); got != updated {
		t.Errorf("published %v", got)
	}
	if sc, err := w.script(t.Context(), ws.Name, "kept"); err != nil || sc.Command != "npm test" {
		t.Errorf("script %v, %v", sc, err)
	}
	if _, err := w.script(t.Context(), ws.Name, "gone"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("missing script: %v", err)
	}

	// Without scripts the scripts stay; an empty title is the folder's name.
	empty := ""
	if updated, err = w.update(ws.Name, &empty, nil); err != nil {
		t.Fatal(err)
	}
	if updated.Title != filepath.Base(ws.Path) || len(updated.Scripts) != 2 {
		t.Errorf("retitled %v", updated)
	}

	bad := &nodev1.ProjectScripts{Scripts: []*nodev1.ProjectScript{{Name: "空"}}}
	if _, err := w.update(ws.Name, nil, bad); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a script without a command: %v", err)
	}

	reloaded, err := loadWorkspaces(st, func(*nodev1.Event) {}, filepath.Join(t.TempDir(), "scripts.json"), wstarget.NewRegistry(nil))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reloaded.get(ws.Name); err != nil || len(got.Scripts) != 2 || got.Scripts[1].Icon != nodev1.ScriptIcon_SCRIPT_ICON_TEST {
		t.Errorf("reloaded %v, %v", got, err)
	}
}

// A workspace has the title it was created with, the folder's name without
// one; creating it again keeps the title.
func TestCreateWorkspaceTitle(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w, err := loadWorkspaces(st, func(*nodev1.Event) {}, filepath.Join(t.TempDir(), "scripts.json"), wstarget.NewRegistry(nil))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ws, err := w.create(dir, "前端", "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := w.create(dir, "别的名字", "")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Title != "前端" || again.Name != ws.Name || again.Title != "前端" {
		t.Errorf("created %v, then %v", ws, again)
	}
	other, err := w.create(t.TempDir(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if other.Title != filepath.Base(other.Path) {
		t.Errorf("untitled %v", other)
	}
}

func TestCreateDirectory(t *testing.T) {
	parent := t.TempDir()
	// The name is taken as given, spaces too.
	entry, err := createDirectory(parent, " 新项目")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join(parent, " 新项目"))
	if entry.Name != " 新项目" || !entry.Directory || entry.Path != want {
		t.Errorf("created %v", entry)
	}
	listed, err := browse(parent)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(listed.Entries, func(e *nodev1.DirectoryEntry) bool { return e.Path == want && e.Directory }) {
		t.Errorf("listed %v", listed.Entries)
	}

	if _, err := createDirectory(parent, " 新项目"); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("again: %v", err)
	}
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b"} {
		if _, err := createDirectory(parent, name); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("name %q: %v", name, err)
		}
	}
	if _, err := createDirectory("relative", "a"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("relative parent: %v", err)
	}
	if _, err := createDirectory(filepath.Join(parent, "missing"), "a"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("missing parent: %v", err)
	}
	file := filepath.Join(parent, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := createDirectory(file, "a"); err == nil {
		t.Error("made a directory in a file")
	}
}

// "~" and "~/..." are under the home directory, which an empty path lists.
func TestBrowseHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(home, "proj"), 0o777); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"": home, "~": home, "~/proj": filepath.Join(home, "proj")} {
		res, err := browse(path)
		if err != nil || res.Path != filepath.ToSlash(want) {
			t.Errorf("browse(%q) = %v, %v; want %s", path, res, err, want)
		}
	}
	if _, err := browse("~other/proj"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("another user's home: %v", err)
	}
}
