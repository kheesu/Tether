//go:build windows

package sysproc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// LockExclusive acquires a non-blocking exclusive lock on f.
// It returns (false, nil) when another process already holds the lock.
func LockExclusive(f *os.File) (bool, error) {
	var ol windows.Overlapped
	err := windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0,
		1,
		0,
		&ol,
	)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return false, err
}

// Job is a job object that ends the processes in it, and those they start,
// once it is terminated or closed: Windows has no process groups to signal.
// Like the job Win32-OpenSSH puts a session in, it lets a process started
// with CREATE_BREAKAWAY_FROM_JOB leave: the node daemon, which `attach`
// starts to outlive it (SetDetached).
type Job struct {
	mu sync.Mutex
	// h is 0 once closed: a closed handle's value may name another object.
	h windows.Handle
}

// NewJob creates a job object that kills its processes when closed and lets
// them start processes that break away.
func NewJob() (*Job, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return &Job{h: h}, nil
}

// Assign puts the process into the job.
func (j *Job) Assign(process windows.Handle) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return windows.AssignProcessToJobObject(j.h, process)
}

// Terminate ends every process in the job.
func (j *Job) Terminate() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.h != 0 {
		windows.TerminateJobObject(j.h, 1)
	}
}

// Close closes the job, which ends the processes still in it.
func (j *Job) Close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.h != 0 {
		windows.CloseHandle(j.h)
		j.h = 0
	}
}

// Group is a started command and the processes it starts, held in a job.
type Group struct {
	cmd *exec.Cmd
	job *Job
}

// Start starts cmd in a job of its own. It starts suspended and runs once
// in the job, so no process it starts escapes the job. A batch file is
// refused arguments cmd.exe would read differently (CheckBatchArgs).
func Start(cmd *exec.Cmd) (*Group, error) {
	if err := CheckBatchArgs(cmd); err != nil {
		return nil, err
	}
	job, err := NewJob()
	if err != nil {
		return nil, err
	}
	// A console program started by the daemon, which owns a console without
	// a window, shares it and opens no window of its own.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_SUSPENDED}
	if err := cmd.Start(); err != nil {
		job.Close()
		return nil, err
	}
	var adopt error
	err = cmd.Process.WithHandle(func(h uintptr) {
		if adopt = job.Assign(windows.Handle(h)); adopt == nil {
			adopt = resume(uint32(cmd.Process.Pid))
		}
	})
	if err = errors.Join(err, adopt); err != nil {
		// A suspended process ends at once; Wait releases its pipes.
		cmd.Process.Kill()
		cmd.Wait()
		job.Close()
		return nil, fmt.Errorf("start %s in a job: %w", cmd.Path, err)
	}
	return &Group{cmd: cmd, job: job}, nil
}

// resume resumes the threads of the suspended process pid: os/exec closes
// the handle of its main thread before returning.
func resume(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	resumed := false
	for err = windows.Thread32First(snap, &entry); err == nil; err = windows.Thread32Next(snap, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(thread)
		windows.CloseHandle(thread)
		if err != nil {
			return err
		}
		resumed = true
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	if !resumed {
		return fmt.Errorf("process %d has no thread to resume", pid)
	}
	return nil
}

// Terminate ends the group: Windows has no signal asking a process to exit.
func (g *Group) Terminate() { g.job.Terminate() }

// Kill ends the group.
func (g *Group) Kill() { g.job.Terminate() }

// Wait waits for the command to exit, then closes its job, which ends the
// processes it left behind.
func (g *Group) Wait() error {
	err := g.cmd.Wait()
	g.job.Close()
	return err
}

// CheckBatchArgs refuses to run a batch file (.cmd, .bat) with an argument
// cmd.exe would not pass on as it is. Windows runs a batch file through
// cmd.exe, which expands %VAR% anywhere and takes & | < > ^ outside quotes
// as its own syntax; Go quotes arguments for programs, not for cmd.exe
// ("BatBadBut"). npm installs CLIs as such files.
func CheckBatchArgs(cmd *exec.Cmd) error {
	if ext := strings.ToLower(filepath.Ext(cmd.Path)); ext != ".cmd" && ext != ".bat" {
		return nil
	}
	quoted := false
	for _, arg := range cmd.Args[1:] {
		for _, c := range windows.EscapeArg(arg) {
			switch {
			case c == '"':
				quoted = !quoted
			case c == '%' || c == '\r' || c == '\n' || !quoted && strings.ContainsRune("&|<>^", c):
				return fmt.Errorf(l10n.T("%s is a batch file; Windows runs it through cmd.exe, which rewrites the argument %q. Install its native .exe version"), filepath.Base(cmd.Path), arg)
			}
		}
	}
	return nil
}

var isProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

// SetDetached starts cmd in a console of its own that has no window, so it
// outlives the caller's console. Its children share that console: a process
// without any console (DETACHED_PROCESS) would make every console program it
// starts, and theirs, open a window. A caller in a job that kills its
// processes when closed, as Win32-OpenSSH puts each session in, has cmd
// break away from it, so the daemon outlives the session.
func SetDetached(cmd *exec.Cmd) error {
	var in int32
	if r, _, err := isProcessInJob.Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&in))); r == 0 {
		return fmt.Errorf("IsProcessInJob: %w", err)
	}
	var limits uint32
	if in != 0 {
		var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		if err := windows.QueryInformationJobObject(0, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
			return fmt.Errorf("QueryInformationJobObject: %w", err)
		}
		limits = info.BasicLimitInformation.LimitFlags
	}
	flags, err := breakaway(in != 0, limits)
	if err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | flags}
	return nil
}

// breakaway is the creation flag a process in a job with limits needs to
// outlive the job. Only a job that kills its processes when closed needs
// leaving; one that lets them go silently needs nothing, and the job a
// GitHub Actions step runs in refuses breakaway but kills nothing.
func breakaway(inJob bool, limits uint32) (uint32, error) {
	switch {
	case !inJob || limits&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0:
		return 0, nil
	case limits&windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK != 0:
		return 0, nil
	case limits&windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK != 0:
		return windows.CREATE_BREAKAWAY_FROM_JOB, nil
	}
	return 0, errors.New(l10n.T("The node daemon would end with the session that started it: closing the session's job object ends the processes in it, and breaking away isn't allowed (no JOB_OBJECT_LIMIT_BREAKAWAY_OK)"))
}
