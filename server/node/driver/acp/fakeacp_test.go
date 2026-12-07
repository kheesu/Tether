package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kheesu/tether/server/node/driver"
)

// fakeOpenCode builds the hub's fake ACP agent as a driver, logging to the
// returned file.
func fakeOpenCode(t *testing.T) (*Driver, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "opencode")
	cmd := exec.Command("go", "build", "-o", bin, "../../../hub/testdata/fakeacp")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build fakeacp: %v", err)
	}
	log := filepath.Join(dir, "log.jsonl")
	t.Setenv("FAKEACP_LOG", log)
	return New(Agent{ID: "opencode", Title: "OpenCode", Command: bin, Args: []string{"acp"}}, filepath.Join(dir, "probe"), "").(*Driver), log
}

// methods lists the methods of the messages the fake received.
func methods(t *testing.T, log string) []string {
	t.Helper()
	f, err := os.Open(log)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []string
	for scanner := bufio.NewScanner(f); scanner.Scan(); {
		var m struct {
			Method string `json:"method"`
		}
		json.Unmarshal(scanner.Bytes(), &m)
		out = append(out, m.Method)
	}
	return out
}

func TestProbe(t *testing.T) {
	d, log := fakeOpenCode(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	agent, err := d.Probe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if agent.Version != "2.0.20" || len(agent.Models) != 11 || agent.DefaultModel != "opencode/seaglass-alpha-free" ||
		agent.DefaultMode != "build" || !slices.Equal(idsOf(agent.Modes), []string{"build", "plan"}) {
		t.Fatalf("agent %v", agent)
	}
	for _, m := range agent.Models {
		if (m.Id == "opencode/big-pickle") != (len(m.Options) == 0) {
			t.Errorf("model %s options %v", m.Id, m.Options)
		}
	}
	if len(agent.Commands) != 2 || agent.Commands[0].Name != "plan" || agent.Commands[0].ArgumentHint != "<what to plan>" || agent.Commands[1].Name != "summarize" {
		t.Errorf("commands %v", agent.Commands)
	}
	if agent.Path != d.agent.Command {
		t.Errorf("path %q", agent.Path)
	}
	got := methods(t, log)
	want := append([]string{"initialize", "session/new"}, slices.Repeat([]string{"session/set_config_option"}, 11)...)
	if !slices.Equal(got, append(want, "session/delete")) {
		t.Errorf("methods %v", got)
	}
	// The probe's directory stays for the next one.
	data, _ := os.ReadFile(log)
	if cwd, _ := json.Marshal(d.probeDir); !bytes.Contains(data, cwd) {
		t.Errorf("session/new outside %s", d.probeDir)
	}
	if _, err := os.Stat(d.probeDir); err != nil {
		t.Error(err)
	}
}

// TestStart runs a conversation: the settings reach the agent before the
// first prompt, and the turn reports its context use and cost.
func TestStart(t *testing.T) {
	d, log := fakeOpenCode(t)
	conn, err := d.Start(context.Background(), driver.Spec{Cwd: t.TempDir(), Settings: driver.Settings{
		Model: "opencode/beam-free", Mode: "plan", Options: map[string]string{"effort": "high"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Send(driver.Input{Text: "hi"})
	var handle string
	var text string
	var used int64
	var last driver.Selection
	var commands []string
	for ev := range conn.Events() {
		switch ev := ev.(type) {
		case driver.Commands:
			for _, c := range ev.List {
				commands = append(commands, c.Name)
			}
		case driver.Handle:
			handle = ev.Value
		case driver.Selection:
			if ev.Model != "" {
				last = ev
			}
		case driver.Upsert:
			text = ev.Item.GetText().GetText()
		case driver.Context:
			used = ev.UsedTokens
		case driver.TurnEnded:
			if ev.Err != nil || ev.Usage.CostUSD != 0.01 {
				t.Errorf("turn ended %+v", ev)
			}
			conn.Close()
		}
	}
	if handle != "fake-session-1" || text != "收到：hi" || used != 1500 || !slices.Equal(commands, []string{"plan", "summarize"}) {
		t.Errorf("handle %q, text %q, used %d, commands %v", handle, text, used, commands)
	}
	if last.Model != "opencode/beam-free" || last.Mode != "plan" || last.Options["effort"] != "high" {
		t.Errorf("selection %+v", last)
	}
	if got := methods(t, log); !slices.Equal(got, []string{
		"initialize", "session/new", "session/set_config_option", "session/set_config_option", "session/set_config_option", "session/prompt", "session/close",
	}) {
		t.Errorf("methods %v", got)
	}
}

// An agent stuck opening the session stops on Interrupt, and the
// conversation ends.
func TestInterruptBeforeHandshake(t *testing.T) {
	d, log := fakeOpenCode(t)
	t.Setenv("FAKEACP_HANG", "1")
	conn, err := d.Start(context.Background(), driver.Spec{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for data, _ := os.ReadFile(log); !bytes.Contains(data, []byte("session/new")); data, _ = os.ReadFile(log) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := conn.Interrupt(); err != nil {
		t.Fatal(err)
	}
	for range conn.Events() {
	}
	if conn.Err() == nil {
		t.Error("no error after the handshake was cut off")
	}
	if got := methods(t, log); slices.Contains(got, "session/cancel") {
		t.Errorf("methods %v", got)
	}
}
