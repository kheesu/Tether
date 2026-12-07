package codex

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kheesu/tether/server/node/driver"
)

var skillsList = map[string]any{"data": []any{map[string]any{"cwd": "/w", "errors": []any{}, "skills": []any{
	map[string]any{"name": "lint-fix", "description": "Fix the lint errors of the changed files", "path": "/s/lint-fix/SKILL.md", "enabled": true, "scope": "repo",
		"interface": map[string]any{"shortDescription": "修复 lint 错误"}},
	map[string]any{"name": "old", "description": "Off", "path": "/s/old/SKILL.md", "enabled": false, "scope": "user"},
	map[string]any{"name": "review", "description": "Shadowed", "path": "/s/review/SKILL.md", "enabled": true, "scope": "user"},
}}}}

func TestSlashCommands(t *testing.T) {
	p := newFakeProcess(func(method string, params json.RawMessage) any {
		switch method {
		case "skills/list":
			return skillsList
		case "thread/compact/start":
			return map[string]any{}
		case "review/start":
			return map[string]any{"turn": map[string]any{"id": "rt"}, "reviewThreadId": "th"}
		}
		return thread(method, params)
	})
	c := start(p, driver.Spec{Cwd: "/w"})
	defer func() {
		c.Close()
		for range c.events {
		}
	}()
	next(t, c) // the handle
	next(t, c) // the selection
	cmds := next(t, c).(driver.Commands).List
	var names []string
	for _, cmd := range cmds {
		names = append(names, cmd.Name)
	}
	if strings.Join(names, " ") != "compact review lint-fix" || cmds[1].ArgumentHint != "<可选的审阅要求>" || cmds[2].Description != "修复 lint 错误" {
		t.Fatalf("commands %v", cmds)
	}
	if list := p.request(t, "skills/list"); string(list.Params) != `{"cwds":["/w"]}` {
		t.Errorf("skills/list %s", list.Params)
	}

	for _, tc := range []struct{ text, method, params string }{
		{"/compact", "thread/compact/start", `{"threadId":"th"}`},
		{"/review", "review/start", `{"threadId":"th","target":{"type":"uncommittedChanges"}}`},
		{"/review  look at\nthe tests ", "review/start", `{"threadId":"th","target":{"type":"custom","instructions":"look at\nthe tests"}}`},
		{"/lint-fix the parser", "turn/start", `"input":[{"type":"skill","name":"lint-fix","path":"/s/lint-fix/SKILL.md"},{"type":"text","text":"the parser"}]`},
		{"/lint-fix", "turn/start", `"input":[{"type":"skill","name":"lint-fix","path":"/s/lint-fix/SKILL.md"}],`},
		{"/old please", "turn/start", `"input":[{"type":"text","text":"/old please"}]`},
	} {
		sent := p.sentCount()
		c.Send(driver.Input{Text: tc.text})
		got := p.awaitRequest(t, sent, tc.method)
		if !strings.Contains(string(got.Params), tc.params) {
			t.Errorf("%q sent %s %s", tc.text, tc.method, got.Params)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turnID != "rt" {
		t.Errorf("turn id %q after review/start", c.turnID)
	}
}

func TestSlashCommand(t *testing.T) {
	for _, tc := range []struct{ text, name, args string }{
		{"/compact", "compact", ""},
		{"/review\tfocus here ", "review", "focus here"},
		{"/", "", ""},
		{"hello /compact", "", ""},
	} {
		name, args, ok := slashCommand(tc.text)
		if name != tc.name || args != tc.args || ok != (tc.name != "") {
			t.Errorf("%q: %q %q %v", tc.text, name, args, ok)
		}
	}
}

func (f *fakeProcess) sentCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// awaitRequest waits for the first request with method after the first
// `after` messages sent.
func (f *fakeProcess) awaitRequest(t *testing.T, after int, method string) sentMessage {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		f.mu.Lock()
		for _, m := range f.sent[after:] {
			if m.Method == method {
				f.mu.Unlock()
				return m
			}
		}
		f.mu.Unlock()
	}
	t.Fatalf("no %s sent", method)
	return sentMessage{}
}
