package codex

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

// openThread starts a conn whose thread "th" is open, with respond answering
// what thread does not, and drains the handshake's events.
func openThread(t *testing.T, respond func(method string, params json.RawMessage) any) (*conn, *fakeProcess) {
	t.Helper()
	p := newFakeProcess(func(method string, params json.RawMessage) any {
		if r := respond(method, params); r != nil {
			return r
		}
		if method == "skills/list" {
			return map[string]any{"data": []any{}}
		}
		return thread(method, params)
	})
	c := start(p, driver.Spec{Cwd: "/w"})
	t.Cleanup(func() {
		c.Close()
		for range c.events {
		}
	})
	for _, want := range []string{"handle", "selection", "commands"} {
		if got := describeTask(next(t, c)); got != want {
			t.Fatalf("handshake event %q, want %q", got, want)
		}
	}
	return c, p
}

func next(t *testing.T, c *conn) driver.Event {
	t.Helper()
	select {
	case ev := <-c.events:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return nil
	}
}

// push hands lines to the conn's run loop.
func push(p *fakeProcess, lines ...string) {
	for _, line := range lines {
		p.lines <- []byte(line)
	}
}

// until collects the task updates and turn ends up to the n-th of them.
func until(t *testing.T, c *conn, n int) []string {
	t.Helper()
	var got []string
	for len(got) < n {
		if d := describeTask(next(t, c)); strings.HasPrefix(d, "task ") || d == "end" {
			got = append(got, d)
		}
	}
	return got
}

func describeTask(ev driver.Event) string {
	switch ev := ev.(type) {
	case driver.TaskUpdate:
		task := ev.Task
		d := "task " + task.Name + " " + strings.TrimPrefix(task.Kind.String(), "TASK_KIND_") + " " + strings.TrimPrefix(task.State.String(), "TASK_STATE_")
		if task.Summary != "" {
			d += " " + task.Summary
		}
		return d
	case driver.Handle:
		return "handle"
	case driver.Commands:
		return "commands"
	}
	return describe(ev)
}

func noTerminals(method string, _ json.RawMessage) any {
	if method == "thread/backgroundTerminals/list" {
		return map[string]any{"data": []any{}, "nextCursor": nil}
	}
	return nil
}

func TestCollabTasks(t *testing.T) {
	c, p := openThread(t, noTerminals)
	push(p,
		`{"method":"item/started","params":{"threadId":"th","turnId":"t1","item":{"type":"collabAgentToolCall","id":"s1","tool":"spawnAgent","prompt":"Explore the store\nand list callers","status":"inProgress","senderThreadId":"th","receiverThreadIds":["a1"],"agentsStates":{"a1":{"status":"pendingInit"}}}}}`,
		`{"method":"item/completed","params":{"threadId":"th","turnId":"t1","item":{"type":"collabAgentToolCall","id":"s1","tool":"spawnAgent","prompt":"Explore the store\nand list callers","status":"completed","senderThreadId":"th","receiverThreadIds":["a1"],"agentsStates":{"a1":{"status":"running"}}}}}`,
		// The subagent's own thread: its turn tells the task's state, its items stay out of the timeline.
		`{"method":"turn/started","params":{"threadId":"a1","turn":{"id":"at1","items":[],"status":"inProgress"}}}`,
		`{"method":"item/started","params":{"threadId":"a1","turnId":"at1","item":{"type":"agentMessage","id":"am1","text":""}}}`,
		`{"method":"turn/completed","params":{"threadId":"a1","turn":{"id":"at1","items":[],"status":"completed"}}}`,
		`{"method":"item/completed","params":{"threadId":"th","turnId":"t1","item":{"type":"collabAgentToolCall","id":"w1","tool":"wait","status":"completed","senderThreadId":"th","receiverThreadIds":["a1"],"agentsStates":{"a1":{"status":"completed","message":"Found 3 call sites"}}}}}`,
		`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t1","items":[],"status":"completed"}}}`,
	)
	var got []string
	var first *nodev1.Task
	for len(got) < 4 {
		switch ev := next(t, c).(type) {
		case driver.Upsert:
			if ev.Item.Id == "am1" {
				t.Fatal("the subagent's item reached the timeline")
			}
		case driver.TaskUpdate:
			if first == nil {
				first = ev.Task
			}
			got = append(got, describeTask(ev))
		case driver.TurnEnded:
			got = append(got, "end")
		}
	}
	want := []string{"task a1 AGENT RUNNING", "task a1 AGENT COMPLETED", "task a1 AGENT COMPLETED Found 3 call sites", "end"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
	if first.Title != "Explore the store" || first.ToolItem != "s1" || !first.Background || first.CreateTime == nil || first.EndTime != nil {
		t.Errorf("task %v", first)
	}
	if err := <-c.StopTask("a1"); err == nil {
		t.Error("stopped a subagent")
	}
	if out := <-c.TaskOutput("a1"); out.Err == nil {
		t.Error("read a subagent's output")
	}
}

// background lists terminal p1 running item c1 until gone is closed.
func background(gone <-chan struct{}) func(string, json.RawMessage) any {
	return func(method string, _ json.RawMessage) any {
		switch method {
		case "thread/backgroundTerminals/list":
			select {
			case <-gone:
				return noTerminals(method, nil)
			default:
				return map[string]any{"data": []any{map[string]any{"processId": "p1", "itemId": "c1", "command": "npm run dev", "cwd": "/w"}}, "nextCursor": nil}
			}
		case "thread/backgroundTerminals/terminate":
			return map[string]any{"terminated": true}
		}
		return nil
	}
}

const (
	bgStarted   = `{"method":"item/started","params":{"threadId":"th","turnId":"t1","item":{"type":"commandExecution","id":"c1","command":"npm run dev","cwd":"/w","status":"inProgress"}}}`
	bgOutput    = `{"method":"item/commandExecution/outputDelta","params":{"threadId":"th","turnId":"t1","itemId":"c1","delta":"> dev\n"}}`
	turnDone    = `{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t1","items":[],"status":"completed"}}}`
	bgLate      = `{"method":"item/commandExecution/outputDelta","params":{"threadId":"th","turnId":"t1","itemId":"c1","delta":"ready\n"}}`
	bgCompleted = `{"method":"item/completed","params":{"threadId":"th","turnId":"t1","item":{"type":"commandExecution","id":"c1","command":"npm run dev","cwd":"/w","status":"failed","exitCode":143,"aggregatedOutput":"> dev\nready\nbye\n"}}}`
)

// A command left running when its turn ends is a task until a later list
// no longer has it; its output keeps streaming.
func TestBackgroundTerminal(t *testing.T) {
	gone := make(chan struct{})
	c, p := openThread(t, background(gone))
	push(p, bgStarted, bgOutput, turnDone)
	if got := until(t, c, 2); strings.Join(got, "|") != "end|task p1 SHELL RUNNING" {
		t.Fatalf("got %q", got)
	}
	task := c.task("p1")
	if task.Title != "npm run dev" || task.ToolItem != "c1" || !task.Background {
		t.Errorf("task %v", task)
	}
	list := p.request(t, "thread/backgroundTerminals/list")
	if string(list.Params) != `{"threadId":"th"}` {
		t.Errorf("list %s", list.Params)
	}

	push(p, bgLate)
	for describe(next(t, c)) != "delta c1 ready\n" {
	}
	if out := <-c.TaskOutput("p1"); out.Err != nil || out.Text != "> dev\nready\n" {
		t.Errorf("output %+v", out)
	}

	close(gone)
	push(p, turnDone)
	if got := until(t, c, 2); strings.Join(got, "|") != "end|task p1 SHELL COMPLETED" {
		t.Fatalf("got %q", got)
	}
}

// StopTask terminates the terminal; the task stays stopped though its
// command then reports failing.
func TestStopBackgroundTerminal(t *testing.T) {
	c, p := openThread(t, background(make(chan struct{})))
	push(p, bgStarted, bgOutput, turnDone)
	until(t, c, 2)
	stopped := c.StopTask("p1")
	if got := until(t, c, 1); got[0] != "task p1 SHELL STOPPED" {
		t.Fatalf("got %q", got)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if term := p.request(t, "thread/backgroundTerminals/terminate"); string(term.Params) != `{"threadId":"th","processId":"p1"}` {
		t.Errorf("terminate %s", term.Params)
	}
	// The warning shows the conn is done with the line before it.
	push(p, bgCompleted, `{"method":"configWarning","params":{"summary":"bad key"}}`)
	for !strings.HasPrefix(describe(next(t, c)), "upsert notice-") {
	}
	if task := c.task("p1"); task.State != nodev1.TaskState_TASK_STATE_STOPPED {
		t.Errorf("task %v", task)
	}
	if out := <-c.TaskOutput("p1"); out.Text != "> dev\nready\nbye\n" {
		t.Errorf("output %q", out.Text)
	}
	if err := <-c.StopTask("p9"); err != errOtherProcess {
		t.Errorf("stop of an unknown task: %v", err)
	}
}

// A background command that exits ends its task, failed for a non-zero exit.
func TestBackgroundCommandExits(t *testing.T) {
	c, p := openThread(t, background(make(chan struct{})))
	push(p, bgStarted, bgOutput, turnDone)
	until(t, c, 2)
	push(p, bgCompleted)
	if got := until(t, c, 1); got[0] != "task p1 SHELL FAILED" {
		t.Fatalf("got %q", got)
	}
}

// An ended task keeps how it ended: a later list that lacks the terminal,
// or a collab call telling of an agent shut down, changes nothing.
func TestEndedTaskStaysEnded(t *testing.T) {
	gone := make(chan struct{})
	c, p := openThread(t, background(gone))
	push(p, bgStarted, bgOutput, turnDone)
	until(t, c, 2)
	push(p, bgCompleted)
	until(t, c, 1)
	close(gone)
	push(p,
		turnDone,
		`{"method":"item/completed","params":{"threadId":"th","turnId":"t2","item":{"type":"collabAgentToolCall","id":"s1","tool":"spawnAgent","prompt":"Explore","status":"completed","senderThreadId":"th","receiverThreadIds":["a1"],"agentsStates":{"a1":{"status":"completed"}}}}}`,
		`{"method":"item/completed","params":{"threadId":"th","turnId":"t2","item":{"type":"collabAgentToolCall","id":"x1","tool":"closeAgent","status":"completed","senderThreadId":"th","receiverThreadIds":["a1"],"agentsStates":{"a1":{"status":"shutdown"}}}}}`,
		turnDone,
	)
	if got := until(t, c, 3); strings.Join(got, "|") != "end|task a1 AGENT COMPLETED|end" {
		t.Fatalf("got %q", got)
	}
	if task := c.task("p1"); task.State != nodev1.TaskState_TASK_STATE_FAILED {
		t.Errorf("task %v", task)
	}
}

// Only the end of a long output is kept, cut at a character.
func TestOutputTail(t *testing.T) {
	var out tail
	out.WriteString("é" + strings.Repeat("x", maxOutput-2))
	out.WriteString("y")
	if len(out) != maxOutput-1 || out[0] != 'x' || out[len(out)-1] != 'y' {
		t.Errorf("tail of %d bytes, %q…", len(out), out[:4])
	}
}

func TestCollabSubagentTrace(t *testing.T) {
	c, p := openThread(t, noTerminals)
	push(p,
		`{"method":"item/started","params":{"threadId":"th","turnId":"t1","item":{"type":"collabAgentToolCall","id":"s1","tool":"spawnAgent","model":"o4-mini","prompt":"Audit auth flow\ncheck middleware","status":"inProgress","senderThreadId":"th","receiverThreadIds":["a1"],"agentsStates":{"a1":{"status":"pendingInit"}}}}}`,
		`{"method":"item/completed","params":{"threadId":"th","turnId":"t1","item":{"type":"collabAgentToolCall","id":"s1","tool":"spawnAgent","model":"o4-mini","prompt":"Audit auth flow\ncheck middleware","status":"completed","senderThreadId":"th","receiverThreadIds":["a1"],"agentsStates":{"a1":{"status":"running"}}}}}`,
		`{"method":"turn/started","params":{"threadId":"a1","turn":{"id":"at1","items":[],"status":"inProgress"}}}`,
		`{"method":"item/started","params":{"threadId":"a1","turnId":"at1","item":{"type":"reasoning","id":"r1","summary":[],"content":[]}}}`,
		`{"method":"item/reasoning/summaryTextDelta","params":{"threadId":"a1","turnId":"at1","itemId":"r1","delta":"Checking middleware"}}`,
		`{"method":"item/started","params":{"threadId":"a1","turnId":"at1","item":{"type":"commandExecution","id":"cmd1","command":"rg auth server/","cwd":"/w","status":"inProgress"}}}`,
		`{"method":"item/commandExecution/outputDelta","params":{"threadId":"a1","turnId":"at1","itemId":"cmd1","delta":"auth.go:10\n"}}`,
		`{"method":"item/completed","params":{"threadId":"a1","turnId":"at1","item":{"type":"commandExecution","id":"cmd1","command":"rg auth server/","cwd":"/w","status":"completed","exitCode":0,"aggregatedOutput":"auth.go:10\n"}}}`,
		`{"method":"thread/tokenUsage/updated","params":{"threadId":"a1","turnId":"at1","tokenUsage":{"total":{"totalTokens":2400}}}}`,
		`{"method":"item/completed","params":{"threadId":"a1","turnId":"at1","item":{"type":"agentMessage","id":"m1","text":"Found 2 auth checks"}}}`,
		`{"method":"turn/completed","params":{"threadId":"a1","turn":{"id":"at1","items":[],"status":"completed"}}}`,
		`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t1","items":[],"status":"completed"}}}`,
	)

	var (
		parentItem *nodev1.Item
		childThink *nodev1.Item
		childCmd   *nodev1.Item
		childMsg   *nodev1.Item
		thinkDelta string
		cmdDelta   string
		lastTask   *nodev1.Task
	)
	for {
		ev := next(t, c)
		switch ev := ev.(type) {
		case driver.Upsert:
			switch ev.Item.Id {
			case "s1":
				parentItem = ev.Item
			case "sub-a1-r1":
				childThink = ev.Item
			case "sub-a1-cmd1":
				childCmd = ev.Item
			case "sub-a1-m1":
				childMsg = ev.Item
			}
		case driver.Delta:
			switch ev.Item {
			case "sub-a1-r1":
				thinkDelta += ev.Text
			case "sub-a1-cmd1":
				cmdDelta += ev.Text
			}
		case driver.TaskUpdate:
			lastTask = ev.Task
		case driver.TurnEnded:
			goto done
		}
	}
done:
	if childThink == nil || childThink.ParentToolId != "s1" || thinkDelta != "Checking middleware" {
		t.Fatalf("child reasoning item=%v delta=%q", childThink, thinkDelta)
	}
	if childCmd == nil || childCmd.ParentToolId != "s1" || cmdDelta != "auth.go:10\n" || childCmd.GetTool().Status != nodev1.ToolStatus_TOOL_STATUS_COMPLETED {
		t.Fatalf("child cmd item=%v delta=%q", childCmd, cmdDelta)
	}
	if childMsg == nil || childMsg.ParentToolId != "s1" || childMsg.GetText().GetText() != "Found 2 auth checks" {
		t.Fatalf("child msg = %v", childMsg)
	}
	if lastTask == nil || lastTask.State != nodev1.TaskState_TASK_STATE_COMPLETED || lastTask.Tokens != 2400 || lastTask.ToolUses < 1 {
		t.Fatalf("last task = %v", lastTask)
	}
	if parentItem == nil {
		t.Fatal("missing parent s1 item")
	}
	sub := parentItem.GetTool().GetSubagent()
	if parentItem.GetTool().Kind != nodev1.ToolKind_TOOL_KIND_TASK || sub == nil || sub.SubagentId != "a1" || sub.Model != "o4-mini" || sub.Tokens != 2400 || sub.ToolUses < 1 || !sub.Background {
		t.Fatalf("parent s1 = %v", parentItem)
	}
}
