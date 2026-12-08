// Package knowledge manages per-workspace notes, project todos, Markdown plans
// under .tether/plans/, and agent memory file discovery.
package knowledge

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/internal/ids"
	"github.com/kheesu/tether/server/node/files"
	"github.com/kheesu/tether/server/node/store"
	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

// Workspaces resolves workspace resource names to directories.
type Workspaces interface {
	Path(name string) (string, error)
}

// Pin is a resolved note or plan attached to a session.
type Pin struct {
	Name  string
	Kind  string // "note" or "plan"
	Title string
	Path  string // absolute slash path for plans
	Body  string
}

type cachedPlan struct {
	modTime  time.Time
	size     int64
	title    string
	progress *nodev1.PlanProgress
}

type Manager struct {
	store       *store.Store
	workspaces  Workspaces
	publish     func(*nodev1.Event)
	knownAgents func() map[string]bool

	mu        sync.Mutex
	planCache map[string]cachedPlan
}

func NewManager(st *store.Store, ws Workspaces, publish func(*nodev1.Event), knownAgents func() map[string]bool) *Manager {
	return &Manager{
		store:       st,
		workspaces:  ws,
		publish:     publish,
		knownAgents: knownAgents,
		planCache:   make(map[string]cachedPlan),
	}
}

func (m *Manager) emit(workspace string) {
	m.publish(&nodev1.Event{
		Kind: &nodev1.Event_Knowledge{Knowledge: &nodev1.KnowledgeChanged{Workspace: workspace}},
	})
}

func (m *Manager) Get(workspace string) (*nodev1.GetKnowledgeResponse, error) {
	wsDir, err := m.workspaces.Path(workspace)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	notes, err := m.store.KnowledgeNotes(workspace)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(notes, func(a, b *nodev1.Note) int {
		return cmp.Or(
			cmp.Compare(b.UpdateTime.AsTime().UnixNano(), a.UpdateTime.AsTime().UnixNano()),
			cmp.Compare(b.CreateTime.AsTime().UnixNano(), a.CreateTime.AsTime().UnixNano()),
			cmp.Compare(b.Name, a.Name),
		)
	})

	todos, err := m.store.KnowledgeTodos(workspace)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(todos, func(a, b *nodev1.ProjectTodo) int {
		if a.Done != b.Done {
			if a.Done {
				return 1
			}
			return -1
		}
		return 0
	})

	storedPlans, err := m.store.KnowledgePlans(workspace)
	if err != nil {
		return nil, err
	}
	plans := make([]*nodev1.Plan, 0, len(storedPlans))
	for _, row := range storedPlans {
		p, ok, err := m.buildPlanLocked(wsDir, row)
		if err != nil {
			return nil, err
		}
		if ok {
			plans = append(plans, p)
		}
	}
	slices.SortFunc(plans, func(a, b *nodev1.Plan) int {
		return cmp.Or(
			cmp.Compare(b.UpdateTime.AsTime().UnixNano(), a.UpdateTime.AsTime().UnixNano()),
			cmp.Compare(b.CreateTime.AsTime().UnixNano(), a.CreateTime.AsTime().UnixNano()),
			cmp.Compare(b.Name, a.Name),
		)
	})

	return &nodev1.GetKnowledgeResponse{
		Notes: notes,
		Todos: todos,
		Plans: plans,
	}, nil
}

func (m *Manager) CreateNote(req *nodev1.CreateNoteRequest) (*nodev1.Note, error) {
	if _, err := m.workspaces.Path(req.Workspace); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Body) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The note can't be empty"))
	}
	source := req.Source
	if source == nodev1.NoteSource_NOTE_SOURCE_UNSPECIFIED {
		source = nodev1.NoteSource_NOTE_SOURCE_MANUAL
	}
	now := timestamppb.Now()
	id := ids.New()
	note := &nodev1.Note{
		Name:          resourceName(req.Workspace, "notes", id),
		Body:          req.Body,
		Source:        source,
		OriginSession: req.OriginSession,
		OriginItem:    req.OriginItem,
		CreateTime:    now,
		UpdateTime:    now,
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.PutKnowledgeNote(req.Workspace, id, note); err != nil {
		return nil, err
	}
	m.emit(req.Workspace)
	return note, nil
}

func (m *Manager) UpdateNote(req *nodev1.UpdateNoteRequest) (*nodev1.Note, error) {
	ws, id, err := parseResource(req.Name, "notes")
	if err != nil {
		return nil, err
	}
	if _, err := m.workspaces.Path(ws); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	note, ok, err := m.store.KnowledgeNote(ws, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, connect.Errorf(connect.CodeNotFound, l10n.T("Note %s not found"), req.Name)
	}
	if req.Body != nil {
		if strings.TrimSpace(*req.Body) == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The note can't be empty"))
		}
		note.Body = *req.Body
	}
	if req.Plan != nil {
		if *req.Plan != "" {
			if err := m.checkPlanExistsLocked(ws, *req.Plan); err != nil {
				return nil, err
			}
		}
		note.Plan = *req.Plan
	}
	note.UpdateTime = timestamppb.Now()
	if err := m.store.PutKnowledgeNote(ws, id, note); err != nil {
		return nil, err
	}
	m.emit(ws)
	return note, nil
}

func (m *Manager) DeleteNote(name string) error {
	ws, id, err := parseResource(name, "notes")
	if err != nil {
		return err
	}
	if _, err := m.workspaces.Path(ws); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	deleted, err := m.store.DeleteKnowledgeNote(ws, id)
	if err != nil {
		return err
	}
	if !deleted {
		return connect.Errorf(connect.CodeNotFound, l10n.T("Note %s not found"), name)
	}
	m.emit(ws)
	return nil
}

func (m *Manager) CreateTodo(req *nodev1.CreateTodoRequest) (*nodev1.ProjectTodo, error) {
	if _, err := m.workspaces.Path(req.Workspace); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The to-do can't be empty"))
	}
	deps := dedupStrings(req.DependsOn)

	m.mu.Lock()
	defer m.mu.Unlock()
	if req.Plan != "" {
		if err := m.checkPlanExistsLocked(req.Workspace, req.Plan); err != nil {
			return nil, err
		}
	}
	if len(deps) > 0 {
		todos, err := m.store.KnowledgeTodos(req.Workspace)
		if err != nil {
			return nil, err
		}
		if err := validateTodoDeps("", req.Plan, deps, indexTodos(todos)); err != nil {
			return nil, err
		}
	}
	id := ids.New()
	todo := &nodev1.ProjectTodo{
		Name:       resourceName(req.Workspace, "todos", id),
		Text:       text,
		Plan:       req.Plan,
		DependsOn:  deps,
		CreateTime: timestamppb.Now(),
	}
	if err := m.store.PutKnowledgeTodo(req.Workspace, id, todo); err != nil {
		return nil, err
	}
	m.emit(req.Workspace)
	return todo, nil
}

func (m *Manager) UpdateTodo(req *nodev1.UpdateTodoRequest) (*nodev1.ProjectTodo, error) {
	ws, _, err := parseResource(req.Name, "todos")
	if err != nil {
		return nil, err
	}
	if _, err := m.workspaces.Path(ws); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	todos, err := m.store.KnowledgeTodos(ws)
	if err != nil {
		return nil, err
	}
	byName := indexTodos(todos)
	prev, ok := byName[req.Name]
	if !ok {
		return nil, connect.Errorf(connect.CodeNotFound, l10n.T("To-do %s not found"), req.Name)
	}
	todo := proto.Clone(prev).(*nodev1.ProjectTodo)
	if req.Text != nil {
		text := strings.TrimSpace(*req.Text)
		if text == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The to-do can't be empty"))
		}
		todo.Text = text
	}
	if req.Done != nil {
		todo.Done = *req.Done
	}
	if req.Plan != nil {
		if *req.Plan != "" {
			if err := m.checkPlanExistsLocked(ws, *req.Plan); err != nil {
				return nil, err
			}
		}
		todo.Plan = *req.Plan
	}
	if req.DependsOn != nil {
		todo.DependsOn = dedupStrings(req.DependsOn.Names)
	}
	if err := validateTodoDeps(todo.Name, todo.Plan, todo.DependsOn, byName); err != nil {
		return nil, err
	}

	updates := []*nodev1.ProjectTodo{todo}
	if todo.Plan != prev.Plan {
		for _, other := range todos {
			if other.Name == todo.Name || other.Plan == todo.Plan {
				continue
			}
			if slices.Contains(other.DependsOn, todo.Name) {
				cp := proto.Clone(other).(*nodev1.ProjectTodo)
				cp.DependsOn = slices.DeleteFunc(cp.DependsOn, func(d string) bool { return d == todo.Name })
				updates = append(updates, cp)
			}
		}
	}
	if err := m.store.UpdateKnowledgeTodos(ws, updates); err != nil {
		return nil, err
	}
	m.emit(ws)
	return todo, nil
}

func (m *Manager) DeleteTodo(name string) error {
	ws, id, err := parseResource(name, "todos")
	if err != nil {
		return err
	}
	if _, err := m.workspaces.Path(ws); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	todos, err := m.store.KnowledgeTodos(ws)
	if err != nil {
		return err
	}
	var updated []*nodev1.ProjectTodo
	for _, t := range todos {
		if t.Name == name || !slices.Contains(t.DependsOn, name) {
			continue
		}
		cp := proto.Clone(t).(*nodev1.ProjectTodo)
		cp.DependsOn = slices.DeleteFunc(cp.DependsOn, func(d string) bool { return d == name })
		updated = append(updated, cp)
	}
	removed, err := m.store.DeleteKnowledgeTodos(ws, []string{id}, updated)
	if err != nil {
		return err
	}
	if removed == 0 {
		return connect.Errorf(connect.CodeNotFound, l10n.T("To-do %s not found"), name)
	}
	m.emit(ws)
	return nil
}

func (m *Manager) ReorderTodos(workspace string, names []string) error {
	if _, err := m.workspaces.Path(workspace); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	todos, err := m.store.KnowledgeTodos(workspace)
	if err != nil {
		return err
	}
	if len(names) != len(todos) {
		return connect.NewError(connect.CodeInvalidArgument, l10n.T("The order must include all of the workspace's to-dos"))
	}
	byName := indexTodos(todos)
	seen := make(map[string]bool, len(names))
	idsList := make([]string, 0, len(names))
	for _, name := range names {
		ws, id, err := parseResource(name, "todos")
		if err != nil || ws != workspace || byName[name] == nil || seen[name] {
			return connect.NewError(connect.CodeInvalidArgument, l10n.T("The order must include all of the workspace's to-dos"))
		}
		seen[name] = true
		idsList = append(idsList, id)
	}
	if err := m.store.ReorderKnowledgeTodos(workspace, idsList); err != nil {
		return err
	}
	m.emit(workspace)
	return nil
}

func (m *Manager) ClearDoneTodos(workspace string) (int32, error) {
	if _, err := m.workspaces.Path(workspace); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	todos, err := m.store.KnowledgeTodos(workspace)
	if err != nil {
		return 0, err
	}
	doneNames := make(map[string]bool)
	var doneIDs []string
	for _, t := range todos {
		if t.Done {
			doneNames[t.Name] = true
			_, id, _ := strings.Cut(t.Name, "/todos/")
			doneIDs = append(doneIDs, id)
		}
	}
	if len(doneIDs) == 0 {
		return 0, nil
	}
	var updated []*nodev1.ProjectTodo
	for _, t := range todos {
		if t.Done {
			continue
		}
		if slices.ContainsFunc(t.DependsOn, func(d string) bool { return doneNames[d] }) {
			cp := proto.Clone(t).(*nodev1.ProjectTodo)
			cp.DependsOn = slices.DeleteFunc(cp.DependsOn, func(d string) bool { return doneNames[d] })
			updated = append(updated, cp)
		}
	}
	removed, err := m.store.DeleteKnowledgeTodos(workspace, doneIDs, updated)
	if err != nil {
		return 0, err
	}
	m.emit(workspace)
	return int32(removed), nil
}

func (m *Manager) CreatePlan(req *nodev1.CreatePlanRequest) (*nodev1.Plan, error) {
	wsDir, err := m.workspaces.Path(req.Workspace)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || strings.ContainsAny(title, "\r\n") {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The plan title can't be empty or contain line breaks"))
	}
	id := ids.New()
	filename := planSlug(title) + "-" + id + ".md"
	content := "# " + title + "\n"
	if req.Body != "" {
		content += "\n" + strings.TrimLeft(req.Body, "\r\n")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	root, err := (target.Local{}).OpenRoot(wsDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel := filepath.Join(".tether", "plans", filename)
	if err := files.WriteBytes(root, rel, []byte(content), 0o644, false); err != nil {
		return nil, err
	}
	row := store.StoredPlan{
		Workspace:  req.Workspace,
		ID:         id,
		Filename:   filename,
		CreateTime: time.Now().UnixNano(),
	}
	if err := m.store.PutKnowledgePlan(row); err != nil {
		root.Remove(rel)
		return nil, err
	}
	plan, _, err := m.buildPlanLocked(wsDir, row)
	if err != nil {
		return nil, err
	}
	m.emit(req.Workspace)
	return plan, nil
}

func (m *Manager) ReadPlan(name string) (*nodev1.ReadPlanResponse, error) {
	ws, id, err := parseResource(name, "plans")
	if err != nil {
		return nil, err
	}
	wsDir, err := m.workspaces.Path(ws)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok, err := m.store.KnowledgePlan(ws, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, connect.Errorf(connect.CodeNotFound, l10n.T("Plan %s not found"), name)
	}
	root, err := (target.Local{}).OpenRoot(wsDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel := filepath.Join(".tether", "plans", row.Filename)
	data, err := root.ReadFile(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, connect.Errorf(connect.CodeNotFound, l10n.T("Plan file not found: %s"), filepath.ToSlash(filepath.Join(wsDir, rel)))
	}
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(rel)
	if err != nil {
		return nil, err
	}
	plan := m.cacheAndBuildPlanLocked(wsDir, row, info, string(data))
	return &nodev1.ReadPlanResponse{
		Plan:   plan,
		Text:   string(data),
		Sha256: files.SHA256(data),
	}, nil
}

func (m *Manager) WritePlan(req *nodev1.WritePlanRequest) (*nodev1.WritePlanResponse, error) {
	ws, id, err := parseResource(req.Name, "plans")
	if err != nil {
		return nil, err
	}
	wsDir, err := m.workspaces.Path(ws)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok, err := m.store.KnowledgePlan(ws, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, connect.Errorf(connect.CodeNotFound, l10n.T("Plan %s not found"), req.Name)
	}
	root, err := (target.Local{}).OpenRoot(wsDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel := filepath.Join(".tether", "plans", row.Filename)
	perm := fs.FileMode(0o644)
	existed := false
	cur, err := root.ReadFile(rel)
	if err == nil {
		if files.SHA256(cur) != req.ExpectedSha256 {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, "%s", l10n.T("The plan file was changed; reload it"))
		}
		if info, serr := root.Stat(rel); serr == nil {
			perm = info.Mode().Perm()
		}
		existed = true
	} else if errors.Is(err, fs.ErrNotExist) {
		if req.ExpectedSha256 != "" {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, "%s", l10n.T("The plan file no longer exists"))
		}
	} else {
		return nil, err
	}
	data := []byte(req.Text)
	if err := files.WriteBytes(root, rel, data, perm, existed); err != nil {
		return nil, err
	}
	info, err := root.Stat(rel)
	if err != nil {
		return nil, err
	}
	plan := m.cacheAndBuildPlanLocked(wsDir, row, info, req.Text)
	m.emit(ws)
	return &nodev1.WritePlanResponse{
		Plan:   plan,
		Sha256: files.SHA256(data),
	}, nil
}

func (m *Manager) DeletePlan(name string) error {
	ws, id, err := parseResource(name, "plans")
	if err != nil {
		return err
	}
	wsDir, err := m.workspaces.Path(ws)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok, err := m.store.KnowledgePlan(ws, id)
	if err != nil {
		return err
	}
	if !ok {
		return connect.Errorf(connect.CodeNotFound, l10n.T("Plan %s not found"), name)
	}
	notes, err := m.store.KnowledgeNotes(ws)
	if err != nil {
		return err
	}
	var unlinkedNotes []*nodev1.Note
	for _, n := range notes {
		if n.Plan == name {
			cp := proto.Clone(n).(*nodev1.Note)
			cp.Plan = ""
			unlinkedNotes = append(unlinkedNotes, cp)
		}
	}
	todos, err := m.store.KnowledgeTodos(ws)
	if err != nil {
		return err
	}
	var unlinkedTodos []*nodev1.ProjectTodo
	for _, t := range todos {
		if t.Plan == name {
			cp := proto.Clone(t).(*nodev1.ProjectTodo)
			cp.Plan = ""
			cp.DependsOn = nil
			unlinkedTodos = append(unlinkedTodos, cp)
		}
	}
	if _, err := m.store.DeleteKnowledgePlan(ws, id, unlinkedNotes, unlinkedTodos); err != nil {
		return err
	}
	absPath := filepath.Join(wsDir, ".tether", "plans", row.Filename)
	delete(m.planCache, absPath)
	if root, err := (target.Local{}).OpenRoot(wsDir); err == nil {
		_ = root.Remove(filepath.Join(".tether", "plans", row.Filename))
		root.Close()
	}
	m.emit(ws)
	return nil
}

func (m *Manager) SetPlanSession(name, sess string) (*nodev1.Plan, error) {
	ws, id, err := parseResource(name, "plans")
	if err != nil {
		return nil, err
	}
	wsDir, err := m.workspaces.Path(ws)
	if err != nil {
		return nil, err
	}
	if sess != "" {
		if _, ok := ids.ID("sessions", sess); !ok {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid session resource name: %q"), sess)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ok, err := m.store.SetKnowledgePlanSession(ws, id, sess)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, connect.Errorf(connect.CodeNotFound, l10n.T("Plan %s not found"), name)
	}
	row, _, err := m.store.KnowledgePlan(ws, id)
	if err != nil {
		return nil, err
	}
	plan, exists, err := m.buildPlanLocked(wsDir, row)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, connect.Errorf(connect.CodeNotFound, "%s", l10n.T("Plan file not found"))
	}
	m.emit(ws)
	return plan, nil
}

func (m *Manager) ListAgentMemory(workspace string) ([]*nodev1.AgentMemoryFile, error) {
	wsDir, err := m.workspaces.Path(workspace)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return listAgentMemory(home, wsDir, m.knownAgents()), nil
}

// ValidatePins verifies every name is an existing note or plan of workspace.
func (m *Manager) ValidatePins(workspace string, names []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, name := range names {
		ws, kind, id, err := parsePin(name)
		if err != nil {
			return err
		}
		if ws != workspace {
			return connect.Errorf(connect.CodeInvalidArgument, l10n.T("The attachment doesn't belong to this workspace: %q"), name)
		}
		var ok bool
		if kind == "notes" {
			_, ok, err = m.store.KnowledgeNote(ws, id)
		} else {
			_, ok, err = m.store.KnowledgePlan(ws, id)
		}
		if err != nil {
			return err
		}
		if !ok {
			return connect.Errorf(connect.CodeNotFound, l10n.T("Attached item not found: %s"), name)
		}
	}
	return nil
}

// ResolvePins reads the current contents of the pinned notes and plans of
// workspace, skipping any that have since been deleted.
func (m *Manager) ResolvePins(workspace string, names []string) ([]Pin, error) {
	if len(names) == 0 {
		return nil, nil
	}
	wsDir, err := m.workspaces.Path(workspace)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var root *os.Root
	defer func() {
		if root != nil {
			root.Close()
		}
	}()
	var out []Pin
	for _, name := range names {
		ws, kind, id, err := parsePin(name)
		if err != nil || ws != workspace {
			continue
		}
		if kind == "notes" {
			note, ok, err := m.store.KnowledgeNote(ws, id)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			out = append(out, Pin{
				Name:  note.Name,
				Kind:  "note",
				Title: noteTitle(note.Body),
				Body:  note.Body,
			})
			continue
		}
		row, ok, err := m.store.KnowledgePlan(ws, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if root == nil {
			root, err = os.OpenRoot(wsDir)
			if err != nil {
				return nil, err
			}
		}
		rel := filepath.Join(".tether", "plans", row.Filename)
		data, err := root.ReadFile(rel)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		body := string(data)
		title, _ := parsePlan(body, strings.TrimSuffix(row.Filename, ".md"))
		out = append(out, Pin{
			Name:  resourceName(ws, "plans", row.ID),
			Kind:  "plan",
			Title: title,
			Path:  filepath.ToSlash(filepath.Join(wsDir, rel)),
			Body:  body,
		})
	}
	return out, nil
}

func (m *Manager) checkPlanExistsLocked(workspace, planName string) error {
	ws, id, err := parseResource(planName, "plans")
	if err != nil {
		return err
	}
	if ws != workspace {
		return connect.Errorf(connect.CodeInvalidArgument, l10n.T("The plan doesn't belong to this workspace: %q"), planName)
	}
	_, ok, err := m.store.KnowledgePlan(ws, id)
	if err != nil {
		return err
	}
	if !ok {
		return connect.Errorf(connect.CodeNotFound, l10n.T("Plan %s not found"), planName)
	}
	return nil
}

func (m *Manager) buildPlanLocked(wsDir string, row store.StoredPlan) (*nodev1.Plan, bool, error) {
	rel := filepath.Join(".tether", "plans", row.Filename)
	absPath := filepath.Join(wsDir, rel)
	info, err := os.Stat(absPath)
	if errors.Is(err, fs.ErrNotExist) {
		delete(m.planCache, absPath)
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if c, ok := m.planCache[absPath]; ok && c.modTime.Equal(info.ModTime()) && c.size == info.Size() {
		return makePlanProto(row, absPath, info.ModTime(), c.title, c.progress), true, nil
	}
	data, err := os.ReadFile(absPath)
	if errors.Is(err, fs.ErrNotExist) {
		delete(m.planCache, absPath)
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return m.cacheAndBuildPlanLocked(wsDir, row, info, string(data)), true, nil
}

func (m *Manager) cacheAndBuildPlanLocked(wsDir string, row store.StoredPlan, info fs.FileInfo, text string) *nodev1.Plan {
	absPath := filepath.Join(wsDir, ".tether", "plans", row.Filename)
	title, progress := parsePlan(text, strings.TrimSuffix(row.Filename, ".md"))
	m.planCache[absPath] = cachedPlan{
		modTime:  info.ModTime(),
		size:     info.Size(),
		title:    title,
		progress: progress,
	}
	return makePlanProto(row, absPath, info.ModTime(), title, progress)
}

func makePlanProto(row store.StoredPlan, absPath string, modTime time.Time, title string, progress *nodev1.PlanProgress) *nodev1.Plan {
	var prog *nodev1.PlanProgress
	if progress != nil {
		prog = &nodev1.PlanProgress{Done: progress.Done, Total: progress.Total}
	}
	return &nodev1.Plan{
		Name:       resourceName(row.Workspace, "plans", row.ID),
		Title:      title,
		Path:       filepath.ToSlash(absPath),
		Progress:   prog,
		Session:    row.Session,
		CreateTime: timestamppb.New(time.Unix(0, row.CreateTime)),
		UpdateTime: timestamppb.New(modTime),
	}
}

func indexTodos(todos []*nodev1.ProjectTodo) map[string]*nodev1.ProjectTodo {
	m := make(map[string]*nodev1.ProjectTodo, len(todos))
	for _, t := range todos {
		m[t.Name] = t
	}
	return m
}

func dedupStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func validateTodoDeps(self, plan string, deps []string, byName map[string]*nodev1.ProjectTodo) error {
	if len(deps) == 0 {
		return nil
	}
	if plan == "" {
		return connect.NewError(connect.CodeInvalidArgument, l10n.T("To-dos without a plan can't have prerequisites"))
	}
	for _, dep := range deps {
		if dep == self {
			return connect.NewError(connect.CodeInvalidArgument, l10n.T("A to-do can't depend on itself"))
		}
		target, ok := byName[dep]
		if !ok || target.Plan != plan {
			return connect.NewError(connect.CodeInvalidArgument, l10n.T("Prerequisites must be to-dos in the same plan"))
		}
	}
	if self == "" {
		return nil
	}
	seen := make(map[string]bool)
	var reaches func(string) bool
	reaches = func(name string) bool {
		if name == self {
			return true
		}
		if seen[name] {
			return false
		}
		seen[name] = true
		t := byName[name]
		if t == nil {
			return false
		}
		for _, next := range t.DependsOn {
			if reaches(next) {
				return true
			}
		}
		return false
	}
	for _, dep := range deps {
		if reaches(dep) {
			return connect.NewError(connect.CodeInvalidArgument, l10n.T("To-do prerequisites can't form a cycle"))
		}
	}
	return nil
}
