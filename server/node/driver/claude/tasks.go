package claude

import (
	"cmp"
	"encoding/json"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Tasks are the CLI's background shells, subagents and other work it runs
// beside a turn, as its system task_* messages report them.

var taskKinds = map[string]nodev1.TaskKind{
	"local_bash":          nodev1.TaskKind_TASK_KIND_SHELL,
	"shell":               nodev1.TaskKind_TASK_KIND_SHELL,
	"background_shell":    nodev1.TaskKind_TASK_KIND_SHELL,
	"monitor":             nodev1.TaskKind_TASK_KIND_SHELL,
	"local_agent":         nodev1.TaskKind_TASK_KIND_AGENT,
	"local_subagent":      nodev1.TaskKind_TASK_KIND_AGENT,
	"subagent":            nodev1.TaskKind_TASK_KIND_AGENT,
	"remote_agent":        nodev1.TaskKind_TASK_KIND_AGENT,
	"in_process_teammate": nodev1.TaskKind_TASK_KIND_AGENT,
	"teammate":            nodev1.TaskKind_TASK_KIND_AGENT,
}

// taskStates maps task_updated's and task_notification's statuses.
var taskStates = map[string]nodev1.TaskState{
	"pending":   nodev1.TaskState_TASK_STATE_RUNNING,
	"running":   nodev1.TaskState_TASK_STATE_RUNNING,
	"paused":    nodev1.TaskState_TASK_STATE_RUNNING,
	"completed": nodev1.TaskState_TASK_STATE_COMPLETED,
	"failed":    nodev1.TaskState_TASK_STATE_FAILED,
	"killed":    nodev1.TaskState_TASK_STATE_STOPPED,
	"stopped":   nodev1.TaskState_TASK_STATE_STOPPED,
}

// task applies a task_* message to the task it names and reports the task.
func (c *conn) task(subtype string, ev *taskEvent) {
	if subtype == "task_started" && (ev.Ambient || ev.SkipTranscript) {
		return
	}
	t := c.taskOf(ev.TaskID)
	switch subtype {
	case "task_started":
		t.Kind = taskKinds[ev.TaskType]
		t.Title = ev.Description
		t.ToolItem = ev.ToolUseID // the tool item's id is its tool_use id
		t.Background = ev.IsBackgrounded
	case "task_progress":
		t.Summary = cmp.Or(ev.Summary, t.Summary)
		usedBy(t, ev.Usage)
	case "task_updated":
		p := ev.Patch
		t.Title = cmp.Or(p.Description, t.Title)
		t.Summary = cmp.Or(p.Error, t.Summary)
		if p.IsBackgrounded != nil {
			t.Background = *p.IsBackgrounded
		}
		if p.Status != "" {
			setState(t, taskStates[p.Status])
		}
	case "task_notification":
		t.Summary = cmp.Or(ev.Summary, t.Summary)
		usedBy(t, ev.Usage)
		setState(t, taskStates[ev.Status])
	}
	c.emitTask(t)
	c.syncTaskToTool(t, ev)
	c.syncBgAgent(t)
}

func (c *conn) syncBgAgent(t *nodev1.Task) {
	if t.Kind != nodev1.TaskKind_TASK_KIND_AGENT {
		return
	}
	var finishGen uint64
	c.mu.Lock()
	if t.Background && t.State == nodev1.TaskState_TASK_STATE_RUNNING {
		c.runningBgAgents[t.Name] = true
	} else {
		wasRunning := c.runningBgAgents[t.Name]
		delete(c.runningBgAgents, t.Name)
		if wasRunning && t.State != nodev1.TaskState_TASK_STATE_RUNNING {
			wasStopping := c.stoppingTasks[t.Name]
			delete(c.stoppingTasks, t.Name)
			if wasStopping && c.turnActive && c.waitingBg && len(c.runningBgAgents) == 0 {
				finishGen = c.turnGen
			}
		}
	}
	c.mu.Unlock()
	if finishGen != 0 {
		c.finishTurn(finishGen)
	}
}

// syncTaskToTool mirrors task_* progress and terminal status onto the parent
// TOOL_KIND_TASK timeline item's SubagentDetail so the timeline card stays live.
func (c *conn) syncTaskToTool(t *nodev1.Task, ev *taskEvent) {
	if t.Kind != nodev1.TaskKind_TASK_KIND_AGENT || t.ToolItem == "" {
		return
	}
	it, ok := c.tools[t.ToolItem]
	if !ok {
		return
	}
	call := it.GetTool()
	if call == nil || call.Kind != nodev1.ToolKind_TOOL_KIND_TASK {
		return
	}
	sub := ensureSubagent(call)
	sub.SubagentId = cmp.Or(t.Name, sub.SubagentId)
	sub.SubagentType = cmp.Or(ev.SubagentType, sub.SubagentType)
	sub.Prompt = cmp.Or(ev.Prompt, sub.Prompt)
	if t.Background {
		sub.Background = true
	}
	if t.Title != "" && (call.Title == "" || call.Title == call.Name) {
		call.Title = t.Title
	}
	if t.Tokens > sub.Tokens {
		sub.Tokens = t.Tokens
	}
	if t.ToolUses > sub.ToolUses {
		sub.ToolUses = t.ToolUses
	}
	if ev.Summary != "" {
		sub.Progress = ev.Summary
	} else if ev.LastToolName != "" {
		sub.Progress = l10n.T("Using ") + ev.LastToolName
	} else if t.Summary != "" && sub.Progress == "" {
		sub.Progress = t.Summary
	}
	switch t.State {
	case nodev1.TaskState_TASK_STATE_COMPLETED:
		if call.Status == nodev1.ToolStatus_TOOL_STATUS_RUNNING {
			call.Status = nodev1.ToolStatus_TOOL_STATUS_COMPLETED
		}
		if call.Output == "" && t.Summary != "" {
			call.Output = t.Summary
		}
	case nodev1.TaskState_TASK_STATE_FAILED:
		call.Status = nodev1.ToolStatus_TOOL_STATUS_FAILED
		if call.Output == "" && t.Summary != "" {
			call.Output = t.Summary
		}
	case nodev1.TaskState_TASK_STATE_STOPPED:
		call.Status = nodev1.ToolStatus_TOOL_STATUS_CANCELED
	}
	c.emitItem(it)
}

func ensureSubagent(call *nodev1.ToolCall) *nodev1.SubagentDetail {
	if sub := call.GetSubagent(); sub != nil {
		return sub
	}
	sub := &nodev1.SubagentDetail{}
	call.Detail = &nodev1.ToolCall_Subagent{Subagent: sub}
	return sub
}

// taskOf is the task of that id, new and running when the CLI did not name
// it before.
func (c *conn) taskOf(id string) *nodev1.Task {
	t, ok := c.tasks[id]
	if !ok {
		t = &nodev1.Task{Name: id, State: nodev1.TaskState_TASK_STATE_RUNNING, CreateTime: timestamppb.Now(), Stoppable: true}
		c.tasks[id] = t
	}
	return t
}

func usedBy(t *nodev1.Task, u *taskUsage) {
	if u != nil {
		t.Tokens, t.ToolUses = u.TotalTokens, u.ToolUses
	}
}

// setState moves t to state; it ends at the first state past running.
func setState(t *nodev1.Task, state nodev1.TaskState) {
	t.State = state
	if state != nodev1.TaskState_TASK_STATE_RUNNING && t.EndTime == nil {
		t.EndTime = timestamppb.Now()
	}
}

// backgroundTasks marks the known tasks of the live background set. The
// set's order against the task_* messages is not guaranteed, so it tells
// nothing about which tasks ended.
func (c *conn) backgroundTasks(set *backgroundTasks) {
	for _, entry := range set.Tasks {
		if t, ok := c.tasks[entry.TaskID]; ok && !t.Background {
			t.Background = true
			c.emitTask(t)
			c.syncBgAgent(t)
		}
	}
}

func (c *conn) emitTask(t *nodev1.Task) {
	c.emit(driver.TaskUpdate{Task: proto.Clone(t).(*nodev1.Task)})
}

func (c *conn) StopTask(id string) <-chan error {
	c.mu.Lock()
	c.stoppingTasks[id] = true
	c.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		err := c.call(map[string]any{"subtype": "stop_task", "task_id": id}, nil)
		if err != nil {
			c.mu.Lock()
			delete(c.stoppingTasks, id)
			c.mu.Unlock()
		}
		done <- err
	}()
	return done
}

// TaskOutput reads the end of a shell or Monitor task's output; the CLI
// refuses it for other tasks.
func (c *conn) TaskOutput(id string) <-chan driver.TaskOutput {
	done := make(chan driver.TaskOutput, 1)
	go func() {
		var out struct {
			Output string `json:"output"`
		}
		err := c.call(map[string]any{"subtype": "get_task_output", "task_id": id}, func(resp json.RawMessage) {
			json.Unmarshal(resp, &out)
		})
		done <- driver.TaskOutput{Text: out.Output, Err: err}
	}()
	return done
}
