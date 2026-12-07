package sshx

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kheesu/tether/server/internal/sockpath"
)

func TestConfigHosts(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	os.Mkdir(filepath.Join(dir, "config.d"), 0o700)
	write("config.d/extra", "Host extra\n  HostName 10.0.0.9\n")
	config := write("config", `# comment
Include config.d/*

Host vps-hk vps-hk-alias
    HostName 203.0.113.5
    User root
    Port 2222

Host *.internal !bad
    User nobody

Host=jump
  HostName=jump.example.com

Match host foo
  User ignored

Host vps-hk
  HostName overridden.example.com
`)
	got, err := ConfigHosts(config)
	if err != nil {
		t.Fatal(err)
	}
	want := []Host{
		{Alias: "extra", HostName: "10.0.0.9"},
		{Alias: "vps-hk", HostName: "203.0.113.5", User: "root", Port: "2222"},
		{Alias: "vps-hk-alias", HostName: "203.0.113.5", User: "root", Port: "2222"},
		{Alias: "jump", HostName: "jump.example.com"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestQuote(t *testing.T) {
	cases := map[string]string{
		"plain":         "'plain'",
		"it's":          `'it'\''s'`,
		"~/.tether/bin": "~/'.tether/bin'",
		"/abs path":     "'/abs path'",
	}
	for in, want := range cases {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestArgsDoubleDashBeforeHost(t *testing.T) {
	c := &Client{ControlDir: "/tmp/c"}
	args := c.Args("vps-1", "uname -sm")
	n := len(args)
	if n < 3 || args[n-3] != "--" || args[n-2] != "vps-1" || args[n-1] != "uname -sm" {
		t.Fatalf("expected '-- host cmd' at tail, got %v", args)
	}
}

// Win32-OpenSSH has no ControlMaster: a hub on Windows leaves it out.
func TestArgsWithoutMultiplexing(t *testing.T) {
	c := &Client{ControlDir: "/tmp/c"}
	if args := strings.Join(c.Args("vps-1", "uname -sm"), " "); !strings.Contains(args, "ControlMaster=auto") {
		t.Fatalf("args %s lack ControlMaster", args)
	}
	multiplex = false
	t.Cleanup(func() { multiplex = true })
	if args := strings.Join(c.Args("vps-1", "uname -sm"), " "); strings.Contains(args, "Control") {
		t.Fatalf("args %s share a connection", args)
	}
}

// A ControlDir too deep for a unix socket path, like the desktop's data
// directory, leaves the masters' sockets where ssh can bind them.
func TestControlPathOfDeepDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	c := &Client{ControlDir: filepath.Join(home, strings.Repeat("d", sockpath.Max))}
	path := c.controlPath("vps-1")
	if !strings.HasPrefix(path, filepath.Join(home, ".tether", "run")) || len(path)+17 > sockpath.Max {
		t.Fatalf("control path %s", path)
	}
}

// gbk is "'uname' 不是内部或外部命令" as a Chinese Windows' cmd.exe writes it.
var gbk = "'uname' \xb2\xbb\xca\xc7\xc4\xda\xb2\xbf\xbb\xf2\xcd\xe2\xb2\xbf\xc3\xfc\xc1\xee"

func TestRunErrorIsUTF8(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' \"$FAKESSH_STDERR\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKESSH_STDERR", gbk)
	c := &Client{ControlDir: t.TempDir()}
	_, err := c.Run(t.Context(), "win-pc", "uname -sm", nil)
	if err == nil || !utf8.ValidString(err.Error()) || !strings.Contains(err.Error(), "'uname' �") {
		t.Fatalf("Run error %q, want it valid UTF-8", err)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("Run error %v carries no exit status 1", err)
	}
}

func TestConfigHostsBOMAndLegacyEncoding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("\ufeffHost win-pc\n  User \xb2\xbb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hosts, err := ConfigHosts(path)
	if err != nil || len(hosts) != 1 || hosts[0].Alias != "win-pc" || !utf8.ValidString(hosts[0].User) {
		t.Fatalf("hosts %q, %v", hosts, err)
	}
}
