package terminal

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/store"
)

func TestOSCScanner(t *testing.T) {
	sc := newOSCScanner()

	// Split OSC 7501 across two chunks.
	u := sc.Feed([]byte("hello \x1b]7501;wait"))
	if u.hasAttention || u.hasBusy {
		t.Fatalf("partial OSC should not emit: %+v", u)
	}
	u = sc.Feed([]byte("ing:Approve git push\x07world"))
	if !u.hasAttention || !u.attention || u.reason != "Approve git push" {
		t.Fatalf("OSC 7501 waiting = %+v", u)
	}

	// OSC 133;C (busy) then 133;D (done).
	u = sc.Feed([]byte("\x1b]133;C\x1b\\"))
	if !u.hasBusy || !u.busy {
		t.Fatalf("OSC 133;C = %+v", u)
	}
	u = sc.Feed([]byte("\x1b]133;D;0\x07"))
	if !u.hasBusy || u.busy {
		t.Fatalf("OSC 133;D = %+v", u)
	}

	// OSC 9 notification (ignoring ConEmu progress 9;4;...).
	u = sc.Feed([]byte("\x1b]9;4;1;50\x07"))
	if u.hasAttention {
		t.Fatalf("OSC 9;4 progress should be ignored: %+v", u)
	}
	u = sc.Feed([]byte("\x1b]9;Build finished\x07"))
	if !u.hasAttention || !u.attention || u.reason != "Build finished" {
		t.Fatalf("OSC 9 = %+v", u)
	}

	// OSC 777 notify.
	u = sc.Feed([]byte("\x1b]777;notify;OpenCode;Need approval\x07"))
	if !u.hasAttention || !u.attention || u.reason != "Need approval" {
		t.Fatalf("OSC 777 = %+v", u)
	}

	// The reason reaches a proto string: a long one is cut between
	// characters, and bytes in a legacy code page are replaced.
	u = sc.Feed([]byte("\x1b]9;" + strings.Repeat("需", 41) + "\x07"))
	if !utf8.ValidString(u.reason) || u.reason != strings.Repeat("需", 40) {
		t.Fatalf("long OSC 9 reason %q", u.reason)
	}
	u = sc.Feed([]byte("\x1b]9;\xd0\xe8\xd2\xaa\x07"))
	if !u.hasAttention || !utf8.ValidString(u.reason) {
		t.Fatalf("GBK OSC 9 reason %q", u.reason)
	}
}

func TestTmuxPersistenceAcrossRestart(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sock := filepath.Join(dir, "tmux.sock")
	m1 := NewManager(func(*nodev1.Event) {})
	m1.EnablePersistence(st, sock)

	created, err := m1.Create(Spec{Workspace: "workspaces/w", Dir: dir, Docked: true})
	if err != nil {
		t.Fatal(err)
	}
	if !created.Persistent {
		t.Fatalf("expected persistent tmux terminal")
	}
	if _, err := m1.Rename(created.Name, "构建"); err != nil {
		t.Fatal(err)
	}
	// Simulate daemon hot-upgrade: Close detaches without killing tmux session.
	m1.Close()

	// Fresh manager restores the surviving tmux session.
	m2 := NewManager(func(*nodev1.Event) {})
	m2.EnablePersistence(st, sock)
	defer m2.Close()

	list := m2.List()
	if len(list) != 1 || list[0].Name != created.Name || !list[0].Persistent || list[0].State != nodev1.TerminalState_TERMINAL_STATE_RUNNING ||
		!list[0].Docked || list[0].Title != "构建" {
		t.Fatalf("restored terminals = %+v, want %s running persistent docked titled 构建", list, created.Name)
	}

	// Explicit Kill removes the tmux session and SQLite record.
	if err := m2.Kill(created.Name); err != nil {
		t.Fatal(err)
	}
	saved, err := st.Terminals()
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 0 {
		t.Fatalf("expected 0 persisted terminals after Kill, got %d", len(saved))
	}
}
