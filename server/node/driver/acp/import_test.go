package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

// keep has the fake agent keep the conversations.
func keep(t *testing.T, sessions ...map[string]any) {
	t.Helper()
	data, err := json.Marshal(sessions)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKEACP_SESSIONS", path)
}

func chunk(kind, messageID, text string) map[string]any {
	return map[string]any{"sessionUpdate": kind, "messageId": messageID, "content": map[string]any{"type": "text", "text": text}}
}

func plan(step string) map[string]any {
	return map[string]any{"sessionUpdate": "plan", "entries": []any{map[string]any{"content": step, "priority": "medium", "status": "pending"}}}
}

// TestConversations lists what the agent keeps for a directory, page by page.
func TestConversations(t *testing.T) {
	d, log := fakeOpenCode(t)
	cwd := t.TempDir()
	keep(t,
		map[string]any{"sessionId": "ses-a", "cwd": cwd, "title": "修复登录", "updatedAt": "2026-11-30T10:00:00.5Z"},
		map[string]any{"sessionId": "ses-b", "cwd": filepath.Dir(cwd)},
		map[string]any{"sessionId": "ses-c", "cwd": cwd},
		map[string]any{"sessionId": "ses-d", "cwd": "/elsewhere"},
	)
	got, err := d.Conversations(context.Background(), cwd)
	if err != nil {
		t.Fatal(err)
	}
	want := []driver.Conversation{
		{Handle: "ses-a", Cwd: cwd, Title: "修复登录", UpdateTime: time.Date(2026, 11, 30, 10, 0, 0, 5e8, time.UTC)},
		{Handle: "ses-b", Cwd: filepath.Dir(cwd)},
		{Handle: "ses-c", Cwd: cwd},
	}
	if !slices.EqualFunc(got, want, func(a, b driver.Conversation) bool {
		return a.Handle == b.Handle && a.Cwd == b.Cwd && a.Title == b.Title && a.UpdateTime.Equal(b.UpdateTime)
	}) {
		t.Errorf("conversations %+v", got)
	}
	if got := methods(t, log); !slices.Equal(got, []string{"initialize", "session/list", "session/list"}) {
		t.Errorf("methods %v", got)
	}
}

// TestConversationsSignedOut lists nothing of an agent that wants a sign-in.
func TestConversationsSignedOut(t *testing.T) {
	d, _ := fakeOpenCode(t)
	cwd := t.TempDir()
	keep(t, map[string]any{"sessionId": "ses-a", "cwd": cwd})
	t.Setenv("FAKEACP_SIGNED_OUT", "1")
	if got, err := d.Conversations(context.Background(), cwd); err != nil || len(got) != 0 {
		t.Errorf("conversations %v, %v", got, err)
	}
}

// TestRead reads a conversation back as a live session shows one, with what
// the user said, and names its items the same each time.
func TestRead(t *testing.T) {
	d, log := fakeOpenCode(t)
	cwd := t.TempDir()
	keep(t, map[string]any{"sessionId": "ses-a", "cwd": cwd, "updates": []any{
		chunk("user_message_chunk", "u1", "修复"),
		chunk("user_message_chunk", "u1", "登录"),
		chunk("agent_thought_chunk", "a1:reasoning:0", "先看看"),
		plan("读代码"),
		map[string]any{"sessionUpdate": "tool_call", "toolCallId": "call-1", "title": "ls", "kind": "execute", "status": "pending", "rawInput": map[string]any{"command": "ls"}},
		map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "call-1", "status": "completed", "content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "a.go"}}}},
		chunk("agent_message_chunk", "a1", "改好了"),
		chunk("user_message_chunk", "u2", "再测一遍"),
		plan("跑测试"),
		chunk("agent_message_chunk", "a2", "通过"),
	}})
	read := func() []*nodev1.Item {
		items, err := d.Read(context.Background(), cwd, "ses-a")
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	items := read()
	var got []string
	for _, it := range items {
		switch {
		case it.GetUser() != nil:
			got = append(got, "user: "+it.GetUser().Text)
		case it.GetReasoning() != nil:
			got = append(got, "thought: "+it.GetReasoning().Text)
		case it.GetText() != nil:
			got = append(got, "text: "+it.GetText().Text)
		case it.GetTodos() != nil:
			got = append(got, "plan: "+it.GetTodos().Todos[0].Text)
		case it.GetTool() != nil:
			got = append(got, "tool: "+it.GetTool().Title+" "+it.GetTool().Status.String()+" "+it.GetTool().Output)
		}
		if it.GetText().GetStreaming() || it.GetReasoning().GetStreaming() {
			t.Errorf("item %s still streams", it.Id)
		}
	}
	want := []string{
		"user: 修复登录", "thought: 先看看", "plan: 读代码", "tool: ls TOOL_STATUS_COMPLETED a.go", "text: 改好了",
		"user: 再测一遍", "plan: 跑测试", "text: 通过",
	}
	if !slices.Equal(got, want) {
		t.Errorf("items %q", got)
	}
	if again := read(); !slices.Equal(idsOf(again), idsOf(items)) {
		t.Errorf("ids %v, then %v", idsOf(items), idsOf(again))
	}
	if got := methods(t, log); !slices.Equal(got, []string{"initialize", "session/load", "initialize", "session/load"}) {
		t.Errorf("methods %v", got)
	}
}
