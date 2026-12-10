package codex

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"testing"

	"github.com/kheesu/tether/server/node/driver"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// TestTurnParams pins turn/start for every mode, with and without Plan, at
// Standard and Fast speed.
func TestTurnParams(t *testing.T) {
	var got bytes.Buffer
	for _, mode := range []string{"read-only", "default", "auto", "full-access"} {
		for _, plan := range []bool{false, true} {
			for _, tier := range []string{standardTier, "priority"} {
				s := driver.Settings{Model: "gpt-6.2-sol", Mode: mode, Plan: plan, Options: map[string]string{optEffort: "high", optServiceTier: tier}}
				line, err := json.Marshal(turnParams("th", textInput("hi"), s, "gpt-6.2-sol", "auto"))
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(&got, "%s plan=%v %s\n%s\n", mode, plan, tier, line)
			}
		}
	}
	// No model chosen: collaborationMode needs the thread's.
	line, _ := json.Marshal(turnParams("th", textInput("hi"), driver.Settings{Mode: "default"}, "gpt-6-sol", "auto"))
	fmt.Fprintf(&got, "no model, no options\n%s\n", line)

	const golden = "testdata/turn_start.golden"
	if *update {
		if err := os.WriteFile(golden, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Errorf("turn/start params changed; run with -update and review the diff:\n%s", got.Bytes())
	}
}

// A session that works on another machine over ssh may reach the network
// from the workspace sandbox; other sandboxes are left as the mode has them.
func TestSandboxNetwork(t *testing.T) {
	ws := policyOf("default").sandboxTurn
	if got := (&conn{}).sandbox(ws); got["networkAccess"] != nil {
		t.Fatalf("without Network: %v", got)
	}
	net := &conn{spec: driver.Spec{Network: true}}
	if got := net.sandbox(ws); got["type"] != "workspaceWrite" || got["networkAccess"] != true {
		t.Fatalf("with Network: %v", got)
	}
	if ws["networkAccess"] != nil {
		t.Fatal("changed the shared policy")
	}
	if ro := policyOf("read-only").sandboxTurn; net.sandbox(ro)["networkAccess"] != nil {
		t.Fatal("read-only sandbox got network access")
	}
}
