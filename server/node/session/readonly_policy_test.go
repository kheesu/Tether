package session

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/structpb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/store"
)

func stdOptions() []*nodev1.PromptOption {
	return []*nodev1.PromptOption{
		{Id: "allow_always", Label: "总是允许", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ALWAYS},
		{Id: "allow_once", Label: "仅允许本次", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
		{Id: "deny", Label: "拒绝", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
	}
}

func TestEvaluateReadOnlyPrompt(t *testing.T) {
	t.Run("question passes through", func(t *testing.T) {
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_QUESTION,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, nil)
		if d.action != readOnlyPassThrough {
			t.Fatalf("got %+v, want pass-through", d)
		}
	})

	t.Run("plan denied", func(t *testing.T) {
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_PLAN,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, nil)
		if d.action != readOnlyDeny || d.optionID != "deny" || !strings.Contains(d.reason, "只读分析模式") {
			t.Fatalf("got %+v", d)
		}
	})

	t.Run("nil linked tool fail-closed", func(t *testing.T) {
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, nil)
		if d.action != readOnlyDeny || d.optionID != "deny" {
			t.Fatalf("got %+v, want deny", d)
		}
	})

	for _, kind := range []nodev1.ToolKind{
		nodev1.ToolKind_TOOL_KIND_READ,
		nodev1.ToolKind_TOOL_KIND_SEARCH,
		nodev1.ToolKind_TOOL_KIND_FETCH,
		nodev1.ToolKind_TOOL_KIND_TASK,
	} {
		t.Run("allow "+kind.String(), func(t *testing.T) {
			d := evaluateReadOnlyPrompt(&nodev1.Prompt{
				Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
				State:   nodev1.PromptState_PROMPT_STATE_PENDING,
				Options: stdOptions(),
			}, &nodev1.ToolCall{Kind: kind})
			if d.action != readOnlyAllow || d.optionID != "allow_once" {
				t.Fatalf("got %+v, want allow_once", d)
			}
		})
	}

	t.Run("shell readonly allowed with ALLOW_ONCE", func(t *testing.T) {
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, &nodev1.ToolCall{
			Kind:   nodev1.ToolKind_TOOL_KIND_SHELL,
			Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: "find . -maxdepth 2 | sort"}},
		})
		if d.action != readOnlyAllow || d.optionID != "allow_once" {
			t.Fatalf("got %+v, want allow_once", d)
		}
	})

	t.Run("shell write denied", func(t *testing.T) {
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, &nodev1.ToolCall{
			Kind:   nodev1.ToolKind_TOOL_KIND_SHELL,
			Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: "rm -rf /tmp/x"}},
		})
		if d.action != readOnlyDeny || d.optionID != "deny" || !strings.Contains(d.reason, "只读命令") {
			t.Fatalf("got %+v", d)
		}
	})

	t.Run("shell BypassSandbox denied even for readonly cmd", func(t *testing.T) {
		in, _ := structpb.NewStruct(map[string]any{"CommandLine": "ls -la", "BypassSandbox": true})
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, &nodev1.ToolCall{
			Kind:   nodev1.ToolKind_TOOL_KIND_SHELL,
			Input:  in,
			Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: "ls -la"}},
		})
		if d.action != readOnlyDeny || d.optionID != "deny" {
			t.Fatalf("got %+v, want deny for BypassSandbox", d)
		}
	})

	t.Run("edit denied", func(t *testing.T) {
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, &nodev1.ToolCall{Kind: nodev1.ToolKind_TOOL_KIND_EDIT})
		if d.action != readOnlyDeny || !strings.Contains(d.reason, "修改、创建或删除文件") {
			t.Fatalf("got %+v", d)
		}
	})

	t.Run("other ToolSearch allowed, unknown other denied", func(t *testing.T) {
		allow := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, &nodev1.ToolCall{Kind: nodev1.ToolKind_TOOL_KIND_OTHER, Name: "ToolSearch"})
		if allow.action != readOnlyAllow || allow.optionID != "allow_once" {
			t.Fatalf("ToolSearch got %+v, want allow_once", allow)
		}

		deny := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: stdOptions(),
		}, &nodev1.ToolCall{Kind: nodev1.ToolKind_TOOL_KIND_OTHER, Name: "mcp__custom__mutate"})
		if deny.action != readOnlyDeny {
			t.Fatalf("unknown other tool got %+v, want deny", deny)
		}
	})

	t.Run("codex prefers decline over cancel and amendment", func(t *testing.T) {
		codexOpts := []*nodev1.PromptOption{
			{Id: "accept", Label: "仅允许本次", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
			{Id: `{"applyNetworkPolicyAmendment":{"host":"x"}}`, Label: "总是拒绝", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
			{Id: "cancel", Label: "拒绝并停止", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
			{Id: "decline", Label: "拒绝", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
		}
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: codexOpts,
		}, &nodev1.ToolCall{Kind: nodev1.ToolKind_TOOL_KIND_EDIT})
		if d.action != readOnlyDeny || d.optionID != "decline" {
			t.Fatalf("codex deny option = %+v, want decline", d)
		}
	})

	t.Run("acp prefers reject_once over reject_always", func(t *testing.T) {
		acpOpts := []*nodev1.PromptOption{
			{Id: "allow_once", Label: "允许", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
			{Id: "reject_always", Label: "总是拒绝", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
			{Id: "reject_once", Label: "拒绝", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
		}
		d := evaluateReadOnlyPrompt(&nodev1.Prompt{
			Kind:    nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State:   nodev1.PromptState_PROMPT_STATE_PENDING,
			Options: acpOpts,
		}, &nodev1.ToolCall{Kind: nodev1.ToolKind_TOOL_KIND_EDIT})
		if d.action != readOnlyDeny || d.optionID != "reject_once" {
			t.Fatalf("acp deny option = %+v, want reject_once", d)
		}
	})
}

func TestReadOnlySessionAutoPolicyAndModeGuard(t *testing.T) {
	cat := &nodev1.Agent{
		Models:       []*nodev1.AgentModel{{Id: "m1"}},
		DefaultModel: "m1",
		DefaultMode:  "default",
		Modes: []*nodev1.AgentMode{
			{Id: "default", Level: nodev1.ModeLevel_MODE_LEVEL_ASK},
			{Id: "acceptEdits", Level: nodev1.ModeLevel_MODE_LEVEL_ACCEPT_EDITS},
			{Id: "auto", Level: nodev1.ModeLevel_MODE_LEVEL_AUTO},
			{Id: "dangerously-skip-permissions", Level: nodev1.ModeLevel_MODE_LEVEL_FULL_ACCESS},
		},
	}
	d := &fakeDriver{catalog: cat}
	m, _ := startManager(t, openStore(t), d)
	eventually(t, "probe", func() bool {
		a, _ := m.agent("fake")
		return len(a.Models) > 0
	})

	created, err := m.Create(t.Context(), &nodev1.CreateSessionRequest{
		Agent:     "fake",
		Workspace: "workspaces/w",
		ReadOnly:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !created.ReadOnly {
		t.Fatal("created session ReadOnly = false, want true")
	}

	sess, err := m.Get(created.Name)
	if err != nil {
		t.Fatal(err)
	}

	// UpdateSession must block escalating to write/auto/full-access modes.
	for _, badMode := range []string{"acceptEdits", "auto", "dangerously-skip-permissions"} {
		bm := badMode
		if _, err := sess.Update(t.Context(), &nodev1.UpdateSessionRequest{Mode: &bm}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("Update(mode=%s) err = %v, want CodeFailedPrecondition", badMode, err)
		}
	}
	// Non-mode updates (e.g. rename) still succeed.
	newTitle := "readonly-renamed"
	if _, err := sess.Update(t.Context(), &nodev1.UpdateSessionRequest{Title: &newTitle}); err != nil {
		t.Fatalf("rename on read_only session failed: %v", err)
	}

	// Start a long turn and verify driver.Spec.ReadOnly is true.
	turnSeq, err := sess.SendWithMode(t.Context(), "long", nil, nodev1.SendMode_SEND_MODE_UNSPECIFIED)
	if err != nil {
		t.Fatal(err)
	}
	if !d.spec(0).ReadOnly {
		t.Fatal("driver.Spec.ReadOnly = false, want true")
	}
	c := d.conn(0)

	// 1. Read-only shell tool -> auto-allowed with allow_once, Attention stays false.
	c.emit(
		driver.Upsert{Item: &nodev1.Item{
			Id: "tool-ro",
			Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
				Name:   "Bash",
				Kind:   nodev1.ToolKind_TOOL_KIND_SHELL,
				Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: "git status"}},
			}},
		}},
		driver.Upsert{Item: &nodev1.Item{
			Id: "perm-ro",
			Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
				Kind:     nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
				State:    nodev1.PromptState_PROMPT_STATE_PENDING,
				ToolItem: "tool-ro",
				Options:  stdOptions(),
			}},
		}},
		// 2. Edit tool -> auto-denied, Attention stays false, autoDenied++
		driver.Upsert{Item: &nodev1.Item{
			Id: "tool-edit",
			Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
				Name: "Edit",
				Kind: nodev1.ToolKind_TOOL_KIND_EDIT,
			}},
		}},
		driver.Upsert{Item: &nodev1.Item{
			Id: "perm-edit",
			Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
				Kind:     nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
				State:    nodev1.PromptState_PROMPT_STATE_PENDING,
				ToolItem: "tool-edit",
				Options:  stdOptions(),
			}},
		}},
		// 3. Write shell -> auto-denied, Attention stays false, autoDenied++
		driver.Upsert{Item: &nodev1.Item{
			Id: "tool-rw",
			Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
				Name:   "Bash",
				Kind:   nodev1.ToolKind_TOOL_KIND_SHELL,
				Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: "rm -rf /tmp/x"}},
			}},
		}},
		driver.Upsert{Item: &nodev1.Item{
			Id: "perm-rw",
			Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
				Kind:     nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
				State:    nodev1.PromptState_PROMPT_STATE_PENDING,
				ToolItem: "tool-rw",
				Options:  stdOptions(),
			}},
		}},
	)

	eventually(t, "three auto answers", func() bool {
		return len(c.recordedAnswers()) == 3
	})
	answers := c.recordedAnswers()
	if answers[0].itemID != "perm-ro" || answers[0].option != "allow_once" {
		t.Fatalf("answer[0] = %+v, want perm-ro allow_once", answers[0])
	}
	if answers[1].itemID != "perm-edit" || answers[1].option != "deny" || answers[1].text == "" {
		t.Fatalf("answer[1] = %+v, want perm-edit deny with reason", answers[1])
	}
	if answers[2].itemID != "perm-rw" || answers[2].option != "deny" || answers[2].text == "" {
		t.Fatalf("answer[2] = %+v, want perm-rw deny with reason", answers[2])
	}

	snap, err := sess.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Attention {
		t.Fatal("Attention should stay false after auto-handled tool approvals")
	}

	// 4. Question prompt MUST pass through as PENDING and set Attention=true.
	c.emit(driver.Upsert{Item: &nodev1.Item{
		Id: "perm-q",
		Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
			Kind:  nodev1.PromptKind_PROMPT_KIND_QUESTION,
			State: nodev1.PromptState_PROMPT_STATE_PENDING,
			Title: "Which API version?",
			Options: []*nodev1.PromptOption{
				{Id: "allow_once", Label: "提交回答", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
				{Id: "deny", Label: "不回答", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
			},
			Questions: []*nodev1.PromptQuestion{{Question: "v1 or v2?"}},
		}},
	}})
	eventually(t, "question attention", func() bool {
		s, err := sess.Snapshot(t.Context())
		return err == nil && s.Attention
	})
	if len(c.recordedAnswers()) != 3 {
		t.Fatalf("question prompt should not be auto-answered, got %+v", c.recordedAnswers())
	}

	// Finish turn and check readTurnResult AutoDenied count.
	c.emit(
		driver.Upsert{Item: &nodev1.Item{Id: "txt-1", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "analysis complete"}}}},
		driver.TurnEnded{},
	)
	eventually(t, "turn idle", func() bool {
		s, err := sess.Snapshot(t.Context())
		return err == nil && s.State == nodev1.SessionState_SESSION_STATE_IDLE
	})
	res, err := sess.readTurnResult(t.Context(), turnSeq)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "analysis complete" || res.AutoDenied != 2 {
		t.Fatalf("readTurnResult = %+v, want Text='analysis complete', AutoDenied=2", res)
	}
}

func TestDiscussionReadOnlyNotices(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	// First participant runs read-only shell (all allowed -> 0 notices);
	// second participant attempts an edit (auto-denied -> 1 info notice).
	roDrv := &discMockDriver{
		agentInfo: &nodev1.Agent{
			Id:           "antigravity",
			Title:        "Antigravity",
			Version:      "1.0",
			DefaultModel: "gemini",
			DefaultMode:  "default",
			Models:       []*nodev1.AgentModel{{Id: "gemini"}},
			Modes: []*nodev1.AgentMode{
				{Id: "default", Level: nodev1.ModeLevel_MODE_LEVEL_ASK},
				{Id: "plan", Level: nodev1.ModeLevel_MODE_LEVEL_UNSPECIFIED},
			},
		},
		onSend: func(c *discMockConn, _ driver.Input) {
			c.events <- driver.Upsert{Item: &nodev1.Item{
				Id: "t-ro",
				Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
					Name:   "run_command",
					Kind:   nodev1.ToolKind_TOOL_KIND_SHELL,
					Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: "find . -maxdepth 2 | sort"}},
				}},
			}}
			c.events <- driver.Upsert{Item: &nodev1.Item{
				Id: "p-ro",
				Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
					Kind:     nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
					State:    nodev1.PromptState_PROMPT_STATE_PENDING,
					ToolItem: "t-ro",
					Options:  stdOptions(),
				}},
			}}
			<-c.ansCh
			c.events <- driver.Upsert{Item: &nodev1.Item{Id: "txt-ro", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "ro ok\n<!-- discussion-meta -->\nSTANCE: ok\nCONFIDENCE: high\nSTATUS: PASS"}}}}
			c.events <- driver.TurnEnded{}
		},
	}
	editDrv := &discMockDriver{
		agentInfo: &nodev1.Agent{
			Id:           "claude",
			Title:        "Claude",
			Version:      "1.0",
			SupportsPlan: true,
			DefaultModel: "sonnet",
			DefaultMode:  "default",
			Models:       []*nodev1.AgentModel{{Id: "sonnet"}},
			Modes: []*nodev1.AgentMode{
				{Id: "default", Level: nodev1.ModeLevel_MODE_LEVEL_ASK},
			},
		},
		onSend: func(c *discMockConn, _ driver.Input) {
			c.events <- driver.Upsert{Item: &nodev1.Item{
				Id: "t-ed",
				Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
					Name: "Edit",
					Kind: nodev1.ToolKind_TOOL_KIND_EDIT,
				}},
			}}
			c.events <- driver.Upsert{Item: &nodev1.Item{
				Id: "p-ed",
				Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
					Kind:     nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
					State:    nodev1.PromptState_PROMPT_STATE_PENDING,
					ToolItem: "t-ed",
					Options:  stdOptions(),
				}},
			}}
			<-c.ansCh
			c.events <- driver.Upsert{Item: &nodev1.Item{Id: "txt-ed", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "ed ok\n<!-- discussion-meta -->\nSTANCE: ok\nCONFIDENCE: high\nSTATUS: PASS"}}}}
			c.events <- driver.TurnEnded{}
		},
	}

	mgr, err := NewManager(t.Context(), st, func(*nodev1.Event) {}, discTestWS{"workspaces/w": dir}, discTestAtt{},
		map[string]driver.Driver{"antigravity": roDrv, "claude": editDrv}, []string{"antigravity", "claude"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	eventually(t, "agents probed", func() bool {
		a1, err1 := mgr.agent("antigravity")
		a2, err2 := mgr.agent("claude")
		return err1 == nil && err2 == nil && len(a1.Models) > 0 && len(a2.Models) > 0
	})

	room, err := mgr.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w",
		Agent:     DiscussionAgentID,
		Title:     "ReadOnly Notice Test",
		Text:      "Review repo",
		Discussion: &nodev1.DiscussionConfig{
			Preset:    "committee",
			MaxRounds: 1,
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "Agy", Agent: "antigravity", Role: "member"},
				{Id: "p2", Name: "Claude", Agent: "claude", Role: "member"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	roomSess, err := mgr.Get(room.Name)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		snap, err := roomSess.Snapshot(t.Context())
		if err == nil && snap.State == nodev1.SessionState_SESSION_STATE_IDLE {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("discussion did not finish in time")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Verify both participants ran with ReadOnly=true.
	roDrv.mu.Lock()
	if len(roDrv.specs) == 0 || !roDrv.specs[0].ReadOnly {
		t.Errorf("antigravity participant spec = %+v, want ReadOnly=true", roDrv.specs)
	}
	roDrv.mu.Unlock()
	editDrv.mu.Lock()
	if len(editDrv.specs) == 0 || !editDrv.specs[0].ReadOnly {
		t.Errorf("claude participant spec = %+v, want ReadOnly=true", editDrv.specs)
	}
	editDrv.mu.Unlock()

	view, err := roomSess.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var agyBlocked, claudeBlocked int
	for _, it := range view.Items {
		n := it.GetNotice()
		if n == nil || n.Level != nodev1.NoticeLevel_NOTICE_LEVEL_INFO {
			continue
		}
		if strings.Contains(n.Text, "已拦截 Agy") {
			agyBlocked++
		}
		if strings.Contains(n.Text, "已拦截 Claude 的 1 项写/受限操作，详情见子会话") {
			claudeBlocked++
		}
	}
	if agyBlocked != 0 {
		t.Errorf("expected 0 block notices for Agy (all readonly), got %d", agyBlocked)
	}
	if claudeBlocked == 0 {
		t.Errorf("expected info block notice for Claude edit denial, items=%v", view.Items)
	}
}
