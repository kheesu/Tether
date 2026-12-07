package proc

import (
	"strings"
	"testing"
)

// Windows compares environment names ignoring case: "-TETHER_PROBE" takes
// out Tether_Probe.
func TestWindowsEnvScrubIgnoresCase(t *testing.T) {
	t.Setenv("Tether_Probe", "kept")
	p, err := StartWithEnv(t.TempDir(), []string{"-TETHER_PROBE", "TETHER_ADDED=yes"}, "cmd.exe", "/c", "set")
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	if err := p.ReadLines(func(line []byte) error {
		env = append(env, strings.ToUpper(strings.TrimSpace(string(line))))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "TETHER_PROBE=") || !strings.Contains(joined, "TETHER_ADDED=YES") {
		t.Errorf("environment:\n%s", joined)
	}
}
