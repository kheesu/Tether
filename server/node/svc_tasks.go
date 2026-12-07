package node

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/session"
)

// The task methods of sessionService: ListTasks, StopTask, GetTaskOutput.
// They only translate requests; the behavior lives in session.Manager.

func (s sessionService) ListTasks(ctx context.Context, req *nodev1.ListTasksRequest) (*nodev1.ListTasksResponse, error) {
	return &nodev1.ListTasksResponse{Tasks: s.n.sessions.ListTasks(req.Session)}, nil
}

func (s sessionService) StopTask(ctx context.Context, req *nodev1.StopTaskRequest) (*nodev1.StopTaskResponse, error) {
	sess, id, err := s.task(req.Name)
	if err != nil {
		return nil, err
	}
	return &nodev1.StopTaskResponse{}, sess.StopTask(ctx, id)
}

func (s sessionService) GetTaskOutput(ctx context.Context, req *nodev1.GetTaskOutputRequest) (*nodev1.GetTaskOutputResponse, error) {
	sess, id, err := s.task(req.Name)
	if err != nil {
		return nil, err
	}
	text, err := sess.TaskOutput(ctx, id)
	if err != nil {
		return nil, err
	}
	return &nodev1.GetTaskOutputResponse{Text: text}, nil
}

// task finds the session of a task named "sessions/{s}/tasks/{t}" and
// returns it with the task's id.
func (s sessionService) task(name string) (*session.Session, string, error) {
	sessionName, id, ok := strings.Cut(name, "/tasks/")
	if !ok || id == "" {
		return nil, "", connect.Errorf(connect.CodeInvalidArgument, "%q is not a task name", name)
	}
	sess, err := s.n.sessions.Get(sessionName)
	return sess, id, err
}
