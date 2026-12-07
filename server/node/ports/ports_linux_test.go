//go:build linux

package ports

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestWatchPortsLinux(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cwdSlash := filepath.ToSlash(cwd)
	parentSlash := filepath.ToSlash(filepath.Dir(cwd))

	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<!doctype html><html><head><title>  Demo Dev App  </title></head><body>ok</body></html>"))
	}))
	defer htmlSrv.Close()
	htmlPort := uint32(htmlSrv.Listener.Addr().(*net.TCPAddr).Port)

	textSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("<title>Should Not Be Used</title>"))
	}))
	defer textSrv.Close()
	textPort := uint32(textSrv.Listener.Addr().(*net.TCPAddr).Port)

	wsList := []*nodev1.Workspace{
		{Name: "workspaces/parent", Path: parentSlash, Title: "Parent"},
		{Name: "workspaces/exact", Path: cwdSlash, Title: "Exact"},
	}

	list, err := Scan(context.Background(), wsList, map[int]bool{})
	if err != nil {
		t.Fatal(err)
	}

	byPort := make(map[uint32]*nodev1.ListeningPort, len(list))
	for _, p := range list {
		byPort[p.Port] = p
	}

	wantPID := uint32(os.Getpid())

	hp, ok := byPort[htmlPort]
	if !ok {
		t.Fatalf("html listener on port %d not found in %v", htmlPort, list)
	}
	if hp.Pid != wantPID {
		t.Errorf("html port pid = %d, want %d", hp.Pid, wantPID)
	}
	if hp.Cwd != cwdSlash {
		t.Errorf("html port cwd = %q, want %q", hp.Cwd, cwdSlash)
	}
	if hp.Workspace != "workspaces/exact" {
		t.Errorf("html port workspace = %q, want %q", hp.Workspace, "workspaces/exact")
	}
	if hp.Name != "Demo Dev App" {
		t.Errorf("html port name = %q, want %q", hp.Name, "Demo Dev App")
	}

	tp, ok := byPort[textPort]
	if !ok {
		t.Fatalf("text listener on port %d not found in %v", textPort, list)
	}
	if tp.Pid != wantPID {
		t.Errorf("text port pid = %d, want %d", tp.Pid, wantPID)
	}
	if tp.Workspace != "workspaces/exact" {
		t.Errorf("text port workspace = %q, want %q", tp.Workspace, "workspaces/exact")
	}
	if tp.Name == "Should Not Be Used" {
		t.Errorf("text/plain response title should be ignored, got %q", tp.Name)
	}

	// Without matching workspaces, only the text/html listener is kept; non-HTML is filtered out.
	noWS, err := Scan(context.Background(), nil, map[int]bool{})
	if err != nil {
		t.Fatal(err)
	}
	noWSByPort := make(map[uint32]*nodev1.ListeningPort, len(noWS))
	for _, p := range noWS {
		noWSByPort[p.Port] = p
	}
	if _, ok := noWSByPort[htmlPort]; !ok {
		t.Errorf("non-workspace text/html listener on port %d should be included", htmlPort)
	}
	if _, ok := noWSByPort[textPort]; ok {
		t.Errorf("non-workspace text/plain listener on port %d should be excluded", textPort)
	}
}
