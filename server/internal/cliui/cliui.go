// Package cliui provides lightweight inline terminal prompts, status lines,
// spinners, and QR rendering shared by trizano-carbon and trizano-h3 wizards.
package cliui

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

var (
	ErrCanceled       = errors.New(l10n.T("Cancelled"))
	ErrNonInteractive = errors.New(l10n.T("Not an interactive terminal; give the options as command-line flags"))
)

var (
	stdinMu     sync.Mutex
	stdinReader = bufio.NewReader(os.Stdin)
)

// Interactive reports whether both stdin and stdout are attached to a terminal
// capable of inline prompts.
func Interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) &&
		term.IsTerminal(int(os.Stdout.Fd())) &&
		os.Getenv("TERM") != "dumb"
}

// Color reports whether ANSI colors should be written to stdout.
func Color() bool {
	return term.IsTerminal(int(os.Stdout.Fd())) &&
		os.Getenv("NO_COLOR") == "" &&
		os.Getenv("TERM") != "dumb"
}

func style(code, s string) string {
	if !Color() {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func Bold(s string) string   { return style("1", s) }
func Dim(s string) string    { return style("2", s) }
func Red(s string) string    { return style("31", s) }
func Green(s string) string  { return style("32", s) }
func Yellow(s string) string { return style("33", s) }
func Blue(s string) string   { return style("34", s) }
func Clay(s string) string   { return style("38;2;227;143;115", s) }
func URL(s string) string    { return style("4;34", s) }
func Code(s string) string   { return style("1;38;2;227;143;115", s) }

func bar() string { return Dim("│") }

func Intro(title, ver string) {
	if ver != "" {
		fmt.Printf("%s  %s %s\n%s\n", Dim("┌"), Bold(title), Dim(ver), bar())
		return
	}
	fmt.Printf("%s  %s\n%s\n", Dim("┌"), Bold(title), bar())
}

func Outro(msg string) {
	fmt.Printf("%s  %s\n", Dim("└"), msg)
}

func Step(title string) {
	fmt.Printf("%s  %s\n", Blue("◇"), Bold(title))
}

func Info(format string, args ...any) {
	fmt.Printf("%s  %s\n", bar(), fmt.Sprintf(format, args...))
}

func Done(format string, args ...any) {
	fmt.Printf("%s  %s %s\n", bar(), Green("✓"), fmt.Sprintf(format, args...))
}

func Warn(format string, args ...any) {
	fmt.Printf("%s  %s\n", bar(), Yellow("▲ "+fmt.Sprintf(format, args...)))
}

func Fail(format string, args ...any) {
	fmt.Printf("%s  %s\n", bar(), Red("✗ "+fmt.Sprintf(format, args...)))
}

func Blank() {
	fmt.Println(bar())
}

// Option is one choice in Select.
type Option struct {
	Label string
	Hint  string
}

// Select displays an inline arrow-key selector and returns the chosen index.
func Select(prompt string, opts []Option, def int) (int, error) {
	if !Interactive() {
		return 0, ErrNonInteractive
	}
	if len(opts) == 0 {
		return 0, errors.New("no options to select")
	}
	if def < 0 || def >= len(opts) {
		def = 0
	}

	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return 0, err
	}
	restored := false
	restore := func() {
		if !restored {
			restored = true
			_ = term.Restore(fd, old)
		}
	}
	defer restore()

	idx := def
	lines := len(opts) + 1
	render := func(first bool) {
		var b strings.Builder
		if !first {
			fmt.Fprintf(&b, "\x1b[%dA\r\x1b[J", lines)
		}
		fmt.Fprintf(&b, "%s  %s %s\r\n", Clay("◆"), Bold(prompt), Dim(l10n.T("(↑↓ to choose, Enter to confirm)")))
		for i, o := range opts {
			if i == idx {
				fmt.Fprintf(&b, "%s  %s %s", bar(), Green("●"), Bold(o.Label))
			} else {
				fmt.Fprintf(&b, "%s  %s %s", bar(), Dim("○"), Dim(o.Label))
			}
			if o.Hint != "" {
				fmt.Fprintf(&b, "  %s", Dim(o.Hint))
			}
			b.WriteString("\r\n")
		}
		_, _ = os.Stdout.WriteString(b.String())
	}

	render(true)
	buf := make([]byte, 32)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			restore()
			return 0, err
		}
		for i := 0; i < n; {
			switch {
			case buf[i] == 3: // Ctrl+C
				fmt.Printf("\x1b[%dA\r\x1b[J", lines)
				restore()
				return 0, ErrCanceled
			case buf[i] == '\r' || buf[i] == '\n':
				fmt.Printf("\x1b[%dA\r\x1b[J", lines)
				restore()
				fmt.Printf("%s  %s\n%s  %s\n%s\n", Blue("◇"), Bold(prompt), bar(), opts[idx].Label, bar())
				return idx, nil
			case buf[i] == 'k' || buf[i] == 'K':
				idx = (idx - 1 + len(opts)) % len(opts)
				render(false)
				i++
			case buf[i] == 'j' || buf[i] == 'J':
				idx = (idx + 1) % len(opts)
				render(false)
				i++
			case buf[i] == 27 && i+2 < n && (buf[i+1] == '[' || buf[i+1] == 'O'):
				switch buf[i+2] {
				case 'A':
					idx = (idx - 1 + len(opts)) % len(opts)
					render(false)
				case 'B':
					idx = (idx + 1) % len(opts)
					render(false)
				}
				i += 3
			case buf[i] == 27 && n == 1: // standalone Esc
				fmt.Printf("\x1b[%dA\r\x1b[J", lines)
				restore()
				return 0, ErrCanceled
			default:
				i++
			}
		}
	}
}

// Input prompts for a single line of text, retrying in place if validate fails.
func Input(prompt, def, placeholder string, validate func(string) error) (string, error) {
	if !Interactive() {
		return "", ErrNonInteractive
	}
	stdinMu.Lock()
	defer stdinMu.Unlock()

	hint := ""
	if def != "" {
		hint = " " + Dim("["+def+"]")
	} else if placeholder != "" {
		hint = " " + Dim(l10n.T("(e.g. ")+placeholder+")")
	}

	for {
		fmt.Printf("%s  %s%s\n%s  ", Clay("◆"), Bold(prompt), hint, bar())
		line, err := stdinReader.ReadString('\n')
		if err != nil && (!errors.Is(err, io.EOF) || len(line) == 0) {
			fmt.Println()
			return "", ErrCanceled
		}
		val := strings.TrimSpace(line)
		if val == "" {
			val = def
		}
		if validate != nil {
			if verr := validate(val); verr != nil {
				Fail("%s", verr.Error())
				Blank()
				continue
			}
		}
		Blank()
		return val, nil
	}
}

// Confirm prompts for a yes/no answer.
func Confirm(prompt string, def bool) (bool, error) {
	if !Interactive() {
		return false, ErrNonInteractive
	}
	stdinMu.Lock()
	defer stdinMu.Unlock()

	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	for {
		fmt.Printf("%s  %s %s\n%s  ", Clay("◆"), Bold(prompt), Dim(hint), bar())
		line, err := stdinReader.ReadString('\n')
		if err != nil && (!errors.Is(err, io.EOF) || len(line) == 0) {
			fmt.Println()
			return false, ErrCanceled
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "":
			Blank()
			return def, nil
		case "y", "yes":
			Blank()
			return true, nil
		case "n", "no":
			Blank()
			return false, nil
		default:
			Fail("%s", l10n.T("Enter y or n"))
			Blank()
		}
	}
}

// WaitEnterOrEsc blocks until Enter (returns true) or Esc/Ctrl+C (returns false).
func WaitEnterOrEsc(prompt string) (bool, error) {
	if !Interactive() {
		return false, ErrNonInteractive
	}
	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return false, err
	}
	defer func() { _ = term.Restore(fd, old) }()

	fmt.Printf("%s  %s %s\r\n", Clay("◆"), Bold(prompt), Dim("[Enter]"))
	buf := make([]byte, 8)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return false, err
		}
		switch buf[0] {
		case '\r', '\n':
			return true, nil
		case 3, 27:
			if buf[0] == 27 && n > 1 {
				continue // ignore escape sequences like arrow keys
			}
			return false, nil
		}
	}
}

// Spinner shows an inline animated progress line on TTYs or a single static
// line when stdout is not a terminal.
type Spinner struct {
	mu   sync.Mutex
	msg  string
	tty  bool
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

var spinFrames = []string{"◐", "◓", "◑", "◒"}

func StartSpinner(msg string) *Spinner {
	s := &Spinner{msg: msg, tty: Interactive()}
	if !s.tty {
		Info("%s", msg)
		return s
	}
	s.stop = make(chan struct{})
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for i := 0; ; i++ {
			s.mu.Lock()
			m := s.msg
			s.mu.Unlock()
			fmt.Printf("\r\x1b[K%s  %s %s", bar(), Blue(spinFrames[i%len(spinFrames)]), m)
			select {
			case <-s.stop:
				return
			case <-t.C:
			}
		}
	}()
	return s
}

func (s *Spinner) Update(msg string) {
	s.mu.Lock()
	s.msg = msg
	s.mu.Unlock()
}

// Stop ends the spinner and optionally prints finalLine in its place.
func (s *Spinner) Stop(finalLine string) {
	s.once.Do(func() {
		if s.tty {
			close(s.stop)
			<-s.done
			fmt.Print("\r\x1b[K")
		}
		if finalLine != "" {
			fmt.Println(finalLine)
		}
	})
}
