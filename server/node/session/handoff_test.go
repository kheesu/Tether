package session

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func makeCompletedTurn(n int, user, assistant string, edits ...string) []*nodev1.Item {
	tid := fmt.Sprintf("t%d", n)
	items := []*nodev1.Item{
		{Id: fmt.Sprintf("u%d", n), Turn: tid, Body: &nodev1.Item_User{User: &nodev1.UserMessage{Text: user}}},
	}
	if len(edits) > 0 {
		var changes []*nodev1.FileChange
		for _, p := range edits {
			changes = append(changes, &nodev1.FileChange{Path: p, Kind: nodev1.FileChangeKind_FILE_CHANGE_KIND_UPDATE})
		}
		items = append(items, &nodev1.Item{
			Id: fmt.Sprintf("tool%d", n), Turn: tid,
			Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
				Name:   "Edit",
				Status: nodev1.ToolStatus_TOOL_STATUS_COMPLETED,
				Detail: &nodev1.ToolCall_FileChanges{FileChanges: &nodev1.FileChangesDetail{Changes: changes}},
			}},
		})
	}
	items = append(items,
		&nodev1.Item{Id: fmt.Sprintf("a%d", n), Turn: tid, Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: assistant}}},
		&nodev1.Item{Id: fmt.Sprintf("e%d", n), Turn: tid, Body: &nodev1.Item_TurnEnd{TurnEnd: &nodev1.TurnEnd{Outcome: nodev1.TurnOutcome_TURN_OUTCOME_COMPLETED}}},
	)
	return items
}

func TestBuildHandoffDeterministicBudgetAndAsymmetricTruncation(t *testing.T) {
	var items []*nodev1.Item
	for i := 1; i <= 12; i++ {
		user := fmt.Sprintf("第%d轮用户需求：%s", i, strings.Repeat("需求详情", 80))
		asst := fmt.Sprintf("过程说明：%s 最终结论#%d", strings.Repeat("中间推理", 400), i)
		items = append(items, makeCompletedTurn(i, user, asst, fmt.Sprintf("src/file_%d.go", i))...)
	}

	text, meta, err := BuildHandoff(HandoffInput{
		SourceNodeID:  "vps-89",
		SourceSession: "sessions/abc",
		SourceAgent:   "codex",
		SourceModel:   "gpt-5.4",
		SourceCwd:     "/srv/app",
		TargetAgent:   "claude",
		TargetModel:   "opus",
		Items:         items,
	})
	if err != nil {
		t.Fatalf("BuildHandoff: %v", err)
	}
	if len(text) > maxHandoffBytes {
		t.Fatalf("handoff length %d exceeds %d", len(text), maxHandoffBytes)
	}
	if !utf8.ValidString(text) {
		t.Fatalf("handoff text is not valid UTF-8")
	}
	if !strings.HasPrefix(text, "<handoff_context>\n") || !strings.HasSuffix(text, "</handoff_context>") {
		t.Fatalf("missing <handoff_context> envelope")
	}
	if !strings.Contains(text, "第1轮用户需求") {
		t.Fatalf("missing Turn 1 initial request anchor")
	}
	// Asymmetric truncation: Turn 12 assistant tail ("最终结论#12") must survive.
	if !strings.Contains(text, "最终结论#12") {
		t.Fatalf("missing Turn 12 assistant tail conclusion")
	}
	// Latest turn activities must be present.
	if !strings.Contains(text, "[edited src/file_12.go]") {
		t.Fatalf("missing latest turn edited activity")
	}
	if meta.SourceTotalTurns != 12 || meta.CutoffTurn != 12 {
		t.Fatalf("meta = %+v", meta)
	}
	if meta.OmittedTurns == 0 || !strings.Contains(text, "## Omitted Turns") {
		t.Fatalf("expected omitted turns TOC, meta=%+v", meta)
	}
	if !strings.Contains(text, `"$TETHER_CLI" thread read vps-89/sessions/abc`) {
		t.Fatalf("missing CLI back-reference command")
	}
}

func TestBuildHandoffCutoffTurn(t *testing.T) {
	var items []*nodev1.Item
	items = append(items, makeCompletedTurn(1, "step 1", "done 1")...)
	items = append(items, makeCompletedTurn(2, "step 2", "done 2")...)
	items = append(items, makeCompletedTurn(3, "step 3", "done 3")...)

	text, meta, err := BuildHandoff(HandoffInput{
		SourceSession: "sessions/s1",
		SourceAgent:   "claude",
		TargetAgent:   "antigravity",
		CutoffTurn:    2,
		Items:         items,
	})
	if err != nil {
		t.Fatalf("BuildHandoff cutoff 2: %v", err)
	}
	if meta.CutoffTurn != 2 || meta.SourceTotalTurns != 3 {
		t.Fatalf("meta = %+v", meta)
	}
	if strings.Contains(text, "done 3") {
		t.Fatalf("turn 3 leaked past cutoff 2")
	}
	if !strings.Contains(text, "done 2") {
		t.Fatalf("turn 2 missing")
	}

	// Failed earlier turn must not yield an impossible cutoff/total ratio like 2/1.
	mixed := []*nodev1.Item{
		{Id: "u1", Turn: "t1", Body: &nodev1.Item_User{User: &nodev1.UserMessage{Text: "fail"}}},
		{Id: "e1", Turn: "t1", Body: &nodev1.Item_TurnEnd{TurnEnd: &nodev1.TurnEnd{Outcome: nodev1.TurnOutcome_TURN_OUTCOME_FAILED}}},
	}
	mixed = append(mixed, makeCompletedTurn(2, "retry", "ok")...)
	mixedText, mixedMeta, err := BuildHandoff(HandoffInput{
		SourceSession: "sessions/s2", SourceAgent: "claude", TargetAgent: "codex", Items: mixed,
	})
	if err != nil {
		t.Fatalf("mixed BuildHandoff: %v", err)
	}
	if mixedMeta.CutoffTurn != 2 || mixedMeta.SourceTotalTurns != 2 || !strings.Contains(mixedText, "turns: 2/2") {
		t.Fatalf("mixed meta = %+v, text = %s", mixedMeta, mixedText)
	}
}

func TestExtractTurnsIgnoresSubagentChildren(t *testing.T) {
	items := []*nodev1.Item{
		{Id: "u1", Turn: "t1", Body: &nodev1.Item_User{User: &nodev1.UserMessage{Text: "Audit repo"}}},
		{Id: "sub_parent", Turn: "t1", Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
			Name: "Agent", Kind: nodev1.ToolKind_TOOL_KIND_TASK, Title: "Research", Status: nodev1.ToolStatus_TOOL_STATUS_COMPLETED,
		}}},
		{Id: "sub_child_edit", Turn: "t1", ParentToolId: "sub_parent", Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
			Name: "Edit", Status: nodev1.ToolStatus_TOOL_STATUS_COMPLETED,
			Detail: &nodev1.ToolCall_FileChanges{FileChanges: &nodev1.FileChangesDetail{Changes: []*nodev1.FileChange{{Path: "child_only.go"}}}},
		}}},
		{Id: "sub_child_text", Turn: "t1", ParentToolId: "sub_parent", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "SUBAGENT PRIVATE OUTPUT"}}},
		{Id: "a1", Turn: "t1", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "Main answer"}}},
		{Id: "e1", Turn: "t1", Body: &nodev1.Item_TurnEnd{TurnEnd: &nodev1.TurnEnd{Outcome: nodev1.TurnOutcome_TURN_OUTCOME_COMPLETED}}},
	}

	turns := ExtractTurns(items)
	if len(turns) != 1 {
		t.Fatalf("got %d turns, want 1", len(turns))
	}
	if turns[0].AssistantText != "Main answer" {
		t.Fatalf("AssistantText = %q, want %q", turns[0].AssistantText, "Main answer")
	}
	for _, act := range turns[0].Activities {
		if strings.Contains(act, "child_only.go") {
			t.Fatalf("subagent child activity leaked: %v", turns[0].Activities)
		}
	}
}
