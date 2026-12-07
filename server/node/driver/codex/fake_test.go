package codex

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

// fakeCodex builds fakecodex and has it log what it receives.
func fakeCodex(t *testing.T) (*Driver, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../hub/testdata/fakecodex").CombinedOutput(); err != nil {
		t.Fatalf("build fakecodex: %v\n%s", err, out)
	}
	log := filepath.Join(dir, "fakecodex.jsonl")
	t.Setenv("FAKECODEX_LOG", log)
	return &Driver{Bin: bin}, log
}

// TestProbe runs Probe against fakecodex, whose model/list pages.
func TestProbe(t *testing.T) {
	d, log := fakeCodex(t)
	agent, err := d.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if agent.Id != "codex" || agent.Version != "codex-cli 0.172.0" || len(agent.Models) != 14 || !agent.SupportsPlan || agent.Warning == "" {
		t.Fatalf("agent %v", agent)
	}
	var modeIDs []string
	for _, m := range agent.Modes {
		modeIDs = append(modeIDs, m.Id)
	}
	if !slices.Equal(modeIDs, []string{"read-only", "default", "auto", "full-access"}) || agent.DefaultMode != "default" {
		t.Errorf("modes %v, default %q", modeIDs, agent.DefaultMode)
	}
	var commands []string
	for _, c := range agent.Commands {
		commands = append(commands, c.Name)
	}
	if !slices.Equal(commands, []string{"compact", "review", "lint-fix"}) || agent.Path != d.Bin {
		t.Errorf("commands %v, path %q", commands, agent.Path)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if pages := strings.Count(string(data), `"method":"model/list"`); pages != 3 {
		t.Errorf("%d model/list pages", pages)
	}
}

// TestFakeTurn runs a turn that asks to approve a command.
func TestFakeTurn(t *testing.T) {
	d, log := fakeCodex(t)
	conn, err := d.Start(context.Background(), driver.Spec{
		Cwd:      t.TempDir(),
		Settings: driver.Settings{Model: "gpt-5.5", Mode: "default", Options: map[string]string{optEffort: "high", optServiceTier: "priority"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Send(driver.Input{Text: "run ls"})
	var text strings.Builder
	for ev := range conn.Events() {
		switch ev := ev.(type) {
		case driver.Upsert:
			if p := ev.Item.GetPrompt(); p != nil && p.State == nodev1.PromptState_PROMPT_STATE_PENDING {
				if len(p.Options) != 5 || p.Options[4].Label != "拒绝并停止" {
					t.Fatalf("prompt options %v", p.Options)
				}
				if err := conn.Answer(ev.Item, "accept", ""); err != nil {
					t.Fatal(err)
				}
			}
		case driver.Delta:
			text.WriteString(ev.Text)
		case driver.TurnEnded:
			if ev.Err != nil || ev.Usage.InputTokens != 1200 {
				t.Fatalf("turn ended %+v", ev)
			}
			if !strings.Contains(text.String(), "file.txt") {
				t.Fatalf("streamed %q", text.String())
			}
			data, _ := os.ReadFile(log)
			if !strings.Contains(string(data), `"serviceTier":"priority"`) || !strings.Contains(string(data), `"result":{"decision":"accept"}`) {
				t.Fatalf("log %s", data)
			}
			return
		}
	}
	t.Fatalf("events closed: %v", conn.Err())
}

// TestRollback drops the last three of five turns: Codex reverts to before a
// turn it names, which the driver finds on the pages of the thread's turns.
func TestRollback(t *testing.T) {
	d, log := fakeCodex(t)
	conn, err := d.Start(context.Background(), driver.Spec{Cwd: t.TempDir(), Settings: driver.Settings{Model: "gpt-5.5", Mode: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for range 5 {
		collect(t, conn, "hello")
	}
	rollback := conn.(driver.Rollbacker).Rollback
	if err := rollback(context.Background(), 3); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(log)
	if pages := strings.Count(string(data), `"method":"thread/turns/list"`); pages != 2 {
		t.Errorf("%d pages of turns listed", pages)
	}
	if !strings.Contains(string(data), `"method":"thread/revert","params":{"threadId":"fake-thread-1","beforeTurnId":"turn_3"}`) {
		t.Errorf("log %s", data)
	}
	// Two turns are left, fewer than three: the session resets the agent instead.
	err = rollback(context.Background(), 3)
	if data, _ := os.ReadFile(log); err == nil || strings.Count(string(data), `"method":"thread/revert"`) != 1 {
		t.Errorf("rolling back more turns than the thread has: %v", err)
	}
}

// collect runs one turn of text and returns its timeline texts and task
// updates, by id, as they last were.
func collect(t *testing.T, conn driver.Conn, text string) (map[string]*nodev1.Item, map[string]*nodev1.Task) {
	t.Helper()
	conn.Send(driver.Input{Text: text})
	items, tasks := map[string]*nodev1.Item{}, map[string]*nodev1.Task{}
	for ev := range conn.Events() {
		switch ev := ev.(type) {
		case driver.Upsert:
			items[ev.Item.Id] = ev.Item
		case driver.TaskUpdate:
			tasks[ev.Task.Name] = ev.Task
		case driver.TurnEnded:
			if ev.Err != nil {
				t.Fatalf("%q ended with %v", text, ev.Err)
			}
			return items, tasks
		}
	}
	t.Fatalf("events closed: %v", conn.Err())
	return nil, nil
}

func startFake(t *testing.T) driver.Conn {
	t.Helper()
	d, _ := fakeCodex(t)
	conn, err := d.Start(context.Background(), driver.Spec{Cwd: t.TempDir(), Settings: driver.Settings{Mode: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close()
		for range conn.Events() {
		}
	})
	return conn
}

// TestFakeTasks runs a turn that spawns a subagent and leaves a dev server
// running, then stops the server.
func TestFakeTasks(t *testing.T) {
	conn := startFake(t)
	_, tasks := collect(t, conn, "agent bg")
	if a := tasks["fake-agent-1"]; a.GetState() != nodev1.TaskState_TASK_STATE_COMPLETED || a.Summary != "Found 3 call sites" || a.Title != "Explore the session store" {
		t.Errorf("agent task %v", a)
	}
	var bg *nodev1.Task
	for ev := range conn.Events() {
		if u, ok := ev.(driver.TaskUpdate); ok {
			bg = u.Task
			break
		}
	}
	if bg.Name != "p1" || bg.Kind != nodev1.TaskKind_TASK_KIND_SHELL || bg.State != nodev1.TaskState_TASK_STATE_RUNNING || bg.Title != "npm run dev" {
		t.Fatalf("background task %v", bg)
	}
	tasker := conn.(driver.Tasks)
	stop := tasker.StopTask("p1")
	for ev := range conn.Events() {
		if u, ok := ev.(driver.TaskUpdate); ok && u.Task.State == nodev1.TaskState_TASK_STATE_STOPPED {
			break
		}
	}
	if err := <-stop; err != nil {
		t.Fatal(err)
	}
	if out := <-tasker.TaskOutput("p1"); !strings.HasPrefix(out.Text, "> dev\n") {
		t.Errorf("output %q", out.Text)
	}
}

// TestFakeCommands runs Codex's own commands and a skill.
func TestFakeCommands(t *testing.T) {
	conn := startFake(t)
	var cmds driver.Commands
	for ev := range conn.Events() {
		if c, ok := ev.(driver.Commands); ok {
			cmds = c
			break
		}
	}
	if len(cmds.List) != 3 {
		t.Fatalf("commands %v", cmds.List)
	}
	texts := func(items map[string]*nodev1.Item) string {
		var out []string
		for _, it := range items {
			out = append(out, it.GetText().GetText()+it.GetNotice().GetText())
		}
		slices.Sort(out)
		return strings.Join(out, "|")
	}
	for text, want := range map[string]string{
		"/compact":            "上下文已压缩",
		"/review":             "正在审阅：未提交的改动|没有发现问题。",
		"/review the tests":   "正在审阅：the tests|没有发现问题。",
		"/lint-fix in parser": "收到：$lint-fix in parser",
	} {
		if items, _ := collect(t, conn, text); texts(items) != want {
			t.Errorf("%q showed %q", text, texts(items))
		}
	}
}
