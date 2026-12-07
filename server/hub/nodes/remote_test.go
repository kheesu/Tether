package nodes

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/1molchuan/trizano/server/hub/sshx"
)

func TestPlatform(t *testing.T) {
	cases := map[string][2]string{
		"Linux x86_64\n": {"linux", "amd64"},
		"Linux aarch64":  {"linux", "arm64"},
		"Darwin arm64\n": {"darwin", "arm64"},
		"Darwin x86_64":  {"darwin", "amd64"},
	}
	for uname, want := range cases {
		goos, goarch, err := platform(uname)
		if err != nil || goos != want[0] || goarch != want[1] {
			t.Errorf("platform(%q) = %s %s %v, want %v", uname, goos, goarch, err, want)
		}
	}
	for _, uname := range []string{"FreeBSD amd64", "Linux riscv64", "garbage"} {
		if _, _, err := platform(uname); err == nil {
			t.Errorf("platform(%q) accepted", uname)
		}
	}
}

func TestCommand(t *testing.T) {
	ssh := &sshx.Client{ControlDir: t.TempDir()}
	tail := func(cmd *exec.Cmd) string { return cmd.Args[len(cmd.Args)-1] }

	cmd, err := (&RemoteDialer{SSH: ssh, Host: "vps"}).command(t.Context(), "dd", "of=/a b/x.partial", "bs=65536")
	if err != nil || cmd.Args[0] != "ssh" || tail(cmd) != `'dd' 'of=/a b/x.partial' 'bs=65536'` {
		t.Errorf("ssh command %q, %v", cmd.Args, err)
	}

	cmd, err = (&RemoteDialer{Distro: "Ubuntu"}).command(t.Context(), "uname", "-sm")
	if want := []string{"wsl.exe", "-d", "Ubuntu", "--exec", "uname", "-sm"}; err != nil || !slices.Equal(cmd.Args, want) || !slices.Contains(cmd.Env, "WSL_UTF8=1") {
		t.Errorf("local WSL command %q, %v; want %q with WSL_UTF8=1", cmd.Args, err, want)
	}

	sshWSL := &RemoteDialer{SSH: ssh, Host: "win-pc", Distro: "Ubuntu"}
	cmd, err = sshWSL.command(t.Context(), "dd", "of=/home/me/.trizano/bin/0123456789ab/trizano-h3.partial", "bs=65536")
	if want := "wsl.exe -d Ubuntu --exec dd of=/home/me/.trizano/bin/0123456789ab/trizano-h3.partial bs=65536"; err != nil || tail(cmd) != want {
		t.Errorf("ssh WSL command %q, %v; want %s", cmd.Args, err, want)
	}
	// cmd.exe would take these apart: no quoting serves it and PowerShell.
	for _, word := range []string{"/a b", `a"b`, "a&b", "%PATH%", "a|b", "$HOME", "a^b", "~"} {
		if _, err := sshWSL.command(t.Context(), "test", "-x", word); err == nil {
			t.Errorf("ssh WSL command took %q", word)
		}
	}
}

func TestPowerShellCommand(t *testing.T) {
	line := powerShellCommand("'中文' + $env:X")
	encoded, ok := strings.CutPrefix(line, "powershell -NoProfile -NonInteractive -EncodedCommand ")
	if !ok || strings.ContainsAny(encoded, " \"'%&|^$") {
		t.Fatalf("command line %s", line)
	}
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	if got := string(utf16.Decode(units)); got != "'中文' + $env:X" {
		t.Fatalf("decoded %q", got)
	}
}

func TestParseWindowsProbe(t *testing.T) {
	w, err := parseWindowsProbe("#< CLIXML\r\n__TRIZANO_WINDOWS__ ARM64\r\n__TRIZANO_SHELL__ \r\n__TRIZANO_WSL__ Ubuntu-24.04\r\n__TRIZANO_WSL__ docker-desktop-data\r\n__TRIZANO_WSL__ Debian\r\n")
	if err != nil || w.arch != "ARM64" || w.shell != "" || !slices.Equal(w.distros, []string{"Ubuntu-24.04", "Debian"}) {
		t.Fatalf("probe %+v, %v", w, err)
	}
	if _, err := parseWindowsProbe("powershell: command not found\n"); !errors.Is(err, errNotWindows) {
		t.Fatalf("a machine without PowerShell: %v", err)
	}
}

func TestWindowsHostAnswers(t *testing.T) {
	failure := errors.New("ssh win-pc: 'uname' �")
	w := windowsHost{arch: "AMD64", distros: []string{"Ubuntu-24.04", "Debian"}}
	if msg := w.explainWSL("win-pc", "Alpine", failure).Error(); !strings.Contains(msg, "没有名为 Alpine 的 WSL 分发") || !strings.Contains(msg, "可用的 WSL 分发：Ubuntu-24.04、Debian") {
		t.Errorf("missing distribution: %s", msg)
	}
	if err := w.explainWSL("win-pc", "ubuntu-24.04", failure); err != failure {
		t.Errorf("present distribution: %v", err)
	}
	if msg := (windowsHost{arch: "AMD64"}).explainWSL("win-pc", "Ubuntu", failure).Error(); !strings.Contains(msg, "还没有 WSL 分发") {
		t.Errorf("no distributions: %s", msg)
	}
	// The CI measured binary stdio passing all of these unchanged.
	for _, shell := range []string{"", `C:\Windows\System32\cmd.exe`, `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, `C:\Program Files\PowerShell\7\pwsh.exe`} {
		if err := (windowsHost{shell: shell}).nativeShell("win-pc"); err != nil {
			t.Errorf("shell %q: %v", shell, err)
		}
	}
	if err := (windowsHost{shell: `C:\Program Files\Git\bin\bash.exe`}).nativeShell("win-pc"); err == nil || !strings.Contains(err.Error(), "bash.exe") {
		t.Errorf("Git Bash: %v", err)
	}
	for arch, want := range map[string]string{"AMD64": "amd64", "ARM64": "arm64", "x86": ""} {
		if got, err := (windowsHost{arch: arch}).goarch(); got != want || (err != nil) != (want == "") {
			t.Errorf("arch %s: %q, %v", arch, got, err)
		}
	}
}

func TestWindowsDir(t *testing.T) {
	for in, want := range map[string][2]string{
		".trizano":           {".trizano", `.\.trizano`},
		"~/.trizano":         {".trizano", `.\.trizano`},
		"C:/Users/me/remote": {"/C:/Users/me/remote", `C:\Users\me\remote`},
		`c:\temp\remote`:     {"/C:/temp/remote", `C:\temp\remote`},
	} {
		d, err := parseWindowsDir(in)
		if err != nil || d.sftp() != want[0] || d.cmd() != want[1] {
			t.Errorf("%q: sftp %q, cmd %q, %v; want %q", in, d.sftp(), d.cmd(), err, want)
		}
	}
	for _, in := range []string{"/srv/trizano", "my dir", "a&b", "C:/Program Files/x"} {
		if _, err := parseWindowsDir(in); err == nil {
			t.Errorf("took %q", in)
		}
	}
}

// The upload makes each directory, puts the program under a partial name and
// names it when whole. A local path, like the desktop app's under Program
// Files, is quoted for sftp.
func TestUploadBatch(t *testing.T) {
	relative, _ := parseWindowsDir(".trizano")
	got := uploadBatch("/Users/me/Library/Application Support/Trizano/dist/trizano-h3_windows_amd64.exe", relative.join("bin", "0123456789ab", "trizano-h3.exe"))
	want := `-mkdir .trizano
-mkdir .trizano/bin
-mkdir .trizano/bin/0123456789ab
put "/Users/me/Library/Application Support/Trizano/dist/trizano-h3_windows_amd64.exe" .trizano/bin/0123456789ab/trizano-h3.exe.partial
rename .trizano/bin/0123456789ab/trizano-h3.exe.partial .trizano/bin/0123456789ab/trizano-h3.exe
`
	if got != want {
		t.Errorf("batch:\n%s\nwant:\n%s", got, want)
	}
	absolute, _ := parseWindowsDir("C:/trizano")
	program := absolute.join("bin", "0123456789ab", "trizano-h3.exe")
	if got := uploadBatch("/dist/x.exe", program); !strings.HasPrefix(got, "-mkdir /C:/trizano\n-mkdir /C:/trizano/bin\n") || !strings.Contains(got, "rename /C:/trizano/bin/0123456789ab/trizano-h3.exe.partial /C:/trizano/bin/0123456789ab/trizano-h3.exe\n") {
		t.Errorf("absolute batch:\n%s", got)
	}
	if program.cmd() != `C:\trizano\bin\0123456789ab\trizano-h3.exe` {
		t.Errorf("attach runs %s", program.cmd())
	}
	// On a hub on Windows the path has backslashes, which sftp unescapes.
	if q := sshx.SFTPQuote(`C:\Program Files\Trizano\dist\trizano-h3_windows_amd64.exe`); q != `"C:\\Program Files\\Trizano\\dist\\trizano-h3_windows_amd64.exe"` {
		t.Errorf("quoted %s", q)
	}
}

func TestDistFor(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"trizano-h3_linux_amd64", "trizano-h3_windows_amd64.exe"} {
		os.WriteFile(filepath.Join(dir, name), nil, 0o700)
	}
	if path, err := (Dist{Dir: dir}).For("windows", "amd64"); err != nil || filepath.Base(path) != "trizano-h3_windows_amd64.exe" {
		t.Errorf("windows: %s, %v", path, err)
	}
	if path, err := (Dist{Dir: dir}).For("linux", "amd64"); err != nil || filepath.Base(path) != "trizano-h3_linux_amd64" {
		t.Errorf("linux: %s, %v", path, err)
	}
}

// A machine ssh could not reach is not asked again whether it runs Windows;
// one whose shell failed the command is.
func TestAskWindowsOnlyMachinesThatAnswered(t *testing.T) {
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$@\" >> " + calls + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	d := &RemoteDialer{SSH: &sshx.Client{ControlDir: t.TempDir()}, Host: "vps"}
	exitWith := func(code int) error {
		err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
		return fmt.Errorf("install node program on vps: %w", &sshx.Error{What: "ssh vps", Err: err})
	}

	if _, ok := d.askWindows(t.Context(), exitWith(255)); ok {
		t.Fatal("found Windows on a machine ssh could not reach")
	}
	if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("asked a machine ssh could not reach")
	}
	if _, ok := d.askWindows(t.Context(), exitWith(1)); ok {
		t.Fatal("found Windows where PowerShell failed")
	}
	if b, _ := os.ReadFile(calls); !strings.Contains(string(b), "powershell -NoProfile") {
		t.Fatalf("ssh calls %q, want the PowerShell probe", b)
	}
}
