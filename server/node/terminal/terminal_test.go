package terminal

import (
	"bytes"
	"sync"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// events collects what a manager publishes.
type events struct {
	mu   sync.Mutex
	list []*nodev1.Event
}

func (e *events) publish(ev *nodev1.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = append(e.list, ev)
}

func (e *events) last() *nodev1.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.list[len(e.list)-1]
}

func newManager(t *testing.T) (*Manager, *events) {
	t.Setenv("SHELL", "/bin/sh")
	var evs events
	m := NewManager(evs.publish)
	t.Cleanup(m.Close)
	return m, &evs
}

func TestScriptTerminal(t *testing.T) {
	m, _ := newManager(t)
	// Bash's line editor shows the line it reads, so the tty must not have
	// echoed it already.
	t.Setenv("SHELL", "/bin/bash")
	script := &nodev1.ProjectScript{Id: "s1", Name: "回答", Command: "echo tether-$((6*7))"}
	created, err := m.Create(Spec{Workspace: "workspaces/w", Dir: t.TempDir(), Script: script})
	if err != nil {
		t.Fatal(err)
	}
	if created.Script != "s1" || created.Title != "回答" {
		t.Errorf("terminal %v", created)
	}
	term, err := m.Get(created.Name)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, out, detach := term.Attach()
	defer detach()
	// The echoed line holds the command, not its output.
	seen := snapshot
	deadline := time.After(10 * time.Second)
	for !bytes.Contains(seen, []byte("tether-42")) {
		select {
		case chunk := <-out:
			seen = append(seen, chunk...)
		case <-deadline:
			t.Fatalf("no script output in %q", seen)
		}
	}
	if n := bytes.Count(seen, []byte("echo tether-")); n != 1 {
		t.Errorf("the command shows %d times in %q", n, seen)
	}
	if exited, _ := term.Exited(); exited {
		t.Error("the shell exited with its script")
	}
}

func TestRename(t *testing.T) {
	m, evs := newManager(t)
	created, err := m.Create(Spec{Workspace: "workspaces/w", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := m.Rename(created.Name, "构建")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Title != "构建" {
		t.Errorf("renamed %v", renamed)
	}
	if got := evs.last().GetTerminal().GetTerminal(); got.GetName() != created.Name || got.GetTitle() != "构建" {
		t.Errorf("published %v", got)
	}
	if list := m.List(); list[0].Title != "构建" {
		t.Errorf("listed %v", list)
	}
	if _, err := m.Rename(created.Name, ""); err == nil {
		t.Error("an empty title was taken")
	}
}

// TestKillWithDetachedChild kills a terminal whose shell left a process
// running outside its process group, as "(server &)" does. That process
// holds the pty open, which Kill does not wait for beyond its grace.
func TestKillWithDetachedChild(t *testing.T) {
	t.Setenv("SHELL", "/bin/bash")
	var evs events
	m := NewManager(evs.publish) // no tmux: a shell on a pty of its own
	created, err := m.Create(Spec{Workspace: "workspaces/w", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	term, _ := m.Get(created.Name)
	_, out, detach := term.Attach()
	defer detach()
	// A server left running in the background, as people do.
	term.Write([]byte("(sleep 20 &) ; echo started-$((6*7))\n"))
	var seen []byte
	for deadline := time.After(10 * time.Second); !bytes.Contains(seen, []byte("started-42")); {
		select {
		case chunk := <-out:
			seen = append(seen, chunk...)
		case <-deadline:
			t.Fatalf("no output: %q", seen)
		}
	}

	killed := make(chan error, 1)
	go func() { killed <- m.Kill(created.Name) }()
	select {
	case err := <-killed:
		if err != nil || evs.last().GetTerminalRemoved().GetName() != created.Name {
			t.Errorf("Kill: %v, then published %v", err, evs.last())
		}
	case <-time.After(3 * killGrace):
		t.Errorf("Kill still waits %s later", 3*killGrace)
	}
}
