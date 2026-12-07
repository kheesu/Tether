package nodes

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/1molchuan/trizano/server/hub/sshx"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// windowsProbe is the PowerShell script that tells about a Windows machine.
// It writes UTF-8, whatever the console's code page, one marked line per
// fact: the architecture, OpenSSH's default shell (empty for cmd.exe) and
// each registered WSL distribution, read from the registry, which unlike
// `wsl --list` starts no distribution and writes no UTF-16.
const windowsProbe = `$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
$arch = $env:PROCESSOR_ARCHITEW6432
if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
$shell = (Get-ItemProperty -Path 'HKLM:\SOFTWARE\OpenSSH' -Name DefaultShell -ErrorAction SilentlyContinue).DefaultShell
'` + probeWindowsMark + ` ' + $arch
'` + probeShellMark + ` ' + $shell
Get-ChildItem -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss' -ErrorAction SilentlyContinue | ForEach-Object { '` + probeWSLMark + ` ' + $_.GetValue('DistributionName') }
`

const (
	probeWindowsMark = "__TRIZANO_WINDOWS__"
	probeShellMark   = "__TRIZANO_SHELL__"
	probeWSLMark     = "__TRIZANO_WSL__"
)

// powerShellCommand is a command line that runs script in Windows
// PowerShell. The script travels base64-encoded, which any default shell of
// OpenSSH (cmd.exe, PowerShell, a POSIX shell) passes on unchanged.
func powerShellCommand(script string) string {
	units := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(units))
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[2*i:], u)
	}
	return "powershell -NoProfile -NonInteractive -EncodedCommand " + base64.StdEncoding.EncodeToString(b)
}

// windowsHost is what windowsProbe found.
type windowsHost struct {
	// arch is PROCESSOR_ARCHITECTURE, like AMD64 or ARM64.
	arch string
	// shell is the default shell OpenSSH runs commands in; empty for cmd.exe.
	shell string
	// distros are the WSL distributions, Docker Desktop's left out.
	distros []string
}

var errNotWindows = errors.New("no Windows PowerShell answered")

// probeWindows runs windowsProbe on host.
func probeWindows(ctx context.Context, ssh *sshx.Client, host string) (windowsHost, error) {
	out, err := ssh.Run(ctx, host, powerShellCommand(windowsProbe), nil)
	if err != nil {
		return windowsHost{}, err
	}
	return parseWindowsProbe(strings.ToValidUTF8(string(out), "\uFFFD"))
}

func parseWindowsProbe(out string) (windowsHost, error) {
	var w windowsHost
	windows := false
	for line := range strings.Lines(out) {
		mark, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		value = strings.TrimSpace(value)
		switch mark {
		case probeWindowsMark:
			windows, w.arch = true, value
		case probeShellMark:
			w.shell = value
		case probeWSLMark:
			if value != "" && !strings.HasPrefix(strings.ToLower(value), "docker-desktop") {
				w.distros = append(w.distros, value)
			}
		}
	}
	if !windows {
		return windowsHost{}, errNotWindows
	}
	return w, nil
}

// explainWSL says what to do about failure, a node in host's distro that
// could not be probed or installed.
func (w windowsHost) explainWSL(host, distro string, failure error) error {
	if !slices.ContainsFunc(w.distros, func(d string) bool { return strings.EqualFold(d, distro) }) {
		return fmt.Errorf(l10n.T("%s has no WSL distribution named %s. %s"), host, distro, w.distroHint())
	}
	return failure
}

// goarch is Go's name for the machine's architecture.
func (w windowsHost) goarch() (string, error) {
	switch strings.ToUpper(w.arch) {
	case "AMD64":
		return "amd64", nil
	case "ARM64":
		return "arm64", nil
	}
	return "", fmt.Errorf(l10n.T("Windows on %s isn't supported"), w.arch)
}

// nativeShell refuses a default shell of OpenSSH that the node's
// connection cannot run through. cmd.exe, Windows PowerShell and
// PowerShell 7 pass its binary data unchanged, as the CI measured; others,
// like Git Bash's, read the command line their own way.
func (w windowsHost) nativeShell(host string) error {
	switch strings.ToLower(w.shell[strings.LastIndexAny(w.shell, `\/`)+1:]) {
	case "", "cmd.exe", "powershell.exe", "pwsh.exe":
		return nil
	}
	return fmt.Errorf(l10n.T("%s's OpenSSH default shell is %s; running the node directly on Windows needs the default cmd.exe or PowerShell. Delete DefaultShell under the registry key HKLM\\SOFTWARE\\OpenSSH, or set it to one of those"), host, w.shell)
}

func (w windowsHost) distroHint() string {
	if len(w.distros) == 0 {
		return l10n.T("This machine has no WSL distribution yet: install one (e.g. wsl --install -d Ubuntu), remove this node, and add it again with the distribution name.")
	}
	return l10n.T("Available WSL distributions:") + strings.Join(w.distros, l10n.T(",")) + l10n.T(". Remove this node and add it again with one of them.")
}
