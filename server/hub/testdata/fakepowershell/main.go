// Command fakepowershell imitates Windows PowerShell answering the hub's
// probe of a Windows machine, run as
// `powershell -NoProfile -NonInteractive -EncodedCommand <base64 UTF-16>`.
// It reports an AMD64 machine whose WSL distributions are the lines of the
// file fakewsl-distros beside the program, and whose OpenSSH default shell is
// the content of fakewsl-shell beside it, if there is one.
package main

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

func main() {
	args := os.Args[1:]
	if len(args) != 4 || args[0] != "-NoProfile" || args[1] != "-NonInteractive" || args[2] != "-EncodedCommand" {
		fail(fmt.Sprintf("fakepowershell: unexpected arguments %q", args))
	}
	b, err := base64.StdEncoding.DecodeString(args[3])
	if err != nil || len(b)%2 != 0 {
		fail("fakepowershell: the command is no base64 UTF-16")
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	if !strings.Contains(string(utf16.Decode(units)), "__TETHER_WINDOWS__") {
		fail("fakepowershell: not the hub's probe")
	}
	exe, err := os.Executable()
	if err != nil {
		fail(err.Error())
	}
	dir := filepath.Dir(exe)
	shell, _ := os.ReadFile(filepath.Join(dir, "fakewsl-shell"))
	list, _ := os.ReadFile(filepath.Join(dir, "fakewsl-distros"))
	fmt.Print("__TETHER_WINDOWS__ AMD64\r\n")
	fmt.Printf("__TETHER_SHELL__ %s\r\n", strings.TrimSpace(string(shell)))
	for _, d := range strings.Fields(string(list)) {
		fmt.Printf("__TETHER_WSL__ %s\r\n", d)
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
