package service

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestRenderSystemdUnit(t *testing.T) {
	got := renderSystemdUnit(Unit{
		Name: "tether-hub",
		Exe:  "/home/dev/.tether/app/tether-hub",
		Args: []string{"--origin", "https://code.example.com", "--data", "/home/dev/my hub/100%"},
	})

	wantContains := []string{
		"Description=Tether Hub (tether-hub)\n",
		"After=network-online.target\n",
		"Wants=network-online.target\n",
		"Type=simple\n",
		`ExecStart=/home/dev/.tether/app/tether-hub --origin https://code.example.com --data "/home/dev/my hub/100%%"` + "\n",
		"Restart=on-failure\n",
		"RestartSec=5\n",
		"WantedBy=default.target\n",
	}
	for _, want := range wantContains {
		if !strings.Contains(got, want) {
			t.Errorf("systemd unit missing %q:\n%s", want, got)
		}
	}

	nodeUnit := renderSystemdUnit(Unit{
		Name: "tether-node",
		Exe:  "/home/dev/.tether/app/tether-node",
		Args: []string{"serve"},
	})
	if !strings.Contains(nodeUnit, "Description=Tether Node (tether-node)\n") {
		t.Errorf("node systemd unit missing description:\n%s", nodeUnit)
	}
	if !strings.Contains(nodeUnit, "ExecStart=/home/dev/.tether/app/tether-node serve\n") {
		t.Errorf("node systemd unit missing ExecStart:\n%s", nodeUnit)
	}
}

func TestRenderLaunchdPlist(t *testing.T) {
	logPath := launchdLogPath("/Users/dev", "tether-hub")
	if want := "/Users/dev/Library/Logs/Tether/tether-hub.log"; logPath != want {
		t.Fatalf("launchdLogPath = %q, want %q", logPath, want)
	}
	plistPath := launchdPlistPath("/Users/dev", "tether-hub")
	if want := "/Users/dev/Library/LaunchAgents/io.github.kheesu.tether-hub.plist"; plistPath != want {
		t.Fatalf("launchdPlistPath = %q, want %q", plistPath, want)
	}

	got := renderLaunchdPlist(Unit{
		Name: "tether-hub",
		Exe:  "/Users/dev/.tether/app/tether-hub",
		Args: []string{"--origin", "https://code.example.com?a=1&b=2", "--no-local-node"},
	}, logPath)

	// Verify well-formed XML.
	var v any
	if err := xml.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("launchd plist is not valid XML: %v\n%s", err, got)
	}

	wantContains := []string{
		"<key>Label</key>\n  <string>io.github.kheesu.tether-hub</string>",
		"<string>/Users/dev/.tether/app/tether-hub</string>",
		"<string>--origin</string>",
		"<string>https://code.example.com?a=1&amp;b=2</string>",
		"<string>--no-local-node</string>",
		"<key>RunAtLoad</key>\n  <true/>",
		"<key>KeepAlive</key>\n  <true/>",
		"<key>StandardOutPath</key>\n  <string>/Users/dev/Library/Logs/Tether/tether-hub.log</string>",
		"<key>StandardErrorPath</key>\n  <string>/Users/dev/Library/Logs/Tether/tether-hub.log</string>",
	}
	for _, want := range wantContains {
		if !strings.Contains(got, want) {
			t.Errorf("launchd plist missing %q:\n%s", want, got)
		}
	}
}
