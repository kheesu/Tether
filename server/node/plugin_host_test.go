package node

import (
	"testing"
)

func TestPluginMayCall(t *testing.T) {
	perms := []string{"EventService", "SessionService/SendMessage", "SystemService"}
	for path, want := range map[string]bool{
		"/tether.node.v1.EventService/Watch":           true,
		"/tether.node.v1.SessionService/SendMessage":   true,
		"/tether.node.v1.SessionService/DeleteSession": false,
		"/tether.node.v1.FileService/ReadFile":         false,
		"/tether.node.v1.SystemService/GetInfo":        true,
		"/tether.node.v1.SystemService/Shutdown":       false,
		"/tether.node.v1.SystemService/InstallBuild":   false,
		"/tether.node.v1.SessionService/SendMessage/x": false,
		"/tether.hub.v1.SessionService/SendMessage":    false,
		"/raw":                          false,
		"/internal/orch/delegate":       false,
		"/tether.node.v1.EventService/": false,
	} {
		if got := pluginMayCall(perms, path); got != want {
			t.Errorf("pluginMayCall(%s) = %v, want %v", path, got, want)
		}
	}
}

func TestValidPluginPermission(t *testing.T) {
	for perm, want := range map[string]bool{
		"EventService":                true,
		"EventService/Watch":          true,
		"SessionService/SendMessage":  true,
		"SessionService/NoSuch":       false,
		"NoSuchService":               false,
		"SystemService/Shutdown":      false,
		"tether.node.v1.EventService": false,
		"EventService/":               false,
		"":                            false,
		"WatchRequest":                false,
	} {
		if got := validPluginPermission(perm); got != want {
			t.Errorf("validPluginPermission(%q) = %v, want %v", perm, got, want)
		}
	}
}
