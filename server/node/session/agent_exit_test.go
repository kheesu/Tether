package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/driver/acp"
)

// exitingACP starts a manager whose agent is exitingacp, which exits on what
// on names, and a session with a first turn. It returns the session and the
// file the agent notes its prompts in.
func exitingACP(t *testing.T, on string) (*Session, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "exitingacp")
	if out, err := exec.Command("go", "build", "-o", bin, "./testdata/exitingacp").CombinedOutput(); err != nil {
		t.Fatalf("build exitingacp: %v\n%s", err, out)
	}
	prompts := filepath.Join(dir, "prompts")
	t.Setenv("EXITINGACP_ON", on)
	t.Setenv("EXITINGACP_PROMPTS", prompts)
	d := acp.New(acp.Agent{ID: "exiting", Title: "Exiting", Command: bin}, filepath.Join(dir, "probe"), "")
	m, err := NewManager(t.Context(), openStore(t), new(published).publish, dirs(t.TempDir()), fakeAttachments{}, map[string]driver.Driver{"exiting": d}, []string{"exiting"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	data, err := m.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "exiting", Text: "first"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Get(data.Name)
	if err != nil {
		t.Fatal(err)
	}
	return s, prompts
}

func promptCount(path string) int {
	data, _ := os.ReadFile(path)
	return strings.Count(string(data), "prompt")
}

// TestAgentExitsMidTurn has the agent crash while it works: the session
// fails with what the process said, not with what the driver was waiting for.
func TestAgentExitsMidTurn(t *testing.T) {
	s, _ := exitingACP(t, "prompt")
	failed := waitState(t, s, nodev1.SessionState_SESSION_STATE_FAILED)
	if !strings.Contains(failed.Error, "智能体进程退出了") || !strings.Contains(failed.Error, "fatal: out of memory") {
		t.Errorf("session error %q", failed.Error)
	}
}

// TestSteerWhenAgentExits steers a turn of an agent that has no steering of
// its own, so the turn is canceled and the message sent after it; the agent
// exits instead of ending the turn. The message goes to a new process.
func TestSteerWhenAgentExits(t *testing.T) {
	s, prompts := exitingACP(t, "cancel")
	eventually(t, "the first prompt", func() bool { return promptCount(prompts) == 1 })
	if _, err := s.SendWithMode(t.Context(), "second", nil, nodev1.SendMode_SEND_MODE_STEER); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the steered prompt", func() bool { return promptCount(prompts) == 2 })
	if snap := s.snapshot(); snap.State != nodev1.SessionState_SESSION_STATE_RUNNING {
		t.Errorf("session %v: %s", snap.State, snap.Error)
	}
}
