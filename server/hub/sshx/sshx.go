// Package sshx runs commands on other machines with the system's OpenSSH
// client, so the user's ssh config, agent and keys apply unchanged.
package sshx

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/kheesu/tether/server/internal/sockpath"
)

// multiplex tells whether ssh shares one master connection per host.
// Win32-OpenSSH, the ssh of a hub on Windows, cannot: ControlMaster fails
// there.
var multiplex = runtime.GOOS != "windows"

// Client builds ssh invocations that share one master connection per host
// where ssh can.
type Client struct {
	// ConfigFile replaces ~/.ssh/config when set (ssh -F).
	ConfigFile string
	// ControlDir holds the master connections' sockets unless its path is
	// too long for them (sockpath.Dir).
	ControlDir string
}

// controlPath is the socket of host's master connection. Its name is 16 hex
// digits of host rather than ssh's 40-digit %C, and ssh first binds it with
// "." and 16 random characters appended.
func (c *Client) controlPath(host string) string {
	sum := sha256.Sum256([]byte(host))
	return filepath.Join(sockpath.Dir(c.ControlDir, 16+17), hex.EncodeToString(sum[:8]))
}

// Args returns the ssh arguments that run remoteCommand on host. ssh hands
// remoteCommand to the remote user's shell.
func (c *Client) Args(host, remoteCommand string) []string {
	return append(append([]string{"-T"}, c.options(host)...), "--", host, remoteCommand)
}

// options are the options ssh and sftp share.
func (c *Client) options(host string) []string {
	var args []string
	if c.ConfigFile != "" {
		args = append(args, "-F", c.ConfigFile)
	}
	args = append(args,
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
	)
	if multiplex {
		args = append(args,
			"-o", "ControlMaster=auto",
			"-o", "ControlPath="+c.controlPath(host),
			"-o", "ControlPersist=10m",
		)
	}
	return args
}

// Command returns the ssh command that runs remoteCommand on host.
func (c *Client) Command(ctx context.Context, host, remoteCommand string) (*exec.Cmd, error) {
	if err := c.prepare(host); err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, "ssh", c.Args(host, remoteCommand)...), nil
}

// TTYCommand returns the ssh command line, ssh first, that runs
// remoteCommand on host with a terminal: run it on a local pty and the
// remote side sees that pty's size and keys.
func (c *Client) TTYCommand(host, remoteCommand string) ([]string, error) {
	if err := c.prepare(host); err != nil {
		return nil, err
	}
	return append(append([]string{"ssh", "-tt"}, c.options(host)...), "--", host, remoteCommand), nil
}

// ForwardCommand returns the ssh command that forwards the loopback port
// local here to the loopback port remote on host until it is stopped. It
// has a connection of its own: a forward made through a shared master
// would end with that master.
func (c *Client) ForwardCommand(ctx context.Context, host string, local, remote uint32) (*exec.Cmd, error) {
	if err := c.prepare(host); err != nil {
		return nil, err
	}
	args := []string{"-N", "-o", "ExitOnForwardFailure=yes", "-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", local, remote)}
	if c.ConfigFile != "" {
		args = append(args, "-F", c.ConfigFile)
	}
	args = append(args,
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-o", "ControlPath=none",
		"--", host)
	return exec.CommandContext(ctx, "ssh", args...), nil
}

// Subsystem returns the ssh command that starts subsystem name, e.g. "sftp",
// on host; its stdin and stdout are the subsystem's.
func (c *Client) Subsystem(ctx context.Context, host, name string) (*exec.Cmd, error) {
	if err := c.prepare(host); err != nil {
		return nil, err
	}
	args := append(append([]string{"-T", "-s"}, c.options(host)...), "--", host, name)
	return exec.CommandContext(ctx, "ssh", args...), nil
}

// prepare rejects a host ssh would read as an option and makes the directory
// of host's master connection socket.
func (c *Client) prepare(host string) error {
	if strings.HasPrefix(strings.TrimSpace(host), "-") {
		return fmt.Errorf("invalid ssh host %q", host)
	}
	if multiplex {
		return os.MkdirAll(filepath.Dir(c.controlPath(host)), 0o700)
	}
	return nil
}

// Run runs remoteCommand on host with stdin and returns its stdout. A failure
// carries what the command or ssh wrote to stderr.
func (c *Client) Run(ctx context.Context, host, remoteCommand string, stdin io.Reader) ([]byte, error) {
	cmd, err := c.Command(ctx, host, remoteCommand)
	if err != nil {
		return nil, err
	}
	return Output(cmd, stdin, "ssh "+host)
}

// SFTP runs the sftp commands of batch on host, stopping at the first that
// fails, except those prefixed with "-".
func (c *Client) SFTP(ctx context.Context, host, batch string) error {
	if strings.HasPrefix(strings.TrimSpace(host), "-") {
		return fmt.Errorf("invalid ssh host %q", host)
	}
	if multiplex {
		if err := os.MkdirAll(filepath.Dir(c.controlPath(host)), 0o700); err != nil {
			return err
		}
	}
	args := append(append([]string{"-b", "-"}, c.options(host)...), "--", host)
	_, err := Output(exec.CommandContext(ctx, "sftp", args...), strings.NewReader(batch), "sftp "+host)
	return err
}

// SFTPQuote makes s one argument of an sftp command, which splits at
// spaces and takes \\ and \" as escapes inside double quotes.
func SFTPQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Output runs cmd, which reaches another machine as what says, e.g.
// "ssh vps-hk", with stdin and returns its stdout. A failure is an *Error.
func Output(cmd *exec.Cmd, stdin io.Reader, what string) ([]byte, error) {
	cmd.Stdin = stdin
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// Whatever the remote wrote may be in its legacy code page, like
		// GBK on a Chinese Windows; a proto string must be UTF-8.
		return nil, &Error{What: what, Stderr: strings.ToValidUTF8(strings.TrimSpace(stderr.String()), "\uFFFD"), Err: err}
	}
	return out, nil
}

// Error is a remote command that failed.
type Error struct {
	// What reached the machine, e.g. "ssh vps-hk".
	What string
	// Stderr is what the command, ssh or wsl.exe wrote to stderr, as UTF-8.
	Stderr string
	// Err is how the command ended: an *exec.ExitError with its exit
	// status once it ran.
	Err error
}

func (e *Error) Error() string {
	if e.Stderr != "" {
		return e.What + ": " + e.Stderr
	}
	return e.What + ": " + e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

// CloseMaster ends the master connection to host, if there is one.
func (c *Client) CloseMaster(host string) {
	if !multiplex {
		return
	}
	args := []string{}
	if c.ConfigFile != "" {
		args = append(args, "-F", c.ConfigFile)
	}
	args = append(args, "-o", "ControlPath="+c.controlPath(host), "-O", "exit", "--", host)
	// Fails when no master is running, which leaves nothing to close.
	exec.Command("ssh", args...).Run()
}

// Quote makes s one word for a POSIX shell. A leading "~/" stays unquoted so
// the remote shell expands it.
func Quote(s string) string {
	if rest, ok := strings.CutPrefix(s, "~/"); ok {
		return "~/" + Quote(rest)
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Host is an entry of an ssh config.
type Host struct {
	Alias    string
	HostName string
	User     string
	Port     string
}

// ConfigHosts lists the concrete Host entries of an ssh config file and the
// files it includes; patterns with wildcards or negations are left out.
func ConfigHosts(path string) ([]Host, error) {
	var hosts []Host
	if err := readConfig(path, filepath.Dir(path), &hosts); err != nil {
		return nil, err
	}
	return hosts, nil
}

func readConfig(path, sshDir string, hosts *[]Host) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var current []int // indexes into hosts of the block being read
	scanner := bufio.NewScanner(f)
	for first := true; scanner.Scan(); first = false {
		line := scanner.Text()
		if first {
			// Windows editors may start the file with a byte order mark.
			line = strings.TrimPrefix(line, "\uFEFF")
		}
		key, value, ok := configLine(strings.ToValidUTF8(line, "\uFFFD"))
		if !ok {
			continue
		}
		switch key {
		case "include":
			for _, pattern := range strings.Fields(value) {
				if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(sshDir, strings.TrimPrefix(pattern, "~/.ssh/"))
				}
				matches, _ := filepath.Glob(pattern)
				for _, m := range matches {
					if err := readConfig(m, sshDir, hosts); err != nil {
						return err
					}
				}
			}
		case "host":
			current = current[:0]
			for _, alias := range strings.Fields(value) {
				if strings.ContainsAny(alias, "*?!") || slices.ContainsFunc(*hosts, func(h Host) bool { return h.Alias == alias }) {
					continue
				}
				*hosts = append(*hosts, Host{Alias: alias})
				current = append(current, len(*hosts)-1)
			}
		case "match":
			current = current[:0]
		case "hostname", "user", "port":
			for _, i := range current {
				h := &(*hosts)[i]
				switch key {
				case "hostname":
					h.HostName = value
				case "user":
					h.User = value
				case "port":
					h.Port = value
				}
			}
		}
	}
	return scanner.Err()
}

// configLine splits "Key value" or "Key=value", lowercasing the key.
func configLine(line string) (key, value string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return "", "", false
	}
	key = strings.ToLower(line[:i])
	value = strings.Trim(strings.TrimSpace(line[i:]), "= \t\"")
	return key, value, true
}
