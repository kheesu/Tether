package sysproc

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The test binary doubles as the processes the tests start: "parent"
// starts a "child" and prints its pid, then waits, or with SYSPROC_ORPHAN
// exits at once.
func TestMain(m *testing.M) {
	switch os.Getenv("SYSPROC_HELPER") {
	case "detacher":
		// As `tether-node attach` starts the daemon.
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "SYSPROC_HELPER=child")
		if err := SetDetached(child); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(child.Process.Pid)
		os.Exit(0)
	case "parent":
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "SYSPROC_HELPER=child")
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(child.Process.Pid)
		if os.Getenv("SYSPROC_ORPHAN") == "" {
			time.Sleep(time.Minute)
		}
		os.Exit(0)
	case "child":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// startFamily starts a parent that started a child, in a Group, and
// returns the group and the child's pid.
func startFamily(t *testing.T, orphan bool) (*Group, uint32) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "SYSPROC_HELPER=parent")
	if orphan {
		cmd.Env = append(cmd.Env, "SYSPROC_ORPHAN=1")
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	g, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("child pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	return g, uint32(pid)
}

// gone waits a little for process pid to end and reports whether it did.
func gone(pid uint32) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, 5000)
	return ev == windows.WAIT_OBJECT_0
}

func TestWindowsGroupKillEndsItsProcesses(t *testing.T) {
	g, child := startFamily(t, false)
	g.Kill()
	if err := g.Wait(); err == nil {
		t.Error("a killed parent exited cleanly")
	}
	if !gone(child) {
		t.Fatal("the child outlived its group")
	}
}

// A command that exits leaves no process behind: its job closes.
func TestWindowsGroupWaitEndsLeftovers(t *testing.T) {
	g, child := startFamily(t, true)
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	if !gone(child) {
		t.Fatal("the child outlived its parent's group")
	}
	// The job is closed: ending it again does nothing.
	g.Kill()
}

// A detached process started from a group, as the hub's `attach` starts the
// node daemon, breaks away from the group's job and outlives it, here in the
// job of a GitHub Actions step, which refuses breakaway itself.
func TestWindowsDetachedLeavesGroup(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "SYSPROC_HELPER=detacher")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	g, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	if err := g.Wait(); err != nil {
		t.Fatalf("detacher: %v %s", err, stderr.String())
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatalf("the detached process is gone: %v", err)
	}
	defer windows.CloseHandle(h)
	if ev, _ := windows.WaitForSingleObject(h, 1000); ev != uint32(windows.WAIT_TIMEOUT) {
		t.Fatal("the detached process ended with its group")
	}
	windows.TerminateProcess(h, 0)
}

func TestWindowsBreakaway(t *testing.T) {
	const kill, ok, silent = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE, windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK, windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	for _, tc := range []struct {
		name   string
		inJob  bool
		limits uint32
		flags  uint32
		fails  bool
	}{
		{"no job", false, 0, 0, false},
		// A GitHub Actions step: refuses breakaway, kills nothing.
		{"job that keeps its processes", true, 0, 0, false},
		// A Win32-OpenSSH session (0x2800).
		{"OpenSSH session", true, kill | ok, windows.CREATE_BREAKAWAY_FROM_JOB, false},
		{"silent breakaway", true, kill | silent, 0, false},
		{"no way out", true, kill, 0, true},
	} {
		flags, err := breakaway(tc.inJob, tc.limits)
		if flags != tc.flags || (err != nil) != tc.fails {
			t.Errorf("%s: flags %#x, %v", tc.name, flags, err)
		}
	}
}

// The daemon is started from a GitHub Actions step, whose job keeps its
// processes when closed: it needs no breakaway, which that job refuses.
func TestWindowsSetDetachedInStep(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	if err := SetDetached(cmd); err != nil {
		t.Fatal(err)
	}
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_BREAKAWAY_FROM_JOB != 0 && os.Getenv("GITHUB_ACTIONS") == "true" {
		t.Error("breaks away from the step's job, which refuses it")
	}
}

func TestWindowsBatchArgs(t *testing.T) {
	batch := func(args ...string) *exec.Cmd {
		return &exec.Cmd{Path: `C:\Users\me\AppData\Roaming\npm\claude.CMD`, Args: append([]string{"claude"}, args...)}
	}
	for _, args := range [][]string{
		{"-p", "--settings", `{"fastMode":true}`, "--model", "claude-opus-4-1[1m]"},
		{"--resume", "0b6f2f7e-6f0e-4d1e-9a52-6b7c0b0d6b1a"},
		{"a b&c"},
		// Escaped as x\"&calc&\"y: cmd.exe takes the & to be in quotes.
		{`x"&calc&"y`},
	} {
		if err := CheckBatchArgs(batch(args...)); err != nil {
			t.Errorf("refused %q: %v", args, err)
		}
	}
	// a\"\"&calc: the second quote ends what the first began.
	for _, arg := range []string{"%PATH%", "a&b", `a""&calc`, "a|b", "a>b", "a^b", "line\nbreak"} {
		if err := CheckBatchArgs(batch(arg)); err == nil {
			t.Errorf("passed %q to cmd.exe", arg)
		}
	}
	program := &exec.Cmd{Path: `C:\tools\codex.exe`, Args: []string{"codex", "%PATH%&"}}
	if err := CheckBatchArgs(program); err != nil {
		t.Errorf("checked a program's arguments: %v", err)
	}
}
