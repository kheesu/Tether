// Package testhome runs a package's tests with a HOME of their own: a node
// daemon writes its managed skills into ~/.claude/skills and ~/.agents/skills
// when it starts, and must not touch the real ones of whoever runs the tests.
package testhome

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Main is a TestMain body. It also runs the tests, and the daemons they
// start, in Chinese: the tests check the Chinese text (see internal/l10n).
func Main(m *testing.M) {
	// Tests build binaries with `go build`; keep Go's caches where they are,
	// or every run downloads the modules again into the temporary HOME.
	if out, err := exec.Command("go", "env", "GOPATH", "GOMODCACHE", "GOCACHE").Output(); err == nil {
		vals := strings.Split(strings.TrimSpace(string(out)), "\n")
		for i, k := range []string{"GOPATH", "GOMODCACHE", "GOCACHE"} {
			if i < len(vals) && vals[i] != "" {
				os.Setenv(k, vals[i])
			}
		}
	}
	home, err := os.MkdirTemp("", "trizano-test-home")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("HOME", home)
	os.Setenv("TRIZANO_LANG", "zh")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
