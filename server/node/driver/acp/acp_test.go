package acp

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/driver/elicitation"
)

func TestTurn(t *testing.T) {
	f, err := os.Open("testdata/turn.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := newConn(nil, nil, driver.Spec{})
	planID := "plan-x"
	c.planID.Store(&planID)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if err := c.peer.Dispatch(scanner.Bytes(), c); err != nil {
			t.Fatal(err)
		}
	}
	c.endStream()
	close(c.events)

	var items []*nodev1.Item
	byID := map[string]*nodev1.Item{}
	var deltas []string
	var catalogs []driver.Catalog
	var selections []driver.Selection
	var contexts []driver.Context
	for ev := range c.events {
		switch ev := ev.(type) {
		case driver.Upsert:
			if _, seen := byID[ev.Item.Id]; !seen {
				items = append(items, ev.Item)
			}
			byID[ev.Item.Id] = ev.Item
		case driver.Delta:
			deltas = append(deltas, ev.Text)
		case driver.Catalog:
			catalogs = append(catalogs, ev)
		case driver.Selection:
			selections = append(selections, ev)
		case driver.Context:
			contexts = append(contexts, ev)
		}
	}
	final := func(i int) *nodev1.Item { return byID[items[i].Id] }

	if len(items) != 7 {
		t.Fatalf("got %d items: %v", len(items), items)
	}
	if r := final(0).GetReasoning(); r.Text != "Need to list files." || r.Streaming {
		t.Errorf("thought %v", r)
	}
	if m := final(1).GetText(); m.Text != "Listing." || m.Streaming {
		t.Errorf("message %v", m)
	}
	shell := final(2).GetTool()
	if shell.Kind != nodev1.ToolKind_TOOL_KIND_SHELL || shell.GetShell().Command != "ls -la" || shell.Status != nodev1.ToolStatus_TOOL_STATUS_COMPLETED || shell.Output != "file.txt" {
		t.Errorf("shell %v", shell)
	}
	prompt := final(3).GetPrompt()
	if !strings.HasPrefix(final(3).Id, "perm-") || !strings.HasSuffix(final(3).Id, "-7") || prompt.ToolItem != "call_1" || len(prompt.Options) != 3 || prompt.Options[2].Kind != nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY {
		t.Errorf("prompt %v", final(3))
	}
	edit := final(4).GetTool().GetFileChanges().GetChanges()
	if len(edit) != 1 || edit[0].Path != "a.txt" || edit[0].UnifiedDiff == "" {
		t.Errorf("edit %v", final(4))
	}
	if todos := final(5).GetTodos().GetTodos(); final(5).Id != "plan-x" || len(todos) != 2 || todos[1].State != nodev1.TodoState_TODO_STATE_IN_PROGRESS {
		t.Errorf("plan %v", final(5))
	}
	if m := final(6).GetText(); m.Text != "Done." || m.Streaming {
		t.Errorf("second message %v", m)
	}
	if len(deltas) != 5 {
		t.Errorf("deltas %v", deltas)
	}
	if len(selections) != 2 || selections[0].Mode != "plan" || selections[1].Model != "b" {
		t.Errorf("selections %+v", selections)
	}
	if len(catalogs) != 1 || len(catalogs[0].Models) != 2 || catalogs[0].Modes != nil {
		t.Errorf("catalogs %+v", catalogs)
	}
	if len(contexts) != 1 || !reflect.DeepEqual(contexts[0], driver.Context{UsedTokens: 5300, WindowTokens: 1048576}) || c.cost != 0.25 {
		t.Errorf("contexts %+v, cost %v", contexts, c.cost)
	}
}

// The commands count even while session/load replays the conversation.
func TestCommandsUpdate(t *testing.T) {
	c := newConn(nil, nil, driver.Spec{})
	c.loading.Store(true)
	for _, line := range []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"web","description":"Search the web","input":{"hint":"<query>"}},{"name":"init","description":"Write AGENTS.md","input":null}]}}}`,
	} {
		if err := c.peer.Dispatch([]byte(line), c); err != nil {
			t.Fatal(err)
		}
	}
	close(c.events)
	var events []driver.Event
	for ev := range c.events {
		events = append(events, ev)
	}
	want := []*nodev1.SlashCommand{{Name: "web", Description: "Search the web", ArgumentHint: "<query>"}, {Name: "init", Description: "Write AGENTS.md"}}
	if len(events) != 1 {
		t.Fatalf("events %v", events)
	}
	if got := events[0].(driver.Commands).List; !slices.EqualFunc(got, want, func(a, b *nodev1.SlashCommand) bool { return proto.Equal(a, b) }) {
		t.Errorf("commands %v", got)
	}
}

type captureWriter struct{ lines []map[string]any }

func (w *captureWriter) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	w.lines = append(w.lines, m)
	return nil
}

func TestElicitationAndInteractionQuestions(t *testing.T) {
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{})
	c.agentTitle = "Antigravity"

	// 1. Standard ACP elicitation/create (form mode).
	elicitLine := `{"jsonrpc":"2.0","id":42,"method":"elicitation/create","params":{"sessionId":"s","mode":"form","message":"The agent has a question.","requestedSchema":{"type":"object","properties":{"q_0":{"type":"string","title":"选择方案","oneOf":[{"const":"a","title":"方案 A"},{"const":"b","title":"方案 B"}]},"q_0_other":{"type":"string"}}}}}`
	if err := c.peer.Dispatch([]byte(elicitLine), c); err != nil {
		t.Fatal(err)
	}
	ev := (<-c.events).(driver.Upsert)
	p := ev.Item.GetPrompt()
	if p == nil || p.Kind != nodev1.PromptKind_PROMPT_KIND_QUESTION || len(p.Questions) != 1 || p.Questions[0].Question != "选择方案" {
		t.Fatalf("elicitation prompt %v", ev.Item)
	}
	p.Questions[0].Answer = []string{"方案 B"}
	if err := c.Answer(ev.Item, elicitation.OptionAllow, ""); err != nil {
		t.Fatal(err)
	}
	if len(w.lines) != 1 {
		t.Fatalf("replies %v", w.lines)
	}
	res := w.lines[0]["result"].(map[string]any)
	if res["action"] != "accept" || res["content"].(map[string]any)["q_0"] != "b" {
		t.Errorf("elicitation reply %v", res)
	}

	// 2. Formless Antigravity interaction_ permission becomes a question prompt.
	interLine := `{"jsonrpc":"2.0","id":43,"method":"session/request_permission","params":{"sessionId":"s","toolCall":{"toolCallId":"interaction_1","title":"继续吗？"},"options":[{"optionId":"opt_yes","name":"继续","kind":"allow_once"},{"optionId":"opt_no","name":"取消","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(interLine), c); err != nil {
		t.Fatal(err)
	}
	ev2 := (<-c.events).(driver.Upsert)
	p2 := ev2.Item.GetPrompt()
	if p2 == nil || p2.Kind != nodev1.PromptKind_PROMPT_KIND_QUESTION || len(p2.Questions) != 1 || len(p2.Questions[0].Choices) != 2 {
		t.Fatalf("interaction prompt %v", ev2.Item)
	}
	p2.Questions[0].Answer = []string{"继续"}
	if err := c.Answer(ev2.Item, elicitation.OptionAllow, ""); err != nil {
		t.Fatal(err)
	}
	outcome := w.lines[1]["result"].(map[string]any)["outcome"].(map[string]any)
	if outcome["outcome"] != "selected" || outcome["optionId"] != "opt_yes" {
		t.Errorf("interaction reply %v", outcome)
	}

	// 3. Interrupt cancels open elicitations with {action: "cancel"}.
	close(c.ready)
	if err := c.peer.Dispatch([]byte(elicitLine), c); err != nil {
		t.Fatal(err)
	}
	<-c.events
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	cancelRes := w.lines[2]["result"].(map[string]any)
	if cancelRes["action"] != "cancel" {
		t.Errorf("interrupt cancel reply %v", cancelRes)
	}
}

func TestBuildPromptAttachments(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "shot.png")
	txtPath := filepath.Join(dir, "notes.txt")
	os.WriteFile(pngPath, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), 0o644)
	os.WriteFile(txtPath, []byte("hello world"), 0o644)

	in := driver.Input{
		Text: "看一下",
		Attachments: []driver.Attachment{
			{ID: "a1", Name: "shot.png", MimeType: "image/png", Size: 16, Path: pngPath},
			{ID: "a2", Name: "notes.txt", MimeType: "text/plain", Size: 11, Path: txtPath},
		},
	}

	// With image + embeddedContext capabilities: native image block + embedded text resource + path in text.
	c := newConn(nil, nil, driver.Spec{})
	c.promptCaps = promptCapabilities{Image: true, EmbeddedContext: true}
	blocks := c.buildPrompt(in)
	if len(blocks) != 3 {
		t.Fatalf("got %d blocks: %#v", len(blocks), blocks)
	}
	tb := blocks[0].(textBlock)
	if !strings.Contains(tb.Text, "看一下") || !strings.Contains(tb.Text, txtPath) || strings.Contains(tb.Text, pngPath) {
		t.Errorf("text block %q", tb.Text)
	}
	ib := blocks[1].(imageBlock)
	if ib.Type != "image" || ib.MimeType != "image/png" || ib.Data == "" {
		t.Errorf("image block %#v", ib)
	}
	rb := blocks[2].(resourceBlock)
	if rb.Type != "resource" || rb.Resource.Text != "hello world" {
		t.Errorf("resource block %#v", rb)
	}

	// Without image capability: falls back to path references only.
	c.promptCaps = promptCapabilities{}
	fallback := c.buildPrompt(in)
	if len(fallback) != 1 {
		t.Fatalf("fallback blocks %#v", fallback)
	}
	if !strings.Contains(fallback[0].(textBlock).Text, pngPath) || !strings.Contains(fallback[0].(textBlock).Text, txtPath) {
		t.Errorf("fallback text %q", fallback[0].(textBlock).Text)
	}
}

func TestACPProtocolHardening(t *testing.T) {
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{})
	c.sessionID = "s-main"

	// 1. Non-JSON stdout noise does not kill Dispatch.
	if err := c.peer.Dispatch([]byte("WARN: some node warning\n"), c); err != nil {
		t.Fatalf("non-JSON line failed: %v", err)
	}

	// 2. Plan notification before first Send() must not panic on nil planID.
	planLine := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-main","update":{"sessionUpdate":"plan","entries":[{"content":"Step 1","status":"in_progress"}]}}}`
	if err := c.peer.Dispatch([]byte(planLine), c); err != nil {
		t.Fatalf("early plan failed: %v", err)
	}
	if ev := (<-c.events).(driver.Upsert); ev.Item.GetTodos() == nil || len(ev.Item.GetTodos().Todos) != 1 {
		t.Fatalf("early plan event: %v", ev)
	}

	// 3. Notifications from another sessionId are ignored.
	otherLine := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-child","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"noise"}}}}`
	if err := c.peer.Dispatch([]byte(otherLine), c); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-c.events:
		t.Fatalf("child session leaked event: %#v", ev)
	default:
	}

	// 4. Cancelled tool status maps to TOOL_STATUS_CANCELED, and diff update preserves prior output.
	t1 := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-main","update":{"sessionUpdate":"tool_call","toolCallId":"tc1","kind":"execute","name":"Bash","title":"run","rawInput":{"CommandLine":"echo hi","WorkingDirectory":"/tmp"},"rawOutput":{"combinedOutput":"hi\n","exitCode":0}}}}`
	t2 := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-main","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc1","kind":"execute","status":"cancelled"}}}`
	_ = c.peer.Dispatch([]byte(t1), c)
	_ = c.peer.Dispatch([]byte(t2), c)
	ev1 := (<-c.events).(driver.Upsert).Item.GetTool()
	ev2 := (<-c.events).(driver.Upsert).Item.GetTool()
	if ev1.GetShell().GetCommand() != "echo hi" || ev1.GetShell().GetCwd() != "/tmp" || ev1.GetShell().GetExitCode() != 0 || ev1.Output != "hi\n" {
		t.Fatalf("vendor shell fields: %v", ev1)
	}
	if ev2.Name != "Bash" || ev2.Status != nodev1.ToolStatus_TOOL_STATUS_CANCELED {
		t.Fatalf("cancelled tool / preserved name: %v", ev2)
	}

	// 5. $/cancel_request marks pending permission card canceled.
	permLine := `{"jsonrpc":"2.0","id":77,"method":"session/request_permission","params":{"sessionId":"s-main","toolCall":{"toolCallId":"tc2","title":"Edit"},"options":[{"optionId":"ok","name":"Allow","kind":"allow_session"}]}}`
	cancelLine := `{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":77}}`
	_ = c.peer.Dispatch([]byte(permLine), c)
	<-c.events // tool upsert
	permEv := (<-c.events).(driver.Upsert).Item.GetPrompt()
	if permEv.Options[0].Kind != nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ALWAYS {
		t.Fatalf("allow_session option kind: %v", permEv.Options[0])
	}
	_ = c.peer.Dispatch([]byte(cancelLine), c)
	canceledEv := (<-c.events).(driver.Upsert).Item.GetPrompt()
	if canceledEv.State != nodev1.PromptState_PROMPT_STATE_CANCELED {
		t.Fatalf("canceled prompt state: %v", canceledEv)
	}
}

func TestNormalizeACPUsage(t *testing.T) {
	tests := []struct {
		name      string
		agentID   string
		u         promptUsage
		wantIn    int64
		wantOut   int64
		wantRead  int64
		wantWrite int64
	}{
		{
			name:    "antigravity exclusive without totalTokens high cache",
			agentID: "antigravity",
			u:       promptUsage{InputTokens: 15_775, OutputTokens: 8_206, CachedReadTokens: 771_949},
			wantIn:  787_724, wantOut: 8_206, wantRead: 771_949,
		},
		{
			name:    "antigravity exclusive without totalTokens low cache (in > cr)",
			agentID: "antigravity",
			u:       promptUsage{InputTokens: 119_296, OutputTokens: 4_256, CachedReadTokens: 114_842},
			wantIn:  234_138, wantOut: 4_256, wantRead: 114_842,
		},
		{
			name:    "opencode exclusive without totalTokens low cache",
			agentID: "opencode",
			u:       promptUsage{InputTokens: 119_296, OutputTokens: 4_256, CachedReadTokens: 114_842},
			wantIn:  234_138, wantOut: 4_256, wantRead: 114_842,
		},
		{
			name:    "opencode anthropic-style exclusive with totalTokens",
			agentID: "opencode",
			u:       promptUsage{InputTokens: 12_000, OutputTokens: 450, ThoughtTokens: 600, CachedReadTokens: 85_000, CachedWriteTokens: 1_200, TotalTokens: 99_250},
			wantIn:  98_200, wantOut: 450, wantRead: 85_000, wantWrite: 1_200,
		},
		{
			name:    "exclusive low cache hit disambiguated via totalTokens when out includes thought",
			agentID: "opencode",
			u:       promptUsage{InputTokens: 1_000, OutputTokens: 500, ThoughtTokens: 300, CachedReadTokens: 500, TotalTokens: 2_000},
			wantIn:  1_500, wantOut: 500, wantRead: 500,
		},
		{
			name:    "gemini inclusive stays unchanged even when cached == thought tie",
			agentID: "gemini",
			u:       promptUsage{InputTokens: 35_000, OutputTokens: 12_000, ThoughtTokens: 5_000, CachedReadTokens: 5_000, TotalTokens: 52_000},
			wantIn:  35_000, wantOut: 12_000, wantRead: 5_000,
		},
		{
			name:    "openai-like inclusive where output includes thought",
			agentID: "copilot",
			u:       promptUsage{InputTokens: 35_000, OutputTokens: 12_000, ThoughtTokens: 5_000, CachedReadTokens: 5_000, TotalTokens: 47_000},
			wantIn:  35_000, wantOut: 12_000, wantRead: 5_000,
		},
		{
			name:    "unknown agent omitting totalTokens with cached > in still normalizes",
			agentID: "custom",
			u:       promptUsage{InputTokens: 1_000, OutputTokens: 200, CachedReadTokens: 9_000},
			wantIn:  10_000, wantOut: 200, wantRead: 9_000,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in, out, cr, cw := normalizeACPUsage(tc.agentID, &tc.u)
			if in != tc.wantIn || out != tc.wantOut || cr != tc.wantRead || cw != tc.wantWrite {
				t.Fatalf("got (%d, %d, %d, %d), want (%d, %d, %d, %d)", in, out, cr, cw, tc.wantIn, tc.wantOut, tc.wantRead, tc.wantWrite)
			}
		})
	}
}
