//go:build windows

package terminal

import (
	"os"
	"os/exec"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/kheesu/tether/server/internal/sysproc"
)

// conPTY is a program on a ConPTY pseudo console, in a job with what it
// starts.
//
// Unlike a Unix pty, the console's output does not end when the program
// exits: it ends once the console is closed. wait closes it when the
// program exits, so Read sees io.EOF after the program's last output, in
// the order run expects of a pty.
type conPTY struct {
	in      *os.File // the console's input
	out     *os.File // the console's output
	process windows.Handle
	job     *sysproc.Job
	exited  chan struct{}
	code    uint32

	mu      sync.Mutex
	console windows.Handle // 0 once closed: a closed console must not be resized
}

func startPTY(cmd *exec.Cmd, s size) (ptyProcess, error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	if err := sysproc.CheckBatchArgs(cmd); err != nil {
		return nil, err
	}
	var inR, inW, outR, outW windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		return nil, err
	}
	var console windows.Handle
	err := windows.CreatePseudoConsole(coord(s), inR, outW, 0, &console)
	// The console keeps its own copies; ours would keep its output from
	// ever ending.
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)
	if err != nil {
		windows.CloseHandle(inW)
		windows.CloseHandle(outR)
		return nil, err
	}
	p := &conPTY{
		in:      os.NewFile(uintptr(inW), "conpty-input"),
		out:     os.NewFile(uintptr(outR), "conpty-output"),
		exited:  make(chan struct{}),
		console: console,
	}
	if err := p.start(cmd); err != nil {
		p.closeConsole()
		p.in.Close()
		p.out.Close()
		return nil, err
	}
	go p.wait()
	return p, nil
}

// start runs cmd on the console, suspended until it is in its job.
func (p *conPTY) start(cmd *exec.Cmd) error {
	job, err := sysproc.NewJob()
	if err != nil {
		return err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		job.Close()
		return err
	}
	defer attrs.Delete()
	// The attribute's value is the console handle itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&p.console)), unsafe.Sizeof(p.console)); err != nil {
		job.Close()
		return err
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Without std handles of its own the program would write to the
	// daemon's, which go to its log, rather than to the console.
	si.Flags = windows.STARTF_USESTDHANDLES
	app, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		job.Close()
		return err
	}
	// The path in front: Windows runs a batch file as cmd.exe /c with this
	// line, and cmd.exe would look a bare name up again.
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{cmd.Path}, cmd.Args[1:]...)))
	if err != nil {
		job.Close()
		return err
	}
	var dir *uint16
	if cmd.Dir != "" {
		if dir, err = windows.UTF16PtrFromString(cmd.Dir); err != nil {
			job.Close()
			return err
		}
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	block := envBlock(env)
	// No CREATE_NO_WINDOW: it would leave the program without the console.
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(app, line, nil, nil, false, flags, &block[0], dir, &si.StartupInfo, &pi); err != nil {
		job.Close()
		return err
	}
	defer windows.CloseHandle(pi.Thread)
	if err := job.Assign(pi.Process); err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		job.Close()
		return err
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		job.Close()
		windows.CloseHandle(pi.Process)
		return err
	}
	p.process, p.job = pi.Process, job
	return nil
}

// envBlock is env as CreateProcess takes it: "k=v" strings, each ended by a
// NUL, then a NUL.
func envBlock(env []string) []uint16 {
	var block []uint16
	for _, kv := range env {
		block = append(block, utf16.Encode([]rune(kv))...)
		block = append(block, 0)
	}
	return append(block, 0, 0)
}

func coord(s size) windows.Coord { return windows.Coord{X: int16(s.Cols), Y: int16(s.Rows)} }

func (p *conPTY) wait() {
	windows.WaitForSingleObject(p.process, windows.INFINITE)
	windows.GetExitCodeProcess(p.process, &p.code)
	p.closeConsole()
	close(p.exited)
}

// closeConsole closes the console, which tells the processes on it it is
// gone and ends its output once that is read.
func (p *conPTY) closeConsole() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.console != 0 {
		windows.ClosePseudoConsole(p.console)
		p.console = 0
	}
}

func (p *conPTY) Read(b []byte) (int, error)  { return p.out.Read(b) }
func (p *conPTY) Write(b []byte) (int, error) { return p.in.Write(b) }

func (p *conPTY) Resize(s size) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.console == 0 {
		return nil
	}
	return windows.ResizePseudoConsole(p.console, coord(s))
}

// HangUp closes the console, as closing a console window does. A program
// may stay all the same (the CI's Windows Server 2025 kept an interactive
// cmd.exe running), which Terminal.hangUp kills after its grace.
func (p *conPTY) HangUp() bool {
	select {
	case <-p.exited:
		return true
	default:
	}
	p.closeConsole()
	return false
}

func (p *conPTY) Kill() { p.job.Terminate() }

func (p *conPTY) Wait() int {
	<-p.exited
	return int(p.code)
}

// Close releases the console's pipes and ends what the program left
// running.
func (p *conPTY) Close() error {
	p.in.Close()
	p.out.Close()
	p.job.Close()
	return windows.CloseHandle(p.process)
}
