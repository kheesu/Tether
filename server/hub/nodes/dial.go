package nodes

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/1molchuan/trizano/server/internal/buildid"
	"github.com/1molchuan/trizano/server/internal/sysproc"
	"github.com/1molchuan/trizano/server/internal/version"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Link is a byte stream to a node daemon, attached by a program of a known build.
type Link struct {
	net.Conn
	// Build of the node program that attached; the daemon may run an older one.
	Build string
	// Version of the node program that attached (the hub's version.Version).
	Version string
}

// Dialer reaches a node daemon, installing or starting it as needed.
type Dialer interface {
	// Dial reports what it is doing through phase.
	Dial(ctx context.Context, phase func(string)) (*Link, error)
	// Transport describes the route for people, e.g. "local" or "ssh vps-hk".
	Transport() string
	// Reset drops what the dialer keeps between links, like ssh's master
	// connection, so the Dial after a link broke starts afresh.
	Reset()
}

// LocalDialer runs the node program on the hub's own machine.
type LocalDialer struct {
	Bin string
	// Root is the node's state directory; the program's default when empty.
	Root string
}

func (d LocalDialer) Transport() string { return "local" }

// Reset does nothing: a local link keeps nothing that could go stale.
func (d LocalDialer) Reset() {}

func (d LocalDialer) Dial(ctx context.Context, phase func(string)) (*Link, error) {
	build, err := buildid.Of(d.Bin)
	if err != nil {
		return nil, err
	}
	args := []string{"attach"}
	if d.Root != "" {
		args = append(args, "--root", d.Root)
	}
	phase(l10n.T("Starting node"))
	conn, err := attachCommand(exec.Command(d.Bin, args...))
	if err != nil {
		return nil, err
	}
	return &Link{Conn: conn, Build: build, Version: version.Version}, nil
}

// attachCommand starts cmd, whose stdio is attached to a node daemon:
// `trizano-h3 attach`, locally, over ssh or in WSL.
func attachCommand(cmd *exec.Cmd) (net.Conn, error) {
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		stdinR.Close()
		stdinW.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout = stdinR, stdoutW
	stderr := &strings.Builder{}
	cmd.Stderr = stderr
	group, err := sysproc.Start(cmd)
	stdinR.Close()
	stdoutW.Close()
	if err != nil {
		stdinW.Close()
		stdoutR.Close()
		return nil, err
	}
	c := &stdioConn{group: group, r: stdoutR, w: stdinW, stderr: stderr, exited: make(chan struct{})}
	go func() {
		c.waitErr = group.Wait()
		close(c.exited)
	}()
	return c, nil
}

// stdioConn is a net.Conn over a child process's stdout and stdin.
type stdioConn struct {
	group   *sysproc.Group
	r       *os.File
	w       *os.File
	stderr  *strings.Builder
	exited  chan struct{}
	waitErr error
}

func (c *stdioConn) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	if err != nil {
		err = c.explain(err)
	}
	return n, err
}

func (c *stdioConn) Write(b []byte) (int, error) { return c.w.Write(b) }

// explain turns a read failure into the reason the command ended, once it has.
func (c *stdioConn) explain(err error) error {
	select {
	case <-c.exited:
	case <-time.After(time.Second):
		return err
	}
	// The remote's stderr may be in a legacy code page; a proto string must
	// be UTF-8.
	if msg := strings.ToValidUTF8(strings.TrimSpace(c.stderr.String()), "\uFFFD"); msg != "" {
		return errors.New(msg)
	}
	if c.waitErr != nil {
		return c.waitErr
	}
	return err
}

func (c *stdioConn) Close() error {
	c.w.Close()
	c.r.Close()
	c.group.Terminate()
	<-c.exited
	return nil
}

func (c *stdioConn) LocalAddr() net.Addr  { return stdioAddr{} }
func (c *stdioConn) RemoteAddr() net.Addr { return stdioAddr{} }
func (c *stdioConn) SetDeadline(t time.Time) error {
	return errors.Join(c.r.SetDeadline(t), c.w.SetDeadline(t))
}
func (c *stdioConn) SetReadDeadline(t time.Time) error  { return c.r.SetReadDeadline(t) }
func (c *stdioConn) SetWriteDeadline(t time.Time) error { return c.w.SetWriteDeadline(t) }

type stdioAddr struct{}

func (stdioAddr) Network() string { return "stdio" }
func (stdioAddr) String() string  { return "stdio" }
