package terminal

import (
	"bytes"
	"os/exec"
	"testing"
	"time"
)

// reader collects a pty's output in the background until io.EOF.
type reader struct {
	chunks chan []byte
	eof    chan struct{}
	seen   []byte
}

func read(p ptyProcess) *reader {
	r := &reader{chunks: make(chan []byte, 64), eof: make(chan struct{})}
	go func() {
		defer close(r.eof)
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				r.chunks <- bytes.Clone(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	return r
}

// until waits for want in the output.
func (r *reader) until(t *testing.T, want string) {
	t.Helper()
	for deadline := time.After(20 * time.Second); !bytes.Contains(r.seen, []byte(want)); {
		select {
		case chunk := <-r.chunks:
			r.seen = append(r.seen, chunk...)
		case <-deadline:
			t.Fatalf("no %q in %q", want, r.seen)
		}
	}
}

// end waits for the output to end, which it does once the program exited.
func (r *reader) end(t *testing.T) {
	t.Helper()
	for deadline := time.After(20 * time.Second); ; {
		select {
		case chunk := <-r.chunks:
			r.seen = append(r.seen, chunk...)
		case <-r.eof:
			return
		case <-deadline:
			t.Fatalf("the output did not end: %q", r.seen)
		}
	}
}

func start(t *testing.T, args ...string) ptyProcess {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = t.TempDir()
	p, err := startPTY(cmd, size{Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A program's output ends after it exits, with its exit code.
func TestWindowsConPTYRunsProgram(t *testing.T) {
	p := start(t, "cmd.exe", "/c", "echo", "conpty-hello")
	r := read(p)
	r.until(t, "conpty-hello")
	r.end(t)
	if code := p.Wait(); code != 0 {
		t.Errorf("exit code %d", code)
	}
	p.Close()

	p = start(t, "cmd.exe", "/c", "exit", "3")
	read(p).end(t)
	if code := p.Wait(); code != 3 {
		t.Errorf("exit code %d, want 3", code)
	}
	p.Close()
}

// What is typed reaches the program, Enter being a carriage return.
func TestWindowsConPTYInput(t *testing.T) {
	p := start(t, "cmd.exe")
	r := read(p)
	if _, err := p.Write([]byte("set /a 40+2+100000\r")); err != nil {
		t.Fatal(err)
	}
	r.until(t, "100042")
	if err := p.Resize(size{Cols: 60, Rows: 20}); err != nil {
		t.Fatal(err)
	}
	p.Write([]byte("exit 5\r"))
	r.end(t)
	if code := p.Wait(); code != 5 {
		t.Errorf("exit code %d, want 5", code)
	}
	p.Close()
	// A closed console is not resized.
	if err := p.Resize(size{Cols: 80, Rows: 24}); err != nil {
		t.Errorf("resize after exit: %v", err)
	}
}

// Hanging up closes the console; a shell that stays all the same ends
// with Kill, as Terminal.hangUp does after its grace.
func TestWindowsConPTYHangUp(t *testing.T) {
	p := start(t, "cmd.exe")
	r := read(p)
	r.until(t, ">")
	if p.HangUp() {
		t.Fatal("a running shell reported exited")
	}
	select {
	case <-r.eof:
	case <-time.After(killGrace):
		p.Kill()
	}
	r.end(t)
	p.Wait()
	if !p.HangUp() {
		t.Error("an exited shell reported running")
	}
	p.Close()
}

// Kill ends the program and what it started.
func TestWindowsConPTYKill(t *testing.T) {
	p := start(t, "cmd.exe", "/c", "ping", "-n", "60", "127.0.0.1")
	r := read(p)
	r.until(t, "127.0.0.1")
	p.Kill()
	r.end(t)
	p.Wait()
	p.Close()
}

// A terminal of the manager runs the default shell, PowerShell on the
// runner, and types a script into it.
func TestWindowsScriptTerminal(t *testing.T) {
	var evs events
	m := NewManager(evs.publish)
	t.Cleanup(m.Close)
	sh, err := resolveShell(probeShells(), "")
	if err != nil || (sh.ID != "pwsh" && sh.ID != "powershell") {
		t.Skipf("no PowerShell: %+v (%v)", sh, err)
	}
	created, err := m.Create(Spec{Workspace: "workspaces/w", Dir: t.TempDir(), Command: "[string]::Concat('tether-', 6*7)"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Shell != "pwsh" && created.Shell != "powershell" {
		t.Errorf("shell %q", created.Shell)
	}
	if created.Title != "PowerShell" && created.Title != "Windows PowerShell" {
		t.Errorf("title %q", created.Title)
	}
	term, err := m.Get(created.Name)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, out, detach := term.Attach()
	defer detach()
	seen := snapshot
	for deadline := time.After(30 * time.Second); !bytes.Contains(seen, []byte("tether-42")); {
		select {
		case chunk := <-out:
			seen = append(seen, chunk...)
		case <-deadline:
			t.Fatalf("no script output in %q", seen)
		}
	}
	if err := m.Kill(created.Name); err != nil {
		t.Fatal(err)
	}
}
