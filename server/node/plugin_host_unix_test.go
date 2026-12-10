//go:build !windows

package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/plugin"
)

func writePlugin(t *testing.T, root, id, script, manifest string) {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "svc"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPluginServices runs plugin services: with their settings and the
// node's variables, reaching only the procedures they declared, restarted
// after they exit and stopped when disabled.
func TestPluginServices(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "watcher", `printf '%s %s %s' "$TETHER_PLUGIN_TOKEN" "$GREETING" "$TETHER_PLUGIN_ID" > "$TETHER_PLUGIN_DATA/env"; exec sleep 60`, `{
		"id": "watcher",
		"service": {"command": "./svc"},
		"permissions": ["EventService/Watch"],
		"settings": [{"key": "greeting", "env": "GREETING", "required": true}]
	}`)
	writePlugin(t, root, "crasher", `echo boom; exit 3`, `{"id": "crasher", "service": {"command": "./svc"}}`)
	writePlugin(t, root, "greedy", `exec sleep 60`, `{"id": "greedy", "service": {"command": "./svc"}, "permissions": ["SystemService/Shutdown"]}`)

	loaded := loadPlugins([]string{root})
	if len(loaded) != 3 {
		t.Fatalf("loaded %d plugins", len(loaded))
	}
	for _, p := range loaded {
		if !p.Proto.HasService {
			t.Fatalf("%s: has_service is false", p.ID)
		}
		if (p.Proto.Error != "") != (p.ID == "greedy") {
			t.Fatalf("%s: error = %q", p.ID, p.Proto.Error)
		}
	}
	enable := func(values map[string]string) *nodev1.NodeSettings {
		return &nodev1.NodeSettings{Plugins: map[string]*nodev1.PluginSettings{
			"watcher": {Enabled: true, Values: values},
			"crasher": {Enabled: true},
			"greedy":  {Enabled: true},
		}}
	}
	ids := func(specs []pluginServiceSpec) (out []string) {
		for _, s := range specs {
			out = append(out, s.id)
		}
		return out
	}
	// Without its required setting the watcher doesn't run; the greedy
	// plugin asks for a forbidden procedure, so never runs.
	if got := ids(resolvePluginServices(loaded, enable(nil), nil)); strings.Join(got, ",") != "crasher" {
		t.Fatalf("services = %v, want crasher", got)
	}
	specs := resolvePluginServices(loaded, enable(map[string]string{"greeting": "hi"}), nil)
	if got := ids(specs); strings.Join(got, ",") != "crasher,watcher" {
		t.Fatalf("services = %v, want crasher,watcher", got)
	}

	var called []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = append(called, r.URL.Path) })
	data := t.TempDir()
	h := newPluginHost(context.Background(), filepath.Join(root, "plugins.sock"), data)
	defer h.close()
	h.set(specs)
	if st, _ := h.status("watcher"); st != nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_STOPPED {
		t.Fatalf("watcher %v before start", st)
	}
	h.start(api)

	var env []string
	eventually(t, "the watcher's env", func() bool {
		raw, err := os.ReadFile(filepath.Join(data, "watcher", "env"))
		env = strings.Fields(string(raw))
		return err == nil && len(env) == 3
	})
	token := env[0]
	if env[1] != "hi" || env[2] != "watcher" {
		t.Fatalf("env = %q", env)
	}
	if st, _ := h.status("watcher"); st != nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_RUNNING {
		t.Fatalf("watcher %v", st)
	}
	eventually(t, "the crasher failing", func() bool {
		st, msg := h.status("crasher")
		return st == nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_FAILED && msg == "exit status 3"
	})

	call := func(token, path string) int {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.Header.Set(plugin.TokenHeader, token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for path, want := range map[string]int{
		"/tether.node.v1.EventService/Watch":         http.StatusOK,
		"/tether.node.v1.SessionService/SendMessage": http.StatusForbidden,
	} {
		if got := call(token, path); got != want {
			t.Errorf("%s: %d, want %d", path, got, want)
		}
	}
	if got := call("nope", "/tether.node.v1.EventService/Watch"); got != http.StatusUnauthorized {
		t.Errorf("unknown token: %d", got)
	}
	if strings.Join(called, ",") != "/tether.node.v1.EventService/Watch" {
		t.Errorf("handler got %v", called)
	}

	// Disabling revokes the token at once.
	h.set(nil)
	if got := call(token, "/tether.node.v1.EventService/Watch"); got != http.StatusUnauthorized {
		t.Errorf("after disabling: %d", got)
	}
	if st, _ := h.status("watcher"); st != nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_STOPPED {
		t.Errorf("watcher %v after disabling", st)
	}
}
