package node

import (
	"context"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/knowledge"
	"github.com/kheesu/tether/server/node/session"
)

// The Connect handlers of KnowledgeService. They only translate requests; the
// behavior lives in knowledge.Manager.
type knowledgeService struct{ n *Node }

func (s knowledgeService) GetKnowledge(ctx context.Context, req *nodev1.GetKnowledgeRequest) (*nodev1.GetKnowledgeResponse, error) {
	return s.n.knowledge.Get(req.Workspace)
}

func (s knowledgeService) CreateNote(ctx context.Context, req *nodev1.CreateNoteRequest) (*nodev1.CreateNoteResponse, error) {
	note, err := s.n.knowledge.CreateNote(req)
	if err != nil {
		return nil, err
	}
	return &nodev1.CreateNoteResponse{Note: note}, nil
}

func (s knowledgeService) UpdateNote(ctx context.Context, req *nodev1.UpdateNoteRequest) (*nodev1.UpdateNoteResponse, error) {
	note, err := s.n.knowledge.UpdateNote(req)
	if err != nil {
		return nil, err
	}
	return &nodev1.UpdateNoteResponse{Note: note}, nil
}

func (s knowledgeService) DeleteNote(ctx context.Context, req *nodev1.DeleteNoteRequest) (*nodev1.DeleteNoteResponse, error) {
	return &nodev1.DeleteNoteResponse{}, s.n.knowledge.DeleteNote(req.Name)
}

func (s knowledgeService) CreateTodo(ctx context.Context, req *nodev1.CreateTodoRequest) (*nodev1.CreateTodoResponse, error) {
	todo, err := s.n.knowledge.CreateTodo(req)
	if err != nil {
		return nil, err
	}
	return &nodev1.CreateTodoResponse{Todo: todo}, nil
}

func (s knowledgeService) UpdateTodo(ctx context.Context, req *nodev1.UpdateTodoRequest) (*nodev1.UpdateTodoResponse, error) {
	todo, err := s.n.knowledge.UpdateTodo(req)
	if err != nil {
		return nil, err
	}
	return &nodev1.UpdateTodoResponse{Todo: todo}, nil
}

func (s knowledgeService) DeleteTodo(ctx context.Context, req *nodev1.DeleteTodoRequest) (*nodev1.DeleteTodoResponse, error) {
	return &nodev1.DeleteTodoResponse{}, s.n.knowledge.DeleteTodo(req.Name)
}

func (s knowledgeService) ReorderTodos(ctx context.Context, req *nodev1.ReorderTodosRequest) (*nodev1.ReorderTodosResponse, error) {
	return &nodev1.ReorderTodosResponse{}, s.n.knowledge.ReorderTodos(req.Workspace, req.Names)
}

func (s knowledgeService) ClearDoneTodos(ctx context.Context, req *nodev1.ClearDoneTodosRequest) (*nodev1.ClearDoneTodosResponse, error) {
	removed, err := s.n.knowledge.ClearDoneTodos(req.Workspace)
	if err != nil {
		return nil, err
	}
	return &nodev1.ClearDoneTodosResponse{Removed: removed}, nil
}

func (s knowledgeService) CreatePlan(ctx context.Context, req *nodev1.CreatePlanRequest) (*nodev1.CreatePlanResponse, error) {
	plan, err := s.n.knowledge.CreatePlan(req)
	if err != nil {
		return nil, err
	}
	return &nodev1.CreatePlanResponse{Plan: plan}, nil
}

func (s knowledgeService) ReadPlan(ctx context.Context, req *nodev1.ReadPlanRequest) (*nodev1.ReadPlanResponse, error) {
	return s.n.knowledge.ReadPlan(req.Name)
}

func (s knowledgeService) WritePlan(ctx context.Context, req *nodev1.WritePlanRequest) (*nodev1.WritePlanResponse, error) {
	return s.n.knowledge.WritePlan(req)
}

func (s knowledgeService) DeletePlan(ctx context.Context, req *nodev1.DeletePlanRequest) (*nodev1.DeletePlanResponse, error) {
	return &nodev1.DeletePlanResponse{}, s.n.knowledge.DeletePlan(req.Name)
}

func (s knowledgeService) SetPlanSession(ctx context.Context, req *nodev1.SetPlanSessionRequest) (*nodev1.SetPlanSessionResponse, error) {
	plan, err := s.n.knowledge.SetPlanSession(req.Name, req.Session)
	if err != nil {
		return nil, err
	}
	return &nodev1.SetPlanSessionResponse{Plan: plan}, nil
}

func (s knowledgeService) ListAgentMemory(ctx context.Context, req *nodev1.ListAgentMemoryRequest) (*nodev1.ListAgentMemoryResponse, error) {
	files, err := s.n.knowledge.ListAgentMemory(req.Workspace)
	if err != nil {
		return nil, err
	}
	return &nodev1.ListAgentMemoryResponse{Files: files}, nil
}

// sessionKnowledge adapts knowledge.Manager to session.Knowledge.
type sessionKnowledge struct{ m *knowledge.Manager }

func (k sessionKnowledge) ValidatePins(workspace string, names []string) error {
	return k.m.ValidatePins(workspace, names)
}

func (k sessionKnowledge) ResolvePins(workspace string, names []string) ([]session.PinnedItem, error) {
	pins, err := k.m.ResolvePins(workspace, names)
	if err != nil {
		return nil, err
	}
	out := make([]session.PinnedItem, len(pins))
	for i, p := range pins {
		out[i] = session.PinnedItem{
			Name:  p.Name,
			Kind:  p.Kind,
			Title: p.Title,
			Path:  p.Path,
			Body:  p.Body,
		}
	}
	return out, nil
}
