// Package target is where a workspace's files and commands live. An agent
// may run on the hub while its target is another machine: the target runs
// the agent's commands and holds the files it reads and writes.
//
// Paths given to a target are absolute and in the target's own form; a
// remote target over ssh takes POSIX paths.
package target

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os/exec"
)

// Target runs commands and serves files on one machine.
type Target interface {
	// ID names the target: "local", "ssh:<host>".
	ID() string
	// Start runs spec.Argv and returns once it is running.
	Start(ctx context.Context, spec ExecSpec) (Proc, error)
	FS() FS
	// Close releases connections; a closed target may not be used again.
	Close() error
}

// ExecSpec is a command for a target to run.
type ExecSpec struct {
	// Argv is the program and its arguments; Argv[0] is looked up in PATH.
	Argv []string
	// Dir is the working directory; empty means the target's default (the
	// login directory for ssh).
	Dir string
	// Env are KEY=VALUE pairs added to the target's environment.
	Env []string
	// Stdin, Stdout and Stderr are as for exec.Cmd; nil means none.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Proc is a running command and every process it started.
type Proc interface {
	// Wait waits for the command to exit. A non-zero exit is an error for
	// which ExitCode tells the status.
	Wait() error
	// Terminate asks the whole process group to stop; Kill makes it.
	Terminate() error
	Kill() error
}

// FS is a target's file system.
type FS interface {
	// Stat follows symbolic links; Lstat does not.
	Stat(ctx context.Context, name string) (fs.FileInfo, error)
	Lstat(ctx context.Context, name string) (fs.FileInfo, error)
	// ReadDir lists a directory, sorted by name.
	ReadDir(ctx context.Context, name string) ([]fs.FileInfo, error)
	// ReadFile reads a file of at most limit bytes; a larger one is
	// ErrTooLarge. limit <= 0 means no limit.
	ReadFile(ctx context.Context, name string, limit int64) ([]byte, error)
	// WriteFile replaces name atomically (a temporary file renamed over
	// it). An existing file keeps its mode; a new one gets perm.
	WriteFile(ctx context.Context, name string, data []byte, perm fs.FileMode) error
	MkdirAll(ctx context.Context, name string, perm fs.FileMode) error
	// Remove removes a file or an empty directory.
	Remove(ctx context.Context, name string) error
	// Rename replaces newname if it exists.
	Rename(ctx context.Context, oldname, newname string) error
}

// ErrTooLarge is a file over ReadFile's limit.
var ErrTooLarge = errors.New("file is too large")

// ExitCode is the exit status a Proc's Wait error carries, 0 for nil, and -1
// when the command did not exit by itself (it failed to start, was killed,
// or the connection to the target broke).
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

// Result is what Run collects.
type Result struct {
	Stdout, Stderr []byte
	// Code is the exit status, see ExitCode.
	Code int
}

// Run runs spec to its end and collects its output; spec's Stdout and
// Stderr are replaced. The error is nil when the command ran and exited,
// whatever its status, unless ctx ended first.
func Run(ctx context.Context, t Target, spec ExecSpec) (Result, error) {
	var stdout, stderr bytes.Buffer
	spec.Stdout, spec.Stderr = &stdout, &stderr
	p, err := t.Start(ctx, spec)
	if err != nil {
		return Result{}, err
	}
	err = p.Wait()
	r := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Code: ExitCode(err)}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if r.Code >= 0 {
		err = nil
	}
	return r, err
}
