package claude

import (
	"testing"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

func TestTasks(t *testing.T) {
	events := feed(t, newConn(newFake(), driver.Settings{}), lines(t, "testdata/tasks.jsonl")...)
	const (
		running   = nodev1.TaskState_TASK_STATE_RUNNING
		completed = nodev1.TaskState_TASK_STATE_COMPLETED
		stopped   = nodev1.TaskState_TASK_STATE_STOPPED
		agent     = nodev1.TaskKind_TASK_KIND_AGENT
		shell     = nodev1.TaskKind_TASK_KIND_SHELL
	)
	a1 := func(tokens int64, toolUses int32, summary string, background bool, state nodev1.TaskState) *nodev1.Task {
		return &nodev1.Task{Name: "a1", Kind: agent, Title: "Explore the store", ToolItem: "toolu_a", Background: background,
			State: state, Summary: summary, Tokens: tokens, ToolUses: toolUses, Stoppable: true}
	}
	b1 := func(summary string, state nodev1.TaskState) *nodev1.Task {
		return &nodev1.Task{Name: "b1", Kind: shell, Title: "Run the dev server", ToolItem: "toolu_b", Background: true, State: state, Summary: summary, Stoppable: true}
	}
	want := []*nodev1.Task{
		a1(0, 0, "", false, running),
		a1(1200, 2, "Searching for callers", false, running),
		a1(1200, 2, "Searching for callers", true, running),
		// background_tasks_changed: a1 is in the background already.
		a1(3100, 4, "Searching for callers", true, running), // a progress without a summary keeps the last
		a1(5000, 6, "Found 3 call sites", true, completed),
		b1("", running),
		b1("", stopped),
		b1("Run the dev server was stopped", stopped),
		{Name: "w1", Title: "spec", State: running, Stoppable: true},
		// background_tasks_changed: x9 has not started.
		{Name: "w1", Title: "spec", State: running, Background: true, Stoppable: true},
	}
	if len(events) != len(want) {
		t.Fatalf("%d events, want %d: %#v", len(events), len(want), events)
	}
	ended := map[string]*nodev1.Task{}
	for i, ev := range events {
		got := ev.(driver.TaskUpdate).Task
		if got.CreateTime == nil || (got.State == running) != (got.EndTime == nil) {
			t.Fatalf("event %d times %v", i, got)
		}
		if prev := ended[got.Name]; prev != nil && !proto.Equal(prev.EndTime, got.EndTime) {
			t.Fatalf("event %d ended again at %v", i, got.EndTime)
		}
		if got.EndTime != nil {
			ended[got.Name] = got
		}
		got = proto.CloneOf(got)
		got.CreateTime, got.EndTime = nil, nil
		if !proto.Equal(got, want[i]) {
			t.Fatalf("event %d is %v, want %v", i, got, want[i])
		}
	}
}

func TestStopTask(t *testing.T) {
	f := newFake()
	c := newConn(f, driver.Settings{})
	done := c.StopTask("b1")
	req := f.request(t, "stop_task")
	if req.Request["task_id"] != "b1" {
		t.Fatalf("stop_task %v", req.Request)
	}
	answer(t, c, req, map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "response": map[string]any{}}})
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	done = c.StopTask("x")
	answer(t, c, f.request(t, "stop_task"), map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "error": "No task found with ID: x"}})
	if err := <-done; err == nil || err.Error() != "No task found with ID: x" {
		t.Fatalf("error %v", err)
	}
}

func TestTaskOutput(t *testing.T) {
	f := newFake()
	c := newConn(f, driver.Settings{})
	done := c.TaskOutput("b1")
	req := f.request(t, "get_task_output")
	if req.Request["task_id"] != "b1" {
		t.Fatalf("get_task_output %v", req.Request)
	}
	answer(t, c, req, map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "response": map[string]any{
		"output": "\x1b[32mready\x1b[0m\n", "total_bytes": 9000, "truncated": true,
	}}})
	if out := <-done; out.Err != nil || out.Text != "\x1b[32mready\x1b[0m\n" {
		t.Fatalf("output %#v", out)
	}

	done = c.TaskOutput("a1")
	refusal := "get_task_output: no shell or Monitor task with that task_id in this session"
	answer(t, c, f.request(t, "get_task_output"), map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "error": refusal}})
	if out := <-done; out.Err == nil || out.Err.Error() != refusal {
		t.Fatalf("output %#v", out)
	}
}

var _ driver.Tasks = (*conn)(nil)
