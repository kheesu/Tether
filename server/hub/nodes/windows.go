package nodes

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/1molchuan/trizano/server/hub/sshx"
	"github.com/1molchuan/trizano/server/internal/buildid"
	"github.com/1molchuan/trizano/server/internal/version"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// dialWindows reaches a node running on the Windows machine at Host
// itself. The node program goes up over SFTP: Windows has no dd to write
// stdin to a file. attach runs through OpenSSH's default shell, cmd.exe or
// PowerShell, and starts the daemon breaking away from the session's job
// (sysproc.SetDetached).
func (d *RemoteDialer) dialWindows(ctx context.Context, phase func(string), win windowsHost) (*Link, error) {
	if err := win.nativeShell(d.Host); err != nil {
		return nil, err
	}
	goarch, err := win.goarch()
	if err != nil {
		return nil, err
	}
	root, err := parseWindowsDir(d.RemoteDir)
	if err != nil {
		return nil, err
	}
	bin, err := d.Dist.For("windows", goarch)
	if err != nil {
		return nil, err
	}
	build, err := buildid.Of(bin)
	if err != nil {
		return nil, err
	}
	program := root.join("bin", build, "trizano-h3.exe")

	installed, err := d.installedOnWindows(ctx, program)
	if err != nil {
		return nil, err
	}
	if !installed {
		phase(l10n.T("Installing node program ") + build)
		uploadCtx, cancel := context.WithTimeout(ctx, installTimeout)
		defer cancel()
		if err := d.SSH.SFTP(uploadCtx, d.Host, uploadBatch(bin, program)); err != nil {
			return nil, fmt.Errorf(l10n.T("Couldn't upload the node program over SFTP (%s's sshd needs the sftp subsystem): %w"), d.Host, err)
		}
	}

	phase(l10n.T("Starting node"))
	cmd, err := d.SSH.Command(context.Background(), d.Host, program.cmd()+" attach --root "+root.join("node").cmd())
	if err != nil {
		return nil, err
	}
	conn, err := attachCommand(cmd)
	if err != nil {
		return nil, err
	}
	d.windows = &win
	return &Link{Conn: conn, Build: build, Version: version.Version}, nil
}

const installedMark = "__TRIZANO_INSTALLED__"

// installedOnWindows tells whether the node program is at program.
func (d *RemoteDialer) installedOnWindows(ctx context.Context, program windowsDir) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	script := fmt.Sprintf("if (Test-Path -LiteralPath '%s' -PathType Leaf) { '%s' }", program.cmd(), installedMark)
	out, err := d.SSH.Run(ctx, d.Host, powerShellCommand(script), nil)
	return strings.Contains(string(out), installedMark), err
}

// uploadBatch is the sftp batch that makes program's directory and puts the
// local file bin there, under a partial name until it is whole.
func uploadBatch(bin string, program windowsDir) string {
	var b strings.Builder
	dir := program.parts[:len(program.parts)-1]
	for i := range dir {
		// A directory that is there already is no failure.
		fmt.Fprintf(&b, "-mkdir %s\n", windowsDir{drive: program.drive, parts: dir[:i+1]}.sftp())
	}
	partial := program.sftp() + ".partial"
	fmt.Fprintf(&b, "put %s %s\n", sshx.SFTPQuote(filepath.ToSlash(bin)), partial)
	fmt.Fprintf(&b, "rename %s %s\n", partial, program.sftp())
	return b.String()
}

// windowsDir is a path on a Windows machine: relative to the home
// directory, as .trizano, or absolute, as C:/trizano.
type windowsDir struct {
	// drive is like "C:" for an absolute path, empty for a relative one.
	drive string
	parts []string
}

var (
	// windowsWord is a name in a path that passes cmd.exe, PowerShell and
	// sftp unquoted.
	windowsWord = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	driveLetter = regexp.MustCompile(`^[A-Za-z]:`)
)

// parseWindowsDir reads --remote-dir for a Windows machine, with either
// slash.
func parseWindowsDir(s string) (windowsDir, error) {
	rest := strings.ReplaceAll(strings.TrimPrefix(s, "~/"), `\`, "/")
	var d windowsDir
	switch {
	case driveLetter.MatchString(rest):
		d.drive, rest = strings.ToUpper(rest[:2]), rest[2:]
	case strings.HasPrefix(rest, "/"):
		return windowsDir{}, fmt.Errorf(l10n.T("On Windows machines, --remote-dir %q must be relative to the home directory or an absolute path with a drive letter, like C:/…"), s)
	}
	for _, part := range strings.Split(rest, "/") {
		if part == "" {
			continue
		}
		if !windowsWord.MatchString(part) {
			return windowsDir{}, fmt.Errorf(l10n.T("On Windows machines, --remote-dir %q may only use letters, digits and ._-"), s)
		}
		d.parts = append(d.parts, part)
	}
	return d, nil
}

func (d windowsDir) join(elems ...string) windowsDir {
	return windowsDir{drive: d.drive, parts: append(append([]string{}, d.parts...), elems...)}
}

// sftp is the path as Win32-OpenSSH's sftp-server takes it: relative, or
// /C:/trizano.
func (d windowsDir) sftp() string {
	if d.drive == "" {
		return strings.Join(d.parts, "/")
	}
	return "/" + d.drive + "/" + strings.Join(d.parts, "/")
}

// cmd is the path as cmd.exe and PowerShell take it on a command line:
// .\.trizano\... (PowerShell runs no program by a bare relative name, and
// reads .trizano as a number), or C:\trizano\... .
func (d windowsDir) cmd() string {
	if d.drive == "" {
		return `.\` + strings.Join(d.parts, `\`)
	}
	return d.drive + `\` + strings.Join(d.parts, `\`)
}
