package hub_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestAutoResumePlugin installs the auto-resume plugin on the local node,
// enables it, and checks that its service resumes a session a usage limit
// stopped: the fake limit's reset is in the past, so at once.
func TestAutoResumePlugin(t *testing.T) {
	bin := tools(t)
	plugins := t.TempDir()
	dir := filepath.Join(plugins, "auto-resume")
	src, err := filepath.Abs("../../plugins/auto-resume")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", filepath.Join(dir, "auto-resume"+exe), ".")
	cmd.Dir, cmd.Stderr = src, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build auto-resume: %v", err)
	}
	manifest, err := os.ReadFile(filepath.Join(src, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TETHER_PLUGIN_DIRS", plugins)

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	api := th.client("/nodes/" + th.local)
	system := nodev1connect.NewSystemServiceClient(api)

	got, err := system.GetSettings(th.ctx, &nodev1.GetSettingsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	settings := got.Settings
	if settings.Plugins == nil {
		settings.Plugins = map[string]*nodev1.PluginSettings{}
	}
	settings.Plugins["auto-resume"] = &nodev1.PluginSettings{Enabled: true, Values: map[string]string{"delay_seconds": "0", "message": "carry on"}}
	if _, err := system.UpdateSettings(th.ctx, &nodev1.UpdateSettingsRequest{Settings: settings}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		list, err := system.ListPlugins(th.ctx, &nodev1.ListPluginsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		var p *nodev1.Plugin
		for _, q := range list.Plugins {
			if q.Id == "auto-resume" {
				p = q
			}
		}
		if p == nil || p.Error != "" || !p.HasService {
			t.Fatalf("auto-resume plugin = %v", p)
		}
		if p.ServiceState == nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_RUNNING {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("auto-resume service %v: %s", p.ServiceState, p.ServiceError)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Whether the service watches already or lists the session once it
	// does, it sees the limit.
	name := createSession(t, th, th.local, "limit-hit")
	waitFor(t, th.events, "the limit stopping the turn", func(ev *hubv1.Event) bool {
		s := ev.GetNodeEvent().GetEvent().GetSession().GetSession()
		return s.GetName() == name && s.GetUsageLimit() != nil
	})
	waitFor(t, th.events, "the plugin's message", func(ev *hubv1.Event) bool {
		for _, it := range ev.GetNodeEvent().GetEvent().GetItems().GetUpsert() {
			if ev.GetNodeEvent().GetEvent().GetItems().GetSession() == name && it.GetUser().GetText() == "carry on" {
				return true
			}
		}
		return false
	})
	waitFor(t, th.events, "the resumed turn ending", sessionIdle(name))
}
