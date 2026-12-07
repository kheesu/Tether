package node

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/store"
	wstarget "github.com/1molchuan/trizano/server/node/target"
)

// Above the drives' roots, "/" lists the drives; a drive's root goes up to it.
func TestWindowsBrowseDrives(t *testing.T) {
	drives, err := browse("/")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(drives.Entries, func(e *nodev1.DirectoryEntry) bool { return e.Name == "C:" && e.Path == "C:/" && e.Directory }) || drives.Parent != "" {
		t.Fatalf("drives %v", drives)
	}
	root, err := browse("C:/")
	if err != nil {
		t.Fatal(err)
	}
	if root.Path != "C:/" || root.Parent != "/" {
		t.Errorf("C:/ is %q with parent %q", root.Path, root.Parent)
	}
	for _, e := range root.Entries {
		if !strings.HasPrefix(e.Path, "C:/") || strings.Contains(e.Path, `\`) {
			t.Errorf("entry %v", e)
		}
	}
	home, err := browse("")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(home.Path, `\`) || strings.Contains(home.Parent, `\`) {
		t.Errorf("home %q, parent %q", home.Path, home.Parent)
	}
}

// A directory is made with a path of forward slashes. Names Windows would
// cut short are refused, and so is a directory above the drives.
func TestWindowsCreateDirectory(t *testing.T) {
	parent := filepath.ToSlash(t.TempDir())
	entry, err := createDirectory(parent, "app")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Path != parent+"/app" {
		t.Errorf("created %v", entry)
	}
	if _, err := browse(parent + "/app"); err != nil {
		t.Errorf("browse the new directory: %v", err)
	}
	for _, name := range []string{"app.", "app ", "more..."} {
		if _, err := createDirectory(parent, name); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("name %q: %v", name, err)
		}
	}
	if _, err := createDirectory("/", "app"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("above the drives: %v", err)
	}
}

// A workspace's path has forward slashes however it was given, and names
// the same workspace either way; a record written with backslashes reads
// with forward slashes.
func TestWindowsWorkspaceSlashes(t *testing.T) {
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
	ws, err := w.create(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ws.Path, `\`) || !filepath.IsAbs(ws.Path) {
		t.Fatalf("path %q", ws.Path)
	}
	again, err := w.create(filepath.ToSlash(dir), "", "")
	if err != nil || again.Name != ws.Name {
		t.Fatalf("again %v, %v", again, err)
	}
	if err := st.PutWorkspace("legacy", &nodev1.Workspace{Name: "workspaces/legacy", Path: `C:\Users\me\app`}); err != nil {
		t.Fatal(err)
	}
	w, err = loadWorkspaces(st, func(*nodev1.Event) {}, filepath.Join(t.TempDir(), "scripts.json"), wstarget.NewRegistry(nil))
	if err != nil {
		t.Fatal(err)
	}
	if legacy, _ := w.get("workspaces/legacy"); legacy.GetPath() != "C:/Users/me/app" {
		t.Errorf("legacy workspace %v", legacy)
	}
}

func TestWindowsNodeInfoAndHealth(t *testing.T) {
	info, err := nodeInfo()
	if err != nil {
		t.Fatal(err)
	}
	if info.Os != "windows" || info.HomeDir == "" || strings.Contains(info.HomeDir, `\`) {
		t.Errorf("info %v", info)
	}
	c := newPlatformHealth(info.HomeDir)
	h, _ := c.sample(context.Background(), false)
	time.Sleep(200 * time.Millisecond)
	h, _ = c.sample(context.Background(), true)
	if h.MemTotalBytes == 0 || h.MemUsedBytes == 0 || h.MemUsedBytes > h.MemTotalBytes {
		t.Errorf("memory %d of %d", h.MemUsedBytes, h.MemTotalBytes)
	}
	if h.DiskTotalBytes == 0 || h.DiskUsedBytes > h.DiskTotalBytes {
		t.Errorf("disk %d of %d", h.DiskUsedBytes, h.DiskTotalBytes)
	}
	if h.UptimeSeconds == 0 || h.CpuPercent < 0 || h.CpuPercent > 100 {
		t.Errorf("uptime %d, cpu %f", h.UptimeSeconds, h.CpuPercent)
	}
	if _, err := os.Stat(info.HomeDir); err != nil {
		t.Errorf("home %q with forward slashes: %v", info.HomeDir, err)
	}
}
