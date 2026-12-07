package session

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/store"
)

// tasksDriver starts conversations whose agent can stop and read tasks.
type tasksDriver struct {
	*fakeDriver
	mu      sync.Mutex
	stopped []string
}

func (d *tasksDriver) Start(ctx context.Context, spec driver.Spec) (driver.Conn, error) {
	c, err := d.fakeDriver.Start(ctx, spec)
	return tasksConn{c.(*fakeConn), d}, err
}

type tasksConn struct {
	*fakeConn
	d *tasksDriver
}

func (c tasksConn) StopTask(id string) <-chan error {
	c.d.mu.Lock()
	c.d.stopped = append(c.d.stopped, id)
	c.d.mu.Unlock()
	ch := make(chan error, 1)
	ch <- nil
	return ch
}

func (c tasksConn) TaskOutput(id string) <-chan driver.TaskOutput {
	ch := make(chan driver.TaskOutput, 1)
	ch <- driver.TaskOutput{Text: "output of " + id}
	return ch
}

func (p *published) matching(match func(*nodev1.Event) bool) []*nodev1.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []*nodev1.Event
	for _, ev := range p.events {
		if match(ev) {
			out = append(out, ev)
		}
	}
	return out
}

func running(id string) driver.TaskUpdate {
	return driver.TaskUpdate{Task: &nodev1.Task{
		Name:       id,
		Kind:       nodev1.TaskKind_TASK_KIND_SHELL,
		State:      nodev1.TaskState_TASK_STATE_RUNNING,
		CreateTime: timestamppb.Now(),
	}}
}

func ended(id string, at time.Time) driver.TaskUpdate {
	u := running(id)
	u.Task.State, u.Task.EndTime = nodev1.TaskState_TASK_STATE_COMPLETED, timestamppb.New(at)
	return u
}

func taskNames(tasks []*nodev1.Task) []string {
	var out []string
	for _, t := range tasks {
		out = append(out, t.Name)
	}
	return out
}

func storedTasks(t *testing.T, st *store.Store) map[string]*nodev1.Task {
	t.Helper()
	tasks, err := st.Tasks()
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]*nodev1.Task)
	for _, task := range tasks {
		out[task.Task.Name] = task.Task
	}
	return out
}

// Tasks the driver reports are named, stored, published and listed; the
// running ones stop when the agent process exits.
func TestTasks(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	st := openStore(t)
	m, p := startManager(t, st, d)
	s, data := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	_, other := create(t, m, &nodev1.CreateSessionRequest{})
	d.conn(0).emit(running("b1"), ended("a1", time.Now()))

	b1, a1 := data.Name+"/tasks/b1", data.Name+"/tasks/a1"
	eventually(t, "the tasks", func() bool { return len(m.ListTasks("")) == 2 })
	if got := taskNames(m.ListTasks(data.Name)); !slices.Equal(got, []string{b1, a1}) {
		t.Errorf("tasks of the session %v", got)
	}
	if got := m.ListTasks(other.Name); len(got) != 0 {
		t.Errorf("tasks of the other session %v", got)
	}
	if got := p.matching(func(ev *nodev1.Event) bool { return ev.GetTask() != nil }); len(got) != 2 || got[0].GetTask().Task.Name != b1 {
		t.Errorf("published %v", got)
	}
	if stored := storedTasks(t, st); len(stored) != 2 || stored[b1].State != nodev1.TaskState_TASK_STATE_RUNNING {
		t.Errorf("stored %v", stored)
	}

	d.conn(0).Close()
	waitState(t, s, nodev1.SessionState_SESSION_STATE_FAILED)
	eventually(t, "the task stopped", func() bool {
		return storedTasks(t, st)[b1].GetState() == nodev1.TaskState_TASK_STATE_STOPPED
	})
	for _, task := range m.ListTasks("") {
		if task.EndTime == nil {
			t.Errorf("task %v has no end", task)
		}
		if task.Name == a1 && task.State != nodev1.TaskState_TASK_STATE_COMPLETED {
			t.Errorf("an ended task changed: %v", task)
		}
	}

	if err := m.Delete(t.Context(), data.Name, false); err != nil {
		t.Fatal(err)
	}
	if stored := storedTasks(t, st); len(stored) != 0 {
		t.Errorf("tasks of a deleted session %v", stored)
	}
}

// Interrupting a turn settles leftover RUNNING tools to CANCELED while leaving
// tools bound to a still-running Task (and its child tools) untouched.
func TestSettleRunningToolsOnInterrupt(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	c := d.conn(0)
	c.emit(
		driver.Upsert{Item: &nodev1.Item{
			Id: "fg-tool",
			Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
				Name: "Bash", Kind: nodev1.ToolKind_TOOL_KIND_SHELL, Status: nodev1.ToolStatus_TOOL_STATUS_RUNNING,
			}},
		}},
		driver.Upsert{Item: &nodev1.Item{
			Id: "bg-tool",
			Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
				Name: "Agent", Kind: nodev1.ToolKind_TOOL_KIND_TASK, Status: nodev1.ToolStatus_TOOL_STATUS_RUNNING,
			}},
		}},
		driver.TaskUpdate{Task: &nodev1.Task{
			Name:       "bg-1",
			Kind:       nodev1.TaskKind_TASK_KIND_AGENT,
			ToolItem:   "bg-tool",
			Background: true,
			State:      nodev1.TaskState_TASK_STATE_RUNNING,
			CreateTime: timestamppb.Now(),
		}},
		driver.Upsert{Item: &nodev1.Item{
			Id:           "bg-child",
			ParentToolId: "bg-tool",
			Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
				Name: "Bash", Kind: nodev1.ToolKind_TOOL_KIND_SHELL, Status: nodev1.ToolStatus_TOOL_STATUS_RUNNING,
			}},
		}},
	)
	eventually(t, "tools and task recorded", func() bool {
		v, _ := s.View(t.Context(), 0)
		return len(m.ListTasks("")) == 1 && slices.ContainsFunc(v.Items, func(it *nodev1.Item) bool { return it.Id == "bg-child" })
	})

	if err := s.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)

	v, err := s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]nodev1.ToolStatus{}
	for _, it := range v.Items {
		if call := it.GetTool(); call != nil {
			status[it.Id] = call.Status
		}
	}
	if status["fg-tool"] != nodev1.ToolStatus_TOOL_STATUS_CANCELED {
		t.Errorf("fg-tool status = %v, want CANCELED", status["fg-tool"])
	}
	if status["bg-tool"] != nodev1.ToolStatus_TOOL_STATUS_RUNNING {
		t.Errorf("bg-tool status = %v, want RUNNING", status["bg-tool"])
	}
	if status["bg-child"] != nodev1.ToolStatus_TOOL_STATUS_RUNNING {
		t.Errorf("bg-child status = %v, want RUNNING", status["bg-child"])
	}
}

// A node that stopped left tasks RUNNING: they load STOPPED. Without an
// agent process a task cannot be stopped or read.
func TestStoredTasks(t *testing.T) {
	st := openStore(t)
	if err := st.PutSession("s1", &nodev1.Session{Name: "sessions/s1", Agent: "fake", State: nodev1.SessionState_SESSION_STATE_IDLE}, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.PutTask("s1", &nodev1.Task{Name: "sessions/s1/tasks/b1", State: nodev1.TaskState_TASK_STATE_RUNNING}); err != nil {
		t.Fatal(err)
	}
	m, _ := startManager(t, st, &fakeDriver{catalog: testCatalog()})
	tasks := m.ListTasks("sessions/s1")
	if len(tasks) != 1 || tasks[0].State != nodev1.TaskState_TASK_STATE_STOPPED || tasks[0].EndTime == nil {
		t.Errorf("loaded %v", tasks)
	}
	if got := storedTasks(t, st)["sessions/s1/tasks/b1"]; got.GetState() != nodev1.TaskState_TASK_STATE_STOPPED {
		t.Errorf("stored %v", got)
	}

	s, _ := m.Get("sessions/s1")
	if err := s.StopTask(t.Context(), "b1"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("stop without a process: %v", err)
	}
	if _, err := s.TaskOutput(t.Context(), "b1"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("output without a process: %v", err)
	}
	if err := s.StopTask(t.Context(), "nope"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("stop an unknown task: %v", err)
	}
}

func TestStopTask(t *testing.T) {
	d := &tasksDriver{fakeDriver: &fakeDriver{catalog: testCatalog()}}
	p := new(published)
	m, err := NewManager(t.Context(), openStore(t), p.publish, dirs(t.TempDir()), fakeAttachments{}, map[string]driver.Driver{"fake": d}, []string{"fake"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	d.conn(0).emit(running("b1"))
	eventually(t, "the task", func() bool { return len(m.ListTasks("")) == 1 })

	if err := s.StopTask(t.Context(), "b1"); err != nil {
		t.Fatal(err)
	}
	if d.stopped[0] != "b1" {
		t.Errorf("stopped %v", d.stopped)
	}
	if out, err := s.TaskOutput(t.Context(), "b1"); err != nil || out != "output of b1" {
		t.Errorf("output %q, %v", out, err)
	}

	// An agent that has no tasks of its own cannot stop them.
	plain := &fakeDriver{catalog: testCatalog()}
	m = newManager(t, plain)
	s, _ = create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	plain.conn(0).emit(running("b1"))
	eventually(t, "the task", func() bool { return len(m.ListTasks("")) == 1 })
	if err := s.StopTask(t.Context(), "b1"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("stop by an agent without tasks: %v", err)
	}
}

// A session keeps its latest store.KeptTasks ended tasks and those running.
func TestTasksPruned(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	st := openStore(t)
	m, _ := startManager(t, st, d)
	_, data := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	start := time.Now()
	evs := []driver.Event{running("live")}
	for i := range store.KeptTasks + 2 {
		evs = append(evs, ended(fmt.Sprint("t", i), start.Add(time.Duration(i)*time.Second)))
	}
	d.conn(0).emit(evs...)
	last := data.Name + fmt.Sprint("/tasks/t", store.KeptTasks+1)
	eventually(t, "the last task", func() bool { return slices.Contains(taskNames(m.ListTasks("")), last) })
	names := taskNames(m.ListTasks(""))
	if len(names) != store.KeptTasks+1 || slices.Contains(names, data.Name+"/tasks/t0") || slices.Contains(names, data.Name+"/tasks/t1") ||
		!slices.Contains(names, data.Name+"/tasks/live") {
		t.Errorf("%d tasks kept", len(names))
	}
	if stored := storedTasks(t, st); len(stored) != len(names) {
		t.Errorf("%d tasks stored, %d kept", len(stored), len(names))
	}
}

func TestCommands(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m, p := startManager(t, openStore(t), d)
	s, data := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	view, err := s.View(t.Context(), 0)
	if err != nil || len(view.Commands) != 0 {
		t.Errorf("commands before the agent told them %v, %v", view.GetCommands(), err)
	}
	list := []*nodev1.SlashCommand{{Name: "compact", ArgumentHint: "<instructions>"}, {Name: "review"}}
	d.conn(0).emit(driver.Commands{List: list})
	eventually(t, "the commands", func() bool {
		view, _ := s.View(t.Context(), 0)
		return len(view.Commands) == 2
	})
	view, _ = s.View(t.Context(), 0)
	if !proto.Equal(view.Commands[0], list[0]) {
		t.Errorf("view commands %v", view.Commands)
	}
	got := p.matching(func(ev *nodev1.Event) bool { return ev.GetCommands() != nil })
	if len(got) != 1 || got[0].GetCommands().Session != data.Name || len(got[0].GetCommands().Commands) != 2 {
		t.Errorf("published %v", got)
	}
}

func TestContextCategories(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	categories := []*nodev1.ContextCategory{
		{Id: "messages", Tokens: 9200, Kind: nodev1.ContextCategoryKind_CONTEXT_CATEGORY_KIND_USED},
		{Id: "free_space", Tokens: 740000, Kind: nodev1.ContextCategoryKind_CONTEXT_CATEGORY_KIND_FREE},
	}
	d.conn(0).emit(driver.Context{UsedTokens: 9200, WindowTokens: 800000, Categories: categories, CompactThreshold: 767000})
	eventually(t, "the categories", func() bool {
		c := s.snapshot().Context
		return len(c.GetCategories()) == 2 && c.CompactThreshold == 767000
	})
	// A report without a breakdown replaces it whole.
	d.conn(0).emit(driver.Context{UsedTokens: 100, WindowTokens: 800000})
	eventually(t, "the categories gone", func() bool {
		c := s.snapshot().Context
		return c.UsedTokens == 100 && len(c.Categories) == 0 && c.CompactThreshold == 0
	})
}

// Pinning and archiving leave the conversation's update time; talking on
// brings an archived session back.
func TestPinAndArchive(t *testing.T) {
	m := newManager(t, &fakeDriver{catalog: testCatalog()})
	s, data := create(t, m, &nodev1.CreateSessionRequest{})
	yes := true
	updated, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Name: data.Name, Pinned: &yes, Archived: &yes})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Pinned || updated.ArchiveTime == nil || !proto.Equal(updated.UpdateTime, data.UpdateTime) {
		t.Errorf("pinned and archived %v", updated)
	}
	no := false
	if updated, err = s.Update(t.Context(), &nodev1.UpdateSessionRequest{Name: data.Name, Archived: &no}); err != nil || updated.ArchiveTime != nil || !updated.Pinned {
		t.Errorf("brought back %v, %v", updated, err)
	}

	if _, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Name: data.Name, Archived: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(t.Context(), "hi", nil); err != nil {
		t.Fatal(err)
	}
	if snap := waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE); snap.ArchiveTime != nil || proto.Equal(snap.UpdateTime, data.UpdateTime) {
		t.Errorf("after a message %v", snap)
	}
}

// A disabled agent is offered with the reason and not probed, also when the
// stored settings disable it before the manager starts.
func TestSetDisabled(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m, p := startManager(t, openStore(t), d)
	eventually(t, "the probe", func() bool { return len(p.agents()) == 1 })
	m.SetDisabled(map[string]bool{"fake": true})
	if got := p.agents(); len(got) != 2 || got[1][0].UnavailableReason != disabledReason || len(got[1][0].Models) == 0 {
		t.Errorf("published %v", got)
	}
	if list := m.RefreshAgents(t.Context(), true); list[0].UnavailableReason != disabledReason {
		t.Errorf("refreshed %v", list)
	}
	if _, err := m.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "fake"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("create with a disabled agent: %v", err)
	}
	m.SetDisabled(nil)
	if list := m.RefreshAgents(t.Context(), false); list[0].UnavailableReason != "" {
		t.Errorf("enabled again %v", list)
	}
	m.Close()
	if n := d.probes.Load(); n != 1 {
		t.Errorf("%d probes", n)
	}

	st := openStore(t)
	if err := st.PutNodeSettings(&nodev1.NodeSettings{Agents: map[string]*nodev1.AgentSettings{"fake": {Disabled: true}}}); err != nil {
		t.Fatal(err)
	}
	d = &fakeDriver{catalog: testCatalog()}
	m, _ = startManager(t, st, d)
	if a, _ := m.agent("fake"); a.UnavailableReason != disabledReason {
		t.Errorf("agent %v", a)
	}
	m.Close()
	if n := d.probes.Load(); n != 0 {
		t.Errorf("%d probes of a disabled agent", n)
	}
}

// A new driver serves the next agent process and is probed; a process
// already running keeps its driver.
func TestSetDriver(t *testing.T) {
	old := &fakeDriver{catalog: testCatalog()}
	m, p := startManager(t, openStore(t), old)
	eventually(t, "the probe", func() bool { return len(p.agents()) == 1 })
	busy, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "hi"})
	waitState(t, busy, nodev1.SessionState_SESSION_STATE_IDLE)

	catalog := testCatalog()
	catalog.Models = []*nodev1.AgentModel{{Id: "opus"}, {Id: "haiku"}}
	next := &fakeDriver{catalog: catalog}
	m.SetDriver("fake", next)
	m.Reprobe("fake")
	eventually(t, "the new catalog", func() bool {
		a, _ := m.agent("fake")
		return len(a.Models) == 2 && a.Models[1].Id == "haiku"
	})
	if n := next.probes.Load(); n != 1 {
		t.Errorf("%d probes of the new driver", n)
	}

	if err := busy.Send(t.Context(), "again", nil); err != nil {
		t.Fatal(err)
	}
	create(t, m, &nodev1.CreateSessionRequest{Text: "hi"})
	old.mu.Lock()
	oldStarts := len(old.conns)
	old.mu.Unlock()
	next.mu.Lock()
	nextStarts := len(next.conns)
	next.mu.Unlock()
	if oldStarts != 1 || nextStarts != 1 {
		t.Errorf("%d processes of the old driver, %d of the new", oldStarts, nextStarts)
	}
}
