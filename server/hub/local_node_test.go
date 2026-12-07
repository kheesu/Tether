package hub

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kheesu/tether/server/hub/nodes"
	"github.com/kheesu/tether/server/hub/store"
)

// TestLocalNodeID names the node on the hub's machine after the hostname,
// with a suffix while another node has that id, and keeps the name once
// given, even after that other node is gone.
func TestLocalNodeID(t *testing.T) {
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	slug := strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(shortHostname(hostname)), "-"), "-")
	entryHost := func(dir string) string {
		t.Helper()
		h, err := New(t.Context(), Config{DataDir: dir, Local: nodes.LocalDialer{Root: t.TempDir()}})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		var names []string
		for _, n := range h.nodes.List() {
			if n.EntryHost {
				names = append(names, n.Name)
			}
		}
		if len(names) != 1 {
			t.Fatalf("entry host nodes %q", names)
		}
		return names[0]
	}
	withStore := func(dir string, f func(*store.Store) error) {
		t.Helper()
		st, err := store.Open(filepath.Join(dir, "hub.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if err := f(st); err != nil {
			t.Fatal(err)
		}
	}

	if got := entryHost(t.TempDir()); got != "nodes/"+slug {
		t.Errorf("fresh hub: local node %s, want nodes/%s", got, slug)
	}

	dir := t.TempDir()
	withStore(dir, func(st *store.Store) error {
		return st.AddNode(store.Node{ID: slug, Title: "other", Kind: store.NodeKindReverse, PublicKey: []byte("key")})
	})
	if got := entryHost(dir); got != "nodes/"+slug+"-2" {
		t.Errorf("hub with a node %s: local node %s, want nodes/%s-2", slug, got, slug)
	}
	withStore(dir, func(st *store.Store) error { return st.DeleteNode(slug) })
	if got := entryHost(dir); got != "nodes/"+slug+"-2" {
		t.Errorf("restarted hub: local node %s, want nodes/%s-2", got, slug)
	}
}
