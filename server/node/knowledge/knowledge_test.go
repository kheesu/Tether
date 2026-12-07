package knowledge

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/store"
)

type mapWorkspaces map[string]string

func (m mapWorkspaces) Path(name string) (string, error) {
	p, ok := m[name]
	if !ok {
		return "", connect.Errorf(connect.CodeNotFound, "%s not found", name)
	}
	return p, nil
}

func openTestManager(t *testing.T, detected map[string]bool) (*Manager, string, *[]string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	wsDir := t.TempDir()
	var events []string
	publish := func(ev *nodev1.Event) {
		if k := ev.GetKnowledge(); k != nil {
			events = append(events, k.Workspace)
		}
	}
	mgr := NewManager(st, mapWorkspaces{"workspaces/w1": wsDir}, publish, func() map[string]bool { return detected })
	return mgr, wsDir, &events
}

func TestTodoDependenciesAndCleanup(t *testing.T) {
	mgr, _, events := openTestManager(t, nil)

	p1, err := mgr.CreatePlan(&nodev1.CreatePlanRequest{Workspace: "workspaces/w1", Title: "Plan One"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := mgr.CreatePlan(&nodev1.CreatePlanRequest{Workspace: "workspaces/w1", Title: "Plan Two"})
	if err != nil {
		t.Fatal(err)
	}

	a, err := mgr.CreateTodo(&nodev1.CreateTodoRequest{Workspace: "workspaces/w1", Text: "Step A", Plan: p1.Name})
	if err != nil {
		t.Fatal(err)
	}
	b, err := mgr.CreateTodo(&nodev1.CreateTodoRequest{Workspace: "workspaces/w1", Text: "Step B", Plan: p1.Name, DependsOn: []string{a.Name}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := mgr.CreateTodo(&nodev1.CreateTodoRequest{Workspace: "workspaces/w1", Text: "Step C", Plan: p1.Name, DependsOn: []string{b.Name}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := mgr.CreateTodo(&nodev1.CreateTodoRequest{Workspace: "workspaces/w1", Text: "Other plan", Plan: p2.Name})
	if err != nil {
		t.Fatal(err)
	}

	// Self dependency -> INVALID_ARGUMENT.
	if _, err := mgr.UpdateTodo(&nodev1.UpdateTodoRequest{
		Name:      a.Name,
		DependsOn: &nodev1.ProjectTodoDependencies{Names: []string{a.Name}},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("self dependency: err = %v, want InvalidArgument", err)
	}

	// Cycle (A -> C -> B -> A) -> INVALID_ARGUMENT.
	if _, err := mgr.UpdateTodo(&nodev1.UpdateTodoRequest{
		Name:      a.Name,
		DependsOn: &nodev1.ProjectTodoDependencies{Names: []string{c.Name}},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("cycle dependency: err = %v, want InvalidArgument", err)
	}

	// Cross-plan dependency -> INVALID_ARGUMENT.
	if _, err := mgr.UpdateTodo(&nodev1.UpdateTodoRequest{
		Name:      a.Name,
		DependsOn: &nodev1.ProjectTodoDependencies{Names: []string{other.Name}},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("cross-plan dependency: err = %v, want InvalidArgument", err)
	}

	// Deleting B drops B from C.depends_on.
	if err := mgr.DeleteTodo(b.Name); err != nil {
		t.Fatal(err)
	}
	got, err := mgr.Get("workspaces/w1")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(got.Todos, func(x *nodev1.ProjectTodo) bool { return x.Name == c.Name })
	if i < 0 || len(got.Todos[i].DependsOn) != 0 {
		t.Fatalf("C.DependsOn after deleting B = %v, want empty", got.Todos[i].DependsOn)
	}

	// Mark A done: GetKnowledge puts done todos after undone ones.
	done := true
	if _, err := mgr.UpdateTodo(&nodev1.UpdateTodoRequest{Name: a.Name, Done: &done}); err != nil {
		t.Fatal(err)
	}
	got, err = mgr.Get("workspaces/w1")
	if err != nil {
		t.Fatal(err)
	}
	if last := got.Todos[len(got.Todos)-1]; last.Name != a.Name || !last.Done {
		t.Fatalf("done todo not sorted last: %+v", got.Todos)
	}

	// Attach a note and a dependency back onto p1, then delete p1: unlinks note & todos and clears deps.
	note, err := mgr.CreateNote(&nodev1.CreateNoteRequest{Workspace: "workspaces/w1", Body: "Note body"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UpdateNote(&nodev1.UpdateNoteRequest{Name: note.Name, Plan: &p1.Name}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UpdateTodo(&nodev1.UpdateTodoRequest{
		Name:      c.Name,
		DependsOn: &nodev1.ProjectTodoDependencies{Names: []string{a.Name}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.DeletePlan(p1.Name); err != nil {
		t.Fatal(err)
	}
	got, err = mgr.Get("workspaces/w1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Notes) != 1 || got.Notes[0].Plan != "" {
		t.Fatalf("note plan after DeletePlan = %q, want empty", got.Notes[0].Plan)
	}
	for _, td := range got.Todos {
		if td.Name == a.Name || td.Name == c.Name {
			if td.Plan != "" || len(td.DependsOn) != 0 {
				t.Fatalf("todo %s after DeletePlan: plan=%q deps=%v", td.Name, td.Plan, td.DependsOn)
			}
		}
	}
	if len(*events) == 0 {
		t.Fatal("expected KnowledgeChanged events")
	}
}

func TestParsePlanSteps(t *testing.T) {
	md := `# Build Knowledge Panel

Intro checklist before steps (must not count):
- [ ] ignored before

## Steps
- [x] Create SQLite tables
- [X] Wire RPC handlers
  - [ ] Write session pinning
- [ ] Update docs

` + "```markdown\n- [ ] fenced item must not count\n```" + `

## Open Questions
- [ ] Another checklist after Steps (must not count)
- [x] Done question (must not count)
`
	title, prog := parsePlan(md, "fallback")
	if title != "Build Knowledge Panel" {
		t.Fatalf("title = %q, want %q", title, "Build Knowledge Panel")
	}
	if prog == nil || prog.Done != 2 || prog.Total != 4 {
		t.Fatalf("progress = %+v, want 2/4", prog)
	}

	// Plan without ## Steps has nil progress.
	title2, prog2 := parsePlan("# Simple\n\n- [ ] not in steps\n", "fallback")
	if title2 != "Simple" || prog2 != nil {
		t.Fatalf("got title=%q prog=%+v, want Simple / nil", title2, prog2)
	}
}

func TestWritePlanSHAMismatch(t *testing.T) {
	mgr, _, _ := openTestManager(t, nil)
	created, err := mgr.CreatePlan(&nodev1.CreatePlanRequest{
		Workspace: "workspaces/w1",
		Title:     "Release Plan",
		Body:      "## Steps\n- [ ] first\n- [x] second\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Progress == nil || created.Progress.Done != 1 || created.Progress.Total != 2 {
		t.Fatalf("created progress = %+v, want 1/2", created.Progress)
	}
	read, err := mgr.ReadPlan(created.Name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WritePlan(&nodev1.WritePlanRequest{
		Name:           created.Name,
		Text:           "# Release Plan\n\n## Steps\n- [x] first\n- [x] second\n",
		ExpectedSha256: "wrong-sha",
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("wrong sha: err = %v, want FailedPrecondition", err)
	}
	wrote, err := mgr.WritePlan(&nodev1.WritePlanRequest{
		Name:           created.Name,
		Text:           "# Release Plan\n\n## Steps\n- [x] first\n- [x] second\n",
		ExpectedSha256: read.Sha256,
	})
	if err != nil {
		t.Fatalf("valid WritePlan: %v", err)
	}
	if wrote.Plan.Progress == nil || wrote.Plan.Progress.Done != 2 || wrote.Plan.Progress.Total != 2 {
		t.Fatalf("updated progress = %+v, want 2/2", wrote.Plan.Progress)
	}
}

func TestListAgentMemory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	mgr, wsDir, _ := openTestManager(t, map[string]bool{
		"claude":      true,
		"codex":       true,
		"antigravity": true,
		"opencode":    true,
		// copilot intentionally undetected
	})

	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(filepath.Join(home, ".claude", "CLAUDE.md"), "global claude")
	write(filepath.Join(wsDir, "CLAUDE.local.md"), "local override")
	write(filepath.Join(wsDir, ".claude", "rules", "style.md"), "rule")
	write(filepath.Join(home, ".claude", "projects", encodeClaudeProjectPath(wsDir), "memory", "prefs.md"), "mem")
	write(filepath.Join(wsDir, "AGENTS.md"), "project agents")
	write(filepath.Join(wsDir, ".github", "copilot-instructions.md"), "should not appear")

	got, err := mgr.ListAgentMemory("workspaces/w1")
	if err != nil {
		t.Fatal(err)
	}

	type key struct {
		agent string
		scope nodev1.AgentMemoryScope
		kind  nodev1.AgentMemoryKind
		path  string
	}
	found := make(map[key]bool, len(got))
	for _, f := range got {
		if f.Agent == "copilot" {
			t.Fatalf("undetected agent copilot listed: %+v", f)
		}
		found[key{f.Agent, f.Scope, f.Kind, f.Path}] = f.Exists
	}

	want := map[key]bool{
		{"claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.ToSlash(filepath.Join(home, ".claude", "CLAUDE.md"))}:                                                 true,
		{"claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.ToSlash(filepath.Join(wsDir, "CLAUDE.md"))}:                                                          false,
		{"claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.ToSlash(filepath.Join(wsDir, "CLAUDE.local.md"))}:                                                    true,
		{"claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_RULE, filepath.ToSlash(filepath.Join(wsDir, ".claude", "rules", "style.md"))}:                                               true,
		{"claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_MEMORY, filepath.ToSlash(filepath.Join(home, ".claude", "projects", encodeClaudeProjectPath(wsDir), "memory", "prefs.md"))}: true,
		{"codex", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.ToSlash(filepath.Join(home, ".codex", "AGENTS.md"))}:                                                   false,
		{"codex", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.ToSlash(filepath.Join(wsDir, "AGENTS.md"))}:                                                           true,
		{"antigravity", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.ToSlash(filepath.Join(home, ".gemini", "GEMINI.md"))}:                                            false,
		{"antigravity", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.ToSlash(filepath.Join(wsDir, "GEMINI.md"))}:                                                     false,
		{"opencode", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.ToSlash(filepath.Join(home, ".config", "opencode", "AGENTS.md"))}:                                   false,
	}
	if len(found) != len(want) {
		t.Fatalf("got %d files (%+v), want %d", len(found), got, len(want))
	}
	for k, wantExists := range want {
		exists, ok := found[k]
		if !ok || exists != wantExists {
			t.Errorf("file %+v: ok=%v exists=%v, want exists=%v", k, ok, exists, wantExists)
		}
	}
}
