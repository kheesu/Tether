package session

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

func TestDiscoverAndImportNativeSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	drv := &steerFakeDriver{id: "claude", nativeSteer: true}
	mgr, wsDir := openWave2Mgr(t, drv)

	// Write a fake Claude Code native transcript matching wsDir.
	claudeDir := filepath.Join(home, ".claude", "projects", "-tmp-ws")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeFile := filepath.Join(claudeDir, "11111111-2222-3333-4444-555555555555.jsonl")
	claudeContent := `{"type":"user","uuid":"u1","sessionId":"11111111-2222-3333-4444-555555555555","cwd":` + jsonQuote(wsDir) + `,"timestamp":"2026-11-29T10:00:00Z","message":{"role":"user","content":"Audit auth middleware"}}
{"type":"assistant","uuid":"a1","sessionId":"11111111-2222-3333-4444-555555555555","cwd":` + jsonQuote(wsDir) + `,"timestamp":"2026-11-29T10:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"Checked auth middleware; looks solid."}]}}
`
	if err := os.WriteFile(claudeFile, []byte(claudeContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write a fake Codex native transcript matching wsDir.
	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "11", "29")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	codexFile := filepath.Join(codexDir, "rollout-2026-11-29.jsonl")
	codexContent := `{"timestamp":"2026-11-29T11:00:00Z","type":"session_meta","payload":{"id":"codex-native-42","cwd":` + jsonQuote(wsDir) + `}}
{"timestamp":"2026-11-29T11:00:01Z","type":"event_msg","payload":{"type":"user_message","message":"Optimize SQLite query"}}
{"timestamp":"2026-11-29T11:00:03Z","type":"event_msg","payload":{"type":"agent_message","message":"Added index on usage_records."}}
`
	if err := os.WriteFile(codexFile, []byte(codexContent), 0o644); err != nil {
		t.Fatal(err)
	}

	found, err := mgr.DiscoverNative(t.Context(), "workspaces/w")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 {
		t.Fatalf("discovered = %d (%+v), want 2", len(found), found)
	}

	// Import the Claude native session.
	imported, count, err := mgr.ImportNative(t.Context(), &nodev1.ImportNativeSessionRequest{
		Workspace: "workspaces/w",
		Agent:     "claude",
		NativeId:  "11111111-2222-3333-4444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	if count < 2 || imported.Title != "Audit auth middleware" {
		t.Fatalf("imported = %+v count=%d", imported, count)
	}

	// Re-discover marks it already_imported.
	found2, err := mgr.DiscoverNative(t.Context(), "workspaces/w")
	if err != nil {
		t.Fatal(err)
	}
	var matched bool
	for _, f := range found2 {
		if f.NativeId == "11111111-2222-3333-4444-555555555555" && f.AlreadyImported && f.ImportedSession == imported.Name {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("expected already_imported match in %+v", found2)
	}

	// Append a second turn on disk and refresh (observe).
	extra := `{"type":"user","uuid":"u2","sessionId":"11111111-2222-3333-4444-555555555555","cwd":` + jsonQuote(wsDir) + `,"timestamp":"2026-11-29T10:05:00Z","message":{"role":"user","content":"Also check tests"}}
{"type":"assistant","uuid":"a2","sessionId":"11111111-2222-3333-4444-555555555555","cwd":` + jsonQuote(wsDir) + `,"timestamp":"2026-11-29T10:05:05Z","message":{"role":"assistant","content":[{"type":"text","text":"All auth tests pass."}]}}
`
	if err := os.WriteFile(claudeFile, []byte(claudeContent+extra), 0o644); err != nil {
		t.Fatal(err)
	}
	_, added, err := mgr.ImportNative(t.Context(), &nodev1.ImportNativeSessionRequest{
		Workspace: "workspaces/w",
		Agent:     "claude",
		NativeId:  "11111111-2222-3333-4444-555555555555",
		Refresh:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if added < 2 {
		t.Fatalf("refresh added = %d, want >= 2", added)
	}
}

func jsonQuote(s string) string {
	b := []byte{'"'}
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' || s[i] == '"' {
			b = append(b, '\\')
		}
		b = append(b, s[i])
	}
	return string(append(b, '"'))
}

// keepingDriver is an agent that keeps its conversations, as OpenCode does.
type keepingDriver struct {
	*fakeDriver
	mu    sync.Mutex
	convs []driver.Conversation
	told  map[string][]*nodev1.Item
}

func (d *keepingDriver) Conversations(ctx context.Context, cwd string) ([]driver.Conversation, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.convs), nil
}

func (d *keepingDriver) Read(ctx context.Context, cwd, handle string) ([]*nodev1.Item, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []*nodev1.Item
	for _, it := range d.told[handle] {
		out = append(out, proto.Clone(it).(*nodev1.Item))
	}
	return out, nil
}

func (d *keepingDriver) say(handle string, items ...*nodev1.Item) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.told[handle] = append(d.told[handle], items...)
}

func userSaid(id, text string) *nodev1.Item {
	return &nodev1.Item{Id: id, Body: &nodev1.Item_User{User: &nodev1.UserMessage{Text: text}}}
}

func agentSaid(id, text string) *nodev1.Item {
	return &nodev1.Item{Id: id, Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: text}}}
}

// TestImportKeptConversation takes over a conversation an agent keeps for
// the workspace: its user messages open turns, syncing it adds what was said
// since, and the session goes on with the agent's own conversation.
func TestImportKeptConversation(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no Claude Code or Codex transcripts
	ws := t.TempDir()
	updated := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	d := &keepingDriver{
		fakeDriver: &fakeDriver{catalog: testCatalog()},
		convs: []driver.Conversation{
			{Handle: "ses-a", Cwd: ws, Title: "修复登录", UpdateTime: updated},
			{Handle: "ses-parent", Cwd: filepath.Dir(ws)},
		},
		told: map[string][]*nodev1.Item{},
	}
	d.say("ses-a", userSaid("u1", "修复登录"), agentSaid("t1", "好了"), userSaid("u2", "再测"), agentSaid("t2", "过了"))
	m, err := NewManager(t.Context(), openStore(t), new(published).publish, dirs(ws), fakeAttachments{}, map[string]driver.Driver{"fake": d}, []string{"fake"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	found, err := m.DiscoverNative(t.Context(), "workspaces/w")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Agent != "fake" || found[0].NativeId != "ses-a" || found[0].Title != "修复登录" ||
		!found[0].UpdateTime.AsTime().Equal(updated) || found[0].AlreadyImported {
		t.Fatalf("discovered %v", found)
	}

	data, n, err := m.ImportNative(t.Context(), &nodev1.ImportNativeSessionRequest{Workspace: "workspaces/w", Agent: "fake", NativeId: "ses-a"})
	if err != nil {
		t.Fatal(err)
	}
	if n != 6 || data.Title != "修复登录" || !data.UpdateTime.AsTime().Equal(updated) {
		t.Fatalf("imported %d items into %v", n, data)
	}
	s, err := m.Get(data.Name)
	if err != nil {
		t.Fatal(err)
	}
	turns := func() []string {
		view, err := s.View(t.Context(), 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range view.Items {
			out = append(out, it.Turn+" "+it.Id)
		}
		return out
	}
	if got := turns(); !slices.Equal(got, []string{
		"imp-u1 u1", "imp-u1 t1", "imp-u1 end-imp-u1", "imp-u2 u2", "imp-u2 t2", "imp-u2 end-imp-u2",
	}) {
		t.Errorf("timeline %q", got)
	}
	if found, _ := m.DiscoverNative(t.Context(), "workspaces/w"); !found[0].AlreadyImported || found[0].ImportedSession != data.Name {
		t.Errorf("discovered after the import %v", found)
	}

	d.say("ses-a", userSaid("u3", "第三轮"), agentSaid("t3", "也过了"))
	_, added, err := m.ImportNative(t.Context(), &nodev1.ImportNativeSessionRequest{Workspace: "workspaces/w", Agent: "fake", NativeId: "ses-a", Refresh: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := turns(); added != 3 || !slices.Equal(got[6:], []string{"imp-u3 u3", "imp-u3 t3", "imp-u3 end-imp-u3"}) {
		t.Errorf("synced %d items: %q", added, got)
	}

	if err := s.Send(t.Context(), "继续", nil); err != nil {
		t.Fatal(err)
	}
	if spec := d.spec(0); spec.Resume != "ses-a" || spec.Fork {
		t.Errorf("the session starts with %+v", spec)
	}
}

// TestImportOtherDirectory does not take over a conversation an agent keeps
// for another directory, even one it lists with the workspace's.
func TestImportOtherDirectory(t *testing.T) {
	ws := t.TempDir()
	d := &keepingDriver{
		fakeDriver: &fakeDriver{catalog: testCatalog()},
		convs:      []driver.Conversation{{Handle: "ses-parent", Cwd: filepath.Dir(ws)}},
		told:       map[string][]*nodev1.Item{"ses-parent": {userSaid("u1", "hi")}},
	}
	m, err := NewManager(t.Context(), openStore(t), new(published).publish, dirs(ws), fakeAttachments{}, map[string]driver.Driver{"fake": d}, []string{"fake"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	_, _, err = m.ImportNative(t.Context(), &nodev1.ImportNativeSessionRequest{Workspace: "workspaces/w", Agent: "fake", NativeId: "ses-parent"})
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("import: %v", err)
	}
}

// TestPeekClaudeTranscript reads what the list shows of a Claude Code
// transcript: tool results, sidechains and meta messages tell no turn, and a
// line longer than the read buffer is one all the same.
func TestPeekClaudeTranscript(t *testing.T) {
	ws := t.TempDir()
	long := strings.Repeat("长", 40_000) // 120 KB
	lines := []string{
		`{"type":"queue-operation","operation":"enqueue","sessionId":"s1"}`,
		`{"type":"user","sessionId":"s1","cwd":` + jsonQuote(ws) + `,"message":{"role":"user","content":"修复登录"}}`,
		`{"type":"assistant","sessionId":"s1","cwd":` + jsonQuote(ws) + `,"message":{"role":"assistant","content":[{"type":"text","text":"好"}]}}`,
		`{"type":"user","sessionId":"s1","cwd":` + jsonQuote(ws) + `,"message":{"role":"user","content":[{"tool_use_id":"t1","type":"tool_result","content":"` + long + `"}]}}`,
		`{"type":"user","isSidechain":true,"sessionId":"s1","cwd":` + jsonQuote(ws) + `,"message":{"role":"user","content":"子代理"}}`,
		`{"type":"user","isMeta":true,"sessionId":"s1","cwd":` + jsonQuote(ws) + `,"message":{"role":"user","content":"meta"}}`,
		`{"type":"user","sessionId":"s1","cwd":` + jsonQuote(ws) + `,"message":{"role":"user","content":[{"type":"text","text":"` + long + `"}]}}`,
	}
	path := filepath.Join(t.TempDir(), "s1.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := peekClaudeJSONL(path, canonicalDir(ws)); got != (nativePeek{nativeID: "s1", cwd: ws, title: "修复登录", turns: 2}) {
		t.Errorf("peek %+v", got)
	}
	// A transcript of another directory is read up to its cwd.
	other := t.TempDir()
	if got := peekClaudeJSONL(path, canonicalDir(other)); got.cwd != ws || got.turns != 0 {
		t.Errorf("peek for %s: %+v", other, got)
	}
}

// TestPeekCodexRollout counts the user's messages of a Codex rollout, not
// what tools gave back.
func TestPeekCodexRollout(t *testing.T) {
	ws := t.TempDir()
	lines := []string{
		`{"type":"session_meta","payload":{"id":"c1","cwd":` + jsonQuote(ws) + `}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"加索引"}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","call_id":"x","output":"{\"role\":\"user\"}"}}`,
		`{"type":"event_msg","payload":{"type":"agent_message","message":"好了"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"再跑测试"}}`,
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := peekCodexJSONL(path); got != (nativePeek{nativeID: "c1", cwd: ws, title: "加索引", turns: 2}) {
		t.Errorf("peek %+v", got)
	}
}
