package codex

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/internal/ids"
	"github.com/1molchuan/trizano/server/node/driver/diff"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// renderItem maps a ThreadItem to a timeline item, or nil for kinds the
// timeline does not show. User messages are added by the session itself.
func renderItem(t *threadItem, completed bool) *nodev1.Item {
	it := &nodev1.Item{Id: t.ID}
	switch t.Type {
	case "agentMessage", "plan":
		it.Body = &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: t.Text, Streaming: !completed, Plan: t.Type == "plan"}}
	case "reasoning":
		text := strings.Join(t.Summary, "\n\n")
		if text == "" {
			var content []string
			json.Unmarshal(t.Content, &content)
			text = strings.Join(content, "\n\n")
		}
		it.Body = &nodev1.Item_Reasoning{Reasoning: &nodev1.Reasoning{Text: text, Streaming: !completed}}
	case "commandExecution":
		kind, title := commandKindAndTitle(t.Command, t.CommandActions)
		call := &nodev1.ToolCall{
			Name:   t.Type,
			Kind:   kind,
			Title:  title,
			Status: toolStatus(t.Status),
			Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: t.Command, Cwd: t.Cwd, ExitCode: t.ExitCode}},
		}
		if t.AggregatedOutput != nil {
			call.Output = *t.AggregatedOutput
		}
		it.Body = &nodev1.Item_Tool{Tool: call}
	case "fileChange":
		detail := &nodev1.FileChangesDetail{}
		for _, ch := range t.Changes {
			path := ch.Path
			if ch.Kind.MovePath != "" && ch.Kind.MovePath != path {
				path = path + " → " + ch.Kind.MovePath
			}
			unified := ch.Diff
			if unified != "" && !strings.HasPrefix(unified, "@@") && !strings.HasPrefix(unified, "---") && !strings.HasPrefix(unified, "diff ") {
				switch ch.Kind.Type {
				case "add":
					unified = diff.Unified(ch.Path, "", unified)
				case "delete":
					unified = diff.Unified(ch.Path, unified, "")
				}
			}
			detail.Changes = append(detail.Changes, &nodev1.FileChange{Path: path, Kind: changeKind(ch.Kind.Type), UnifiedDiff: unified})
		}
		title := ""
		if len(t.Changes) > 0 {
			title = t.Changes[0].Path
			if n := len(t.Changes) - 1; n > 0 {
				title += fmt.Sprintf(l10n.T(" and %d more files"), n+1)
			}
		}
		it.Body = &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
			Name: t.Type, Kind: nodev1.ToolKind_TOOL_KIND_EDIT, Title: title, Status: toolStatus(t.Status),
			Detail: &nodev1.ToolCall_FileChanges{FileChanges: detail},
		}}
	case "mcpToolCall":
		call := &nodev1.ToolCall{
			Name: t.Server + "/" + t.Tool, Kind: nodev1.ToolKind_TOOL_KIND_OTHER, Title: t.Server + " · " + t.Tool,
			Status: toolStatus(t.Status), Input: structOf(t.Arguments),
		}
		if t.Error != nil {
			call.Output = t.Error.Message
		} else if len(t.Result) > 0 && strings.TrimSpace(string(t.Result)) != "null" {
			call.Output = mcpResultText(t.Result)
		}
		it.Body = &nodev1.Item_Tool{Tool: call}
	case "collabAgentToolCall":
		first, _, _ := strings.Cut(strings.TrimSpace(t.Prompt), "\n")
		var msgs []string
		for _, id := range t.ReceiverThreadIDs {
			if st, ok := t.AgentsStates[id]; ok && st.Message != nil && strings.TrimSpace(*st.Message) != "" {
				msgs = append(msgs, strings.TrimSpace(*st.Message))
			}
		}
		if len(msgs) == 0 {
			for _, st := range t.AgentsStates {
				if st.Message != nil && strings.TrimSpace(*st.Message) != "" {
					msgs = append(msgs, strings.TrimSpace(*st.Message))
				}
			}
		}
		call := &nodev1.ToolCall{
			Name:   t.Tool,
			Kind:   nodev1.ToolKind_TOOL_KIND_OTHER,
			Title:  cmp.Or(first, t.Tool),
			Status: toolStatus(t.Status),
		}
		if t.Tool == "spawnAgent" {
			call.Kind = nodev1.ToolKind_TOOL_KIND_TASK
			sub := &nodev1.SubagentDetail{
				SubagentType: t.Tool,
				Model:        t.Model,
				Prompt:       t.Prompt,
				Background:   true,
			}
			if len(t.ReceiverThreadIDs) > 0 {
				sub.SubagentId = t.ReceiverThreadIDs[0]
			}
			if len(msgs) > 0 {
				sub.Progress = msgs[len(msgs)-1]
			}
			call.Detail = &nodev1.ToolCall_Subagent{Subagent: sub}
		}
		if completed && len(msgs) > 0 {
			call.Output = strings.Join(msgs, "\n\n")
		}
		it.Body = &nodev1.Item_Tool{Tool: call}
	case "webSearch":
		status := nodev1.ToolStatus_TOOL_STATUS_RUNNING
		if completed {
			status = nodev1.ToolStatus_TOOL_STATUS_COMPLETED
		}
		it.Body = &nodev1.Item_Tool{Tool: &nodev1.ToolCall{Name: t.Type, Kind: nodev1.ToolKind_TOOL_KIND_FETCH, Title: t.Query, Status: status}}
	case "enteredReviewMode":
		it.Body = &nodev1.Item_Notice{Notice: &nodev1.Notice{Level: nodev1.NoticeLevel_NOTICE_LEVEL_INFO, Text: l10n.T("Reviewing:") + t.Review}}
	case "exitedReviewMode":
		it.Body = &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: t.Review}}
	case "contextCompaction":
		it.Body = &nodev1.Item_Notice{Notice: &nodev1.Notice{Level: nodev1.NoticeLevel_NOTICE_LEVEL_INFO, Text: l10n.T("Context compacted")}}
	default:
		return nil
	}
	return it
}

func commandKindAndTitle(cmd string, actions []commandAction) (nodev1.ToolKind, string) {
	if len(actions) == 0 {
		return nodev1.ToolKind_TOOL_KIND_SHELL, cmd
	}
	allRead, allSearch := true, true
	for _, a := range actions {
		switch a.Type {
		case "read", "listFiles":
			allSearch = false
		case "search":
			allRead = false
		default:
			allRead, allSearch = false, false
		}
	}
	switch {
	case allRead:
		var labels []string
		for _, a := range actions {
			if l := cmp.Or(a.Path, a.Name); l != "" {
				labels = append(labels, l)
			}
		}
		return nodev1.ToolKind_TOOL_KIND_READ, cmp.Or(strings.Join(labels, ", "), cmd)
	case allSearch:
		var labels []string
		for _, a := range actions {
			if l := strings.TrimSpace(a.Query + " " + a.Path); l != "" {
				labels = append(labels, l)
			}
		}
		return nodev1.ToolKind_TOOL_KIND_SEARCH, cmp.Or(strings.Join(labels, ", "), cmd)
	default:
		return nodev1.ToolKind_TOOL_KIND_SHELL, cmd
	}
}

func planItem(n *planNotification) *nodev1.Item {
	list := &nodev1.TodoList{}
	for _, s := range n.Plan {
		state := nodev1.TodoState_TODO_STATE_PENDING
		switch s.Status {
		case "inProgress":
			state = nodev1.TodoState_TODO_STATE_IN_PROGRESS
		case "completed":
			state = nodev1.TodoState_TODO_STATE_COMPLETED
		}
		list.Todos = append(list.Todos, &nodev1.Todo{Text: s.Step, State: state})
	}
	return &nodev1.Item{Id: "plan-" + n.TurnID, Body: &nodev1.Item_Todos{Todos: list}}
}

func toolStatus(s string) nodev1.ToolStatus {
	switch s {
	case "completed":
		return nodev1.ToolStatus_TOOL_STATUS_COMPLETED
	case "failed":
		return nodev1.ToolStatus_TOOL_STATUS_FAILED
	case "declined", "interrupted":
		return nodev1.ToolStatus_TOOL_STATUS_CANCELED
	default:
		return nodev1.ToolStatus_TOOL_STATUS_RUNNING
	}
}

func changeKind(kind string) nodev1.FileChangeKind {
	switch kind {
	case "add":
		return nodev1.FileChangeKind_FILE_CHANGE_KIND_ADD
	case "delete":
		return nodev1.FileChangeKind_FILE_CHANGE_KIND_DELETE
	default:
		return nodev1.FileChangeKind_FILE_CHANGE_KIND_UPDATE
	}
}

func structOf(raw json.RawMessage) *structpb.Struct {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	s, _ := structpb.NewStruct(m)
	return s
}

func joinParagraphs(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

func mcpResultText(raw json.RawMessage) string {
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &parsed) == nil && len(parsed.Content) > 0 {
		var parts []string
		for _, c := range parsed.Content {
			if c.Text != "" {
				parts = append(parts, c.Text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return string(raw)
}

func notice(level nodev1.NoticeLevel, text string) *nodev1.Item {
	return &nodev1.Item{
		Id:   "notice-" + ids.New(),
		Body: &nodev1.Item_Notice{Notice: &nodev1.Notice{Level: level, Text: text}},
	}
}
