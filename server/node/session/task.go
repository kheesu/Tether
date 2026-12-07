package session

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/store"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// taskID is the agent's own id of a task named "sessions/{s}/tasks/{t}".
func taskID(name string) string {
	_, id, _ := strings.Cut(name, "/tasks/")
	return id
}

// taskUpdated takes a task the driver reports whole, named by its id alone.
func (s *Session) taskUpdated(t *nodev1.Task) {
	s.lastProgress = s.mgr.now()
	t.Name = s.data.Name + "/tasks/" + t.Name
	s.putTask(t)
}

// putTask keeps the task, persists it and publishes it.
func (s *Session) putTask(t *nodev1.Task) {
	s.tasks[taskID(t.Name)] = t
	if err := s.mgr.store.PutTask(s.id, t); err != nil {
		slog.Error("persist task", "task", t.Name, "err", err)
	}
	if t.EndTime != nil {
		s.pruneTasks()
	}
	s.mgr.publish(&nodev1.Event{Kind: &nodev1.Event_Task{Task: &nodev1.TaskChanged{Task: proto.Clone(t).(*nodev1.Task)}}})
}

// pruneTasks forgets the ended tasks past the latest store.KeptTasks, as
// the store does.
func (s *Session) pruneTasks() {
	var ended []*nodev1.Task
	for _, t := range s.tasks {
		if t.EndTime != nil {
			ended = append(ended, t)
		}
	}
	if len(ended) <= store.KeptTasks {
		return
	}
	slices.SortFunc(ended, func(a, b *nodev1.Task) int { return b.EndTime.AsTime().Compare(a.EndTime.AsTime()) })
	for _, t := range ended[store.KeptTasks:] {
		delete(s.tasks, taskID(t.Name))
	}
}

// endTasks stops the tasks still running: they ended with the agent process.
func (s *Session) endTasks() {
	now := timestamppb.Now()
	for _, t := range s.tasks {
		if t.State == nodev1.TaskState_TASK_STATE_RUNNING {
			t.State, t.EndTime = nodev1.TaskState_TASK_STATE_STOPPED, now
			s.putTask(t)
		}
	}
}

func (s *Session) taskList() []*nodev1.Task {
	var out []*nodev1.Task
	s.look(context.Background(), func() error {
		for _, t := range s.tasks {
			out = append(out, proto.Clone(t).(*nodev1.Task))
		}
		return nil
	})
	return out
}

// StopTask asks the agent to stop the task and waits until it agreed.
func (s *Session) StopTask(ctx context.Context, id string) error {
	var stopped <-chan error
	err := s.do(ctx, func() error {
		tasks, err := s.taskConn(id, l10n.T("This agent can't stop tasks"))
		if err != nil {
			return err
		}
		stopped = tasks.StopTask(id)
		return nil
	})
	if err != nil {
		return err
	}
	refused, err := await(ctx, stopped, l10n.T("The agent didn't answer the stop request"))
	if err != nil {
		return err
	}
	return refused
}

// TaskOutput returns the end of the task's output, as the agent keeps it.
func (s *Session) TaskOutput(ctx context.Context, id string) (string, error) {
	var output <-chan driver.TaskOutput
	err := s.do(ctx, func() error {
		tasks, err := s.taskConn(id, l10n.T("This agent can't read task output"))
		if err != nil {
			return err
		}
		output = tasks.TaskOutput(id)
		return nil
	})
	if err != nil {
		return "", err
	}
	out, err := await(ctx, output, l10n.T("The agent gave no task output"))
	if err != nil {
		return "", err
	}
	return out.Text, out.Err
}

// taskConn returns the running agent process to ask about the task;
// unable tells why when its agent cannot be asked.
func (s *Session) taskConn(id, unable string) (driver.Tasks, error) {
	if _, ok := s.tasks[id]; !ok {
		return nil, connect.Errorf(connect.CodeNotFound, "%s/tasks/%s not found", s.data.Name, id)
	}
	if s.conn == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The agent process is not running"))
	}
	tasks, ok := s.conn.(driver.Tasks)
	if !ok {
		return nil, connect.NewError(connect.CodeFailedPrecondition, unable)
	}
	return tasks, nil
}

// ListTasks returns the tasks of the session with the name, or of every
// session when it is empty, oldest first.
func (m *Manager) ListTasks(session string) []*nodev1.Task {
	var out []*nodev1.Task
	for _, s := range m.all() {
		if session == "" || s.id == idOf(session) {
			out = append(out, s.taskList()...)
		}
	}
	slices.SortFunc(out, func(a, b *nodev1.Task) int {
		return cmp.Or(a.CreateTime.AsTime().Compare(b.CreateTime.AsTime()), strings.Compare(a.Name, b.Name))
	})
	return out
}
