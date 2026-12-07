package nodes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/1molchuan/trizano/server/hub/sshx"
	"github.com/1molchuan/trizano/server/internal/buildid"
	"github.com/1molchuan/trizano/server/internal/version"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Dist is a directory of the node program built for each platform, named
// trizano-h3_<goos>_<goarch>, with .exe for Windows.
type Dist struct{ Dir string }

func (d Dist) For(goos, goarch string) (string, error) {
	name := fmt.Sprintf("trizano-h3_%s_%s", goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	path := filepath.Join(d.Dir, name)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("no node program for %s/%s: %w", goos, goarch, err)
	}
	return path, nil
}

const (
	// probeTimeout bounds each step that asks the machine something: a
	// command that hangs would keep the node connecting forever, as ssh's
	// keepalives keep the connection up.
	probeTimeout = 30 * time.Second
	// installTimeout bounds uploading and placing the node program.
	installTimeout = 5 * time.Minute
)

// RemoteDialer reaches a node on a machine other than the hub's: over ssh,
// in a WSL distribution of the hub's own Windows machine (wsl.exe), in one
// of a Windows machine over ssh (ssh, then wsl.exe), or on a Windows machine
// itself over ssh (dialWindows). It installs the node program into
// RemoteDir/bin/<build>/, an immutable directory per build, and keeps the
// daemon's state in RemoteDir/node. The daemon removes the builds it no
// longer needs.
//
// Each step runs one program with plain arguments, no shell script: over
// ssh to Windows, cmd.exe parses the command line before wsl.exe does. In a
// distribution the paths are absolute, made from the HOME it reports: a
// shell in front of wsl.exe could expand the "~" of `wsl.exe --cd ~` to the
// Windows home.
type RemoteDialer struct {
	SSH *sshx.Client
	// Host is the ssh destination; empty for the hub's own machine.
	Host string
	// Distro is the WSL distribution the node runs in; empty for the
	// machine at Host itself.
	Distro string
	// RemoteDir is relative to the home directory unless absolute; a path
	// on the remote machine, so with forward slashes.
	RemoteDir string
	Dist      Dist

	// windows is the Windows machine at Host as last probed, while dialing
	// it works: the next dial goes straight to it rather than asking uname
	// first. Only the node's supervision, which dials, uses it.
	windows *windowsHost
}

func (d *RemoteDialer) Transport() string {
	switch {
	case d.Distro == "":
		return "ssh " + d.Host
	case d.Host == "":
		return "WSL " + d.Distro
	}
	return "ssh " + d.Host + " · WSL " + d.Distro
}

// where names the machine for people.
func (d *RemoteDialer) where() string {
	switch {
	case d.Distro == "":
		return d.Host
	case d.Host == "":
		return "WSL " + d.Distro
	}
	return d.Host + l10n.T(" 's WSL ") + d.Distro
}

// Reset ends the master connection: after a network failure it may hold a
// TCP connection that no longer goes anywhere, which every later ssh to the
// host would wait on until ssh's keepalives give up.
func (d *RemoteDialer) Reset() {
	if d.Host != "" {
		d.SSH.CloseMaster(d.Host)
	}
}

func (d *RemoteDialer) Dial(ctx context.Context, phase func(string)) (*Link, error) {
	link, err := d.dial(ctx, phase)
	if err != nil {
		// Probe again next time.
		d.windows = nil
	}
	return link, err
}

func (d *RemoteDialer) dial(ctx context.Context, phase func(string)) (*Link, error) {
	phase(l10n.T("Probing ") + d.where())
	if d.windows != nil {
		return d.dialWindows(ctx, phase, *d.windows)
	}
	goos, goarch, root, err := d.probe(ctx)
	if err != nil {
		// cmd.exe or PowerShell knows no uname; Git Bash answers MINGW64_NT.
		win, ok := d.askWindows(ctx, err)
		switch {
		case !ok:
			return nil, err
		case d.Distro == "":
			return d.dialWindows(ctx, phase, win)
		}
		return nil, win.explainWSL(d.Host, d.Distro, err)
	}
	bin, err := d.Dist.For(goos, goarch)
	if err != nil {
		return nil, err
	}
	sum, err := buildid.Sum(bin)
	if err != nil {
		return nil, err
	}
	build := sum[:12]
	dir := path.Join(root, "bin", build)
	remoteBin := path.Join(dir, "trizano-h3")

	installed, err := d.installed(ctx, remoteBin)
	if err != nil {
		return nil, err
	}
	if !installed {
		phase(l10n.T("Installing node program ") + build)
		if err := d.install(ctx, goos, bin, sum, dir, remoteBin); err != nil {
			err = fmt.Errorf("install node program on %s: %w", d.where(), err)
			if win, ok := d.askWindows(ctx, err); ok {
				return nil, win.explainWSL(d.Host, d.Distro, err)
			}
			return nil, err
		}
	}

	phase(l10n.T("Starting node"))
	cmd, err := d.command(context.Background(), remoteBin, "attach", "--root", path.Join(root, "node"))
	if err != nil {
		return nil, err
	}
	conn, err := attachCommand(cmd)
	if err != nil {
		return nil, err
	}
	return &Link{Conn: conn, Build: build, Version: version.Version}, nil
}

// probe asks the machine for its os and architecture, and finds where
// RemoteDir is there.
func (d *RemoteDialer) probe(ctx context.Context) (goos, goarch, root string, err error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out, err := d.run(ctx, nil, "uname", "-sm")
	if err != nil {
		return "", "", "", err
	}
	if goos, goarch, err = platform(strings.ToValidUTF8(string(out), "\uFFFD")); err != nil {
		return "", "", "", err
	}
	// Over ssh a relative path is the home directory's, where ssh starts;
	// "~/" says the same, but no shell expands it in an argument like dd's
	// "of=".
	root = strings.TrimPrefix(d.RemoteDir, "~/")
	if d.Distro == "" || path.IsAbs(root) {
		return goos, goarch, root, nil
	}
	out, err = d.run(ctx, nil, "printenv", "HOME")
	if err != nil {
		return "", "", "", err
	}
	home := strings.ToValidUTF8(strings.TrimSpace(string(out)), "\uFFFD")
	if !path.IsAbs(home) {
		return "", "", "", fmt.Errorf(l10n.T("%s's HOME isn't an absolute path: %q"), d.where(), home)
	}
	return goos, goarch, path.Join(home, root), nil
}

// installed tells whether the node program is at remoteBin.
func (d *RemoteDialer) installed(ctx context.Context, remoteBin string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	_, err := d.run(ctx, nil, "test", "-x", remoteBin)
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// install streams the program to a partial file, checks its sha256 and moves
// it into place, so a directory holds either nothing or the whole build.
func (d *RemoteDialer) install(ctx context.Context, goos, bin, sum, dir, remoteBin string) error {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	f, err := os.Open(bin)
	if err != nil {
		return err
	}
	defer f.Close()
	partial := remoteBin + ".partial"
	if _, err := d.run(ctx, nil, "mkdir", "-p", dir); err != nil {
		return err
	}
	// A block size in plain bytes: BSD dd, macOS's, takes no "1M".
	if _, err := d.run(ctx, f, "dd", "of="+partial, "bs=65536"); err != nil {
		return err
	}
	if _, err := d.run(ctx, nil, "chmod", "700", partial); err != nil {
		return err
	}
	hash := []string{"sha256sum", partial}
	if goos == "darwin" {
		hash = []string{"shasum", "-a", "256", partial}
	}
	out, err := d.run(ctx, nil, hash...)
	if err != nil {
		return err
	}
	if fields := strings.Fields(string(out)); len(fields) == 0 || fields[0] != sum {
		return fmt.Errorf("uploaded program has sha256 %q, want %s", strings.ToValidUTF8(string(out), "\uFFFD"), sum)
	}
	_, err = d.run(ctx, nil, "mv", partial, remoteBin)
	return err
}

// askWindows asks the machine at Host, after failure, whether it runs
// Windows, which cmd.exe and wsl.exe tell in no useful way. It asks only
// after a failure, so a working node needs no PowerShell on every connect.
func (d *RemoteDialer) askWindows(ctx context.Context, failure error) (windowsHost, bool) {
	if d.Host == "" {
		return windowsHost{}, false
	}
	// ssh exits 255 when it could not reach the machine at all, which asking
	// again would only repeat. Through wsl.exe, which exits 255 for its own
	// failures too, there is no telling.
	if exit := (*exec.ExitError)(nil); d.Distro == "" && errors.As(failure, &exit) && exit.ExitCode() == 255 {
		return windowsHost{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	win, err := probeWindows(ctx, d.SSH, d.Host)
	return win, err == nil
}

// run runs argv on the machine with stdin and returns its stdout.
func (d *RemoteDialer) run(ctx context.Context, stdin io.Reader, argv ...string) ([]byte, error) {
	cmd, err := d.command(ctx, argv...)
	if err != nil {
		return nil, err
	}
	return sshx.Output(cmd, stdin, d.Transport())
}

// command returns the command that runs argv on the machine: over ssh in
// the home directory, in a distribution wherever wsl.exe starts.
func (d *RemoteDialer) command(ctx context.Context, argv ...string) (*exec.Cmd, error) {
	if d.Distro == "" {
		words := make([]string, len(argv))
		for i, w := range argv {
			words[i] = sshx.Quote(w)
		}
		return d.SSH.Command(ctx, d.Host, strings.Join(words, " "))
	}
	wsl := append([]string{"-d", d.Distro, "--exec"}, argv...)
	if d.Host == "" {
		cmd := exec.CommandContext(ctx, "wsl.exe", wsl...)
		// wsl.exe writes its own messages in UTF-16 unless told otherwise.
		cmd.Env = append(os.Environ(), "WSL_UTF8=1")
		return cmd, nil
	}
	line, err := windowsCommandLine(append([]string{"wsl.exe"}, wsl...))
	if err != nil {
		return nil, err
	}
	return d.SSH.Command(ctx, d.Host, line)
}

// plainWord is a word that cmd.exe, PowerShell and wsl.exe's argument
// parsing all pass on as it is, unquoted.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9._/=-]+$`)

// windowsCommandLine joins words into a command line for OpenSSH on Windows,
// which hands it to its default shell. The words need no quoting: quoting
// that works for cmd.exe, PowerShell and the program's own parsing at once
// does not exist.
func windowsCommandLine(words []string) (string, error) {
	for _, w := range words {
		if !plainWord.MatchString(w) {
			return "", fmt.Errorf(l10n.T("%q can't pass through the Windows command line unchanged; use only letters, digits and ._/=-"), w)
		}
	}
	return strings.Join(words, " "), nil
}

// platform maps `uname -sm` to Go's names.
func platform(uname string) (goos, goarch string, err error) {
	fields := strings.Fields(uname)
	if len(fields) != 2 {
		return "", "", fmt.Errorf("unexpected uname output %q", uname)
	}
	switch fields[0] {
	case "Linux":
		goos = "linux"
	case "Darwin":
		goos = "darwin"
	default:
		return "", "", fmt.Errorf("unsupported system %s", fields[0])
	}
	switch fields[1] {
	case "x86_64", "amd64":
		goarch = "amd64"
	case "aarch64", "arm64":
		goarch = "arm64"
	default:
		return "", "", fmt.Errorf("unsupported architecture %s", fields[1])
	}
	return goos, goarch, nil
}
