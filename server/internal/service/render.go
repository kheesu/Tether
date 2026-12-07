package service

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"strings"
)

func unitDescription(name string) string {
	switch name {
	case "tether-hub":
		return "Tether Hub (tether-hub)"
	case "tether-node":
		return "Tether Node (tether-node)"
	default:
		return fmt.Sprintf("Tether (%s)", name)
	}
}

// renderSystemdUnit generates a systemd user unit file for u.
func renderSystemdUnit(u Unit) string {
	parts := make([]string, 0, 1+len(u.Args))
	parts = append(parts, quoteSystemdArg(u.Exe))
	for _, a := range u.Args {
		parts = append(parts, quoteSystemdArg(a))
	}
	return fmt.Sprintf(`[Unit]
Description=%s
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, unitDescription(u.Name), strings.Join(parts, " "))
}

// quoteSystemdArg escapes systemd specifiers (%) and quotes arguments that
// contain whitespace, quotes, or backslashes.
func quoteSystemdArg(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if s == "" || strings.ContainsAny(s, " \t\n\r\"'\\") {
		var b strings.Builder
		b.WriteByte('"')
		for i := 0; i < len(s); i++ {
			if s[i] == '\\' || s[i] == '"' {
				b.WriteByte('\\')
			}
			b.WriteByte(s[i])
		}
		b.WriteByte('"')
		return b.String()
	}
	return s
}

func launchdLabel(name string) string {
	return "io.github.kheesu." + name
}

func launchdPlistPath(home, name string) string {
	return filepath.Join(home, "Library", "LaunchAgents", launchdLabel(name)+".plist")
}

func launchdLogPath(home, name string) string {
	return filepath.Join(home, "Library", "Logs", "Tether", name+".log")
}

// renderLaunchdPlist generates a macOS LaunchAgent plist for u.
func renderLaunchdPlist(u Unit, logPath string) string {
	var argsBuf strings.Builder
	writeString := func(val string) {
		argsBuf.WriteString("    <string>")
		argsBuf.WriteString(xmlEscape(val))
		argsBuf.WriteString("</string>\n")
	}
	writeString(u.Exe)
	for _, a := range u.Args {
		writeString(a)
	}
	escapedLog := xmlEscape(logPath)
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>

  <key>ProgramArguments</key>
  <array>
%s  </array>

  <key>RunAtLoad</key>
  <true/>

  <key>KeepAlive</key>
  <true/>

  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, xmlEscape(launchdLabel(u.Name)), argsBuf.String(), escapedLog, escapedLog)
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

func formatCommand(exe string, args []string) string {
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, quoteShell(exe))
	for _, a := range args {
		parts = append(parts, quoteShell(a))
	}
	return strings.Join(parts, " ")
}

func quoteShell(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\n'\"\\$`!&|;<>()[]*?~") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}
