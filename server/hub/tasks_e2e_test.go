package hub_test

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestTasksThroughHub lists, reads and stops the tasks the fake claude CLI
// reports: a dev server left running in the background and a subagent that
// completed.
func TestTasksThroughHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))
	name := createSession(t, th, th.local, "bg with an agent")
	waitFor(t, th.events, "the turn's end", turnEnded(name))
	waitFor(t, th.events, "idle session", sessionIdle(name))

	listed, err := sessions.ListTasks(th.ctx, &nodev1.ListTasksRequest{Session: name})
	if err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]*nodev1.Task)
	for _, task := range listed.Tasks {
		byName[task.Name] = task
	}
	bg, agent := byName[name+"/tasks/b1"], byName[name+"/tasks/a1"]
	if len(listed.Tasks) != 2 || bg.GetKind() != nodev1.TaskKind_TASK_KIND_SHELL || bg.GetState() != nodev1.TaskState_TASK_STATE_RUNNING ||
		!bg.GetBackground() || bg.GetTitle() != "Run the dev server in the background" {
		t.Fatalf("tasks %v", listed.Tasks)
	}
	if agent.GetKind() != nodev1.TaskKind_TASK_KIND_AGENT || agent.GetState() != nodev1.TaskState_TASK_STATE_COMPLETED ||
		!strings.HasPrefix(agent.GetSummary(), "Found 3 call sites") || agent.GetEndTime() == nil {
		t.Errorf("subagent task %v", agent)
	}
	all, err := sessions.ListTasks(th.ctx, &nodev1.ListTasksRequest{})
	if err != nil || len(all.Tasks) != 2 {
		t.Errorf("every session's tasks %v, %v", all, err)
	}

	output, err := sessions.GetTaskOutput(th.ctx, &nodev1.GetTaskOutputRequest{Name: bg.Name})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.Text, "\x1b[32mready\x1b[0m on http://localhost:5173") {
		t.Errorf("output %q", output.Text)
	}

	if _, err := sessions.StopTask(th.ctx, &nodev1.StopTaskRequest{Name: bg.Name}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "the dev server stopped", func(ev *hubv1.Event) bool {
		task := ev.GetNodeEvent().GetEvent().GetTask().GetTask()
		return task.GetName() == bg.Name && task.GetState() == nodev1.TaskState_TASK_STATE_STOPPED && task.GetEndTime() != nil
	})
	listed, err = sessions.ListTasks(th.ctx, &nodev1.ListTasksRequest{Session: name})
	if err != nil || slices.ContainsFunc(listed.Tasks, func(task *nodev1.Task) bool { return task.State == nodev1.TaskState_TASK_STATE_RUNNING }) {
		t.Errorf("tasks after stopping %v, %v", listed, err)
	}

	if _, err := sessions.StopTask(th.ctx, &nodev1.StopTaskRequest{Name: name}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("stop a session name: %v", err)
	}
	if _, err := sessions.GetTaskOutput(th.ctx, &nodev1.GetTaskOutputRequest{Name: name + "/tasks/nope"}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("output of an unknown task: %v", err)
	}
}
