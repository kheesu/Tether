package hub_test

import (
	"fmt"
	"os"
	"testing"
)

// TestMain gives the tests a HOME of their own: a daemon writes its managed
// skills into ~/.claude/skills and ~/.agents/skills when it starts, and must
// not touch the real ones of whoever runs the tests.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "trizano-test-home")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
