package claude

import (
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver/diff"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// toolInput is the union of the tool inputs this driver presents specially.
type toolInput struct {
	Command      string `json:"command"`
	Description  string `json:"description"`
	FilePath     string `json:"file_path"`
	NotebookPath string `json:"notebook_path"`
	OldString    string `json:"old_string"`
	NewString    string `json:"new_string"`
	NewSource    string `json:"new_source"`
	Content      string `json:"content"`
	Edits        []struct {
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
	} `json:"edits"`
	Pattern         string `json:"pattern"`
	Path            string `json:"path"`
	URL             string `json:"url"`
	Query           string `json:"query"`
	Prompt          string `json:"prompt"`
	Message         string `json:"message"`
	Plan            string `json:"plan"`
	SubagentType    string `json:"subagent_type"`
	AgentType       string `json:"agent_type"`
	Name            string `json:"name"`
	Model           string `json:"model"`
	Skill           string `json:"skill"`
	RunInBackground bool   `json:"run_in_background"`
	Todos           []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"todos"`
}

// toolItem renders a tool_use block. TodoWrite becomes a todo list.
func toolItem(id, name string, raw json.RawMessage) *nodev1.Item {
	name = builtinName(name)
	var in toolInput
	json.Unmarshal(raw, &in)
	if name == "TodoWrite" {
		return &nodev1.Item{Id: id, Body: &nodev1.Item_Todos{Todos: todoList(in)}}
	}
	call := &nodev1.ToolCall{
		Name:   name,
		Status: nodev1.ToolStatus_TOOL_STATUS_RUNNING,
		Input:  structInput(raw),
	}
	switch name {
	case "Bash":
		call.Kind = nodev1.ToolKind_TOOL_KIND_SHELL
		call.Title = firstNonEmpty(in.Description, in.Command)
		call.Detail = &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: in.Command}}
	case "Skill":
		call.Kind = nodev1.ToolKind_TOOL_KIND_SKILL
		call.Title = firstNonEmpty(in.Skill, name)
	case "Read", "NotebookRead":
		call.Kind = nodev1.ToolKind_TOOL_KIND_READ
		call.Title = firstNonEmpty(in.FilePath, in.NotebookPath)
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		call.Kind = nodev1.ToolKind_TOOL_KIND_EDIT
		call.Title = firstNonEmpty(in.FilePath, in.NotebookPath)
		call.Detail = &nodev1.ToolCall_FileChanges{FileChanges: fileChanges(name, in)}
	case "Grep", "Glob":
		call.Kind = nodev1.ToolKind_TOOL_KIND_SEARCH
		call.Title = strings.TrimSpace(in.Pattern + " " + in.Path)
	case "WebFetch":
		call.Kind = nodev1.ToolKind_TOOL_KIND_FETCH
		call.Title = in.URL
	case "WebSearch":
		call.Kind = nodev1.ToolKind_TOOL_KIND_FETCH
		call.Title = in.Query
	case "Task", "Agent":
		call.Kind = nodev1.ToolKind_TOOL_KIND_TASK
		prompt := firstNonEmpty(in.Prompt, in.Message)
		first, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
		call.Title = firstNonEmpty(in.Description, first, name)
		call.Detail = &nodev1.ToolCall_Subagent{Subagent: &nodev1.SubagentDetail{
			SubagentType: firstNonEmpty(in.SubagentType, in.AgentType, in.Name),
			Model:        in.Model,
			Prompt:       prompt,
			Background:   in.RunInBackground,
		}}
	default:
		call.Kind = nodev1.ToolKind_TOOL_KIND_OTHER
		call.Title = name
	}
	return &nodev1.Item{Id: id, Body: &nodev1.Item_Tool{Tool: call}}
}

func fileChanges(name string, in toolInput) *nodev1.FileChangesDetail {
	path := firstNonEmpty(in.FilePath, in.NotebookPath)
	change := &nodev1.FileChange{Path: path, Kind: nodev1.FileChangeKind_FILE_CHANGE_KIND_UPDATE}
	switch name {
	case "Write":
		change.Kind = nodev1.FileChangeKind_FILE_CHANGE_KIND_ADD
		change.UnifiedDiff = diff.Unified(path, "", in.Content)
	case "Edit":
		change.UnifiedDiff = diff.Unified(path, in.OldString, in.NewString)
	case "NotebookEdit":
		if in.NewSource != "" {
			change.UnifiedDiff = diff.Unified(path, "", in.NewSource)
		}
	case "MultiEdit":
		var hunks []string
		for _, e := range in.Edits {
			hunks = append(hunks, diff.Unified(path, e.OldString, e.NewString))
		}
		change.UnifiedDiff = strings.Join(hunks, "")
	}
	return &nodev1.FileChangesDetail{Changes: []*nodev1.FileChange{change}}
}

func todoList(in toolInput) *nodev1.TodoList {
	list := &nodev1.TodoList{}
	for _, t := range in.Todos {
		state := nodev1.TodoState_TODO_STATE_PENDING
		switch t.Status {
		case "in_progress":
			state = nodev1.TodoState_TODO_STATE_IN_PROGRESS
		case "completed":
			state = nodev1.TodoState_TODO_STATE_COMPLETED
		}
		list.Todos = append(list.Todos, &nodev1.Todo{Text: t.Content, State: state})
	}
	return list
}

// structInput converts a tool input, always a JSON object, for display.
func structInput(raw json.RawMessage) *structpb.Struct {
	var m map[string]any
	json.Unmarshal(raw, &m)
	s, _ := structpb.NewStruct(m)
	return s
}

// permissionPrompt renders a can_use_tool request as a prompt item.
func permissionPrompt(requestID string, req *controlRequest) *nodev1.Item {
	var in toolInput
	json.Unmarshal(req.Input, &in)
	prompt := &nodev1.Prompt{
		Kind:     nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
		State:    nodev1.PromptState_PROMPT_STATE_PENDING,
		Title:    firstNonEmpty(req.Title, l10n.T("Allow using ")+req.ToolName+l10n.T("?")),
		ToolItem: req.ToolUseID,
	}
	switch builtinName(req.ToolName) {
	case "AskUserQuestion":
		return promptItem(requestID, questionPrompt(req))
	case "ExitPlanMode":
		prompt.Kind = nodev1.PromptKind_PROMPT_KIND_PLAN
		prompt.Title = l10n.T("Carry out this plan?")
		prompt.Body = in.Plan
		prompt.Options = []*nodev1.PromptOption{
			{Id: optionAllow, Label: l10n.T("Run"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
		}
		// The suggestions switch to acceptEdits.
		if hasSuggestions(req.Suggestions) {
			prompt.Options = append(prompt.Options, &nodev1.PromptOption{
				Id: optionAllowAlways, Label: l10n.T("Run and accept edits automatically"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ALWAYS,
			})
		}
		prompt.Options = append(prompt.Options, &nodev1.PromptOption{
			Id: optionDeny, Label: l10n.T("Keep planning"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY,
		})
		return promptItem(requestID, prompt)
	case "Bash":
		prompt.Body = fmt.Sprintf("```sh\n%s\n```", in.Command)
	default:
		pretty, _ := json.MarshalIndent(json.RawMessage(req.Input), "", "  ")
		prompt.Body = fmt.Sprintf("```json\n%s\n```", pretty)
	}
	if d := firstNonEmpty(req.Description, in.Description); d != "" {
		prompt.Body = d + "\n\n" + prompt.Body
	}
	prompt.Options = []*nodev1.PromptOption{
		{Id: optionAllow, Label: l10n.T("Allow once"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
	}
	if hasSuggestions(req.Suggestions) {
		prompt.Options = append(prompt.Options, &nodev1.PromptOption{
			Id: optionAllowAlways, Label: sessionAllowLabel(req.Suggestions), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ALWAYS,
		})
	}
	prompt.Options = append(prompt.Options, &nodev1.PromptOption{
		Id: optionDeny, Label: l10n.T("Deny"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY,
	})
	return promptItem(requestID, prompt)
}

// questionPrompt renders AskUserQuestion: the person answers every question
// and submits, or declines to answer.
func questionPrompt(req *controlRequest) *nodev1.Prompt {
	var in struct {
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	json.Unmarshal(req.Input, &in)
	prompt := &nodev1.Prompt{
		Kind:     nodev1.PromptKind_PROMPT_KIND_QUESTION,
		State:    nodev1.PromptState_PROMPT_STATE_PENDING,
		Title:    l10n.T("Claude has a question"),
		ToolItem: req.ToolUseID,
		Options: []*nodev1.PromptOption{
			{Id: optionAllow, Label: l10n.T("Submit answer"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
			{Id: optionDeny, Label: l10n.T("Don't answer"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
		},
	}
	for _, q := range in.Questions {
		question := &nodev1.PromptQuestion{Header: q.Header, Question: q.Question, MultiSelect: q.MultiSelect}
		for _, o := range q.Options {
			question.Choices = append(question.Choices, &nodev1.PromptChoice{Label: o.Label, Description: o.Description})
		}
		prompt.Questions = append(prompt.Questions, question)
	}
	return prompt
}

// withAnswers adds the answers to AskUserQuestion's input, keyed by question
// text with the chosen labels joined, omitting unanswered questions.
func withAnswers(input json.RawMessage, questions []*nodev1.PromptQuestion) (json.RawMessage, error) {
	var fields map[string]any
	if err := json.Unmarshal(input, &fields); err != nil {
		return nil, err
	}
	answers := make(map[string]string, len(questions))
	for _, q := range questions {
		if joined := strings.TrimSpace(strings.Join(q.Answer, ", ")); joined != "" {
			answers[q.Question] = joined
		}
	}
	fields["answers"] = answers
	return json.Marshal(fields)
}

const (
	optionAllow       = "allow"
	optionAllowAlways = "allow-always"
	optionDeny        = "deny"
)

func promptItem(requestID string, p *nodev1.Prompt) *nodev1.Item {
	return &nodev1.Item{Id: "perm-" + requestID, Body: &nodev1.Item_Prompt{Prompt: p}}
}

func hasSuggestions(raw json.RawMessage) bool {
	var list []json.RawMessage
	return json.Unmarshal(raw, &list) == nil && len(list) > 0
}

// sessionAllowLabel describes what Claude's permission_suggestions will allow
// for the remainder of the session so the user sees the command/tool scope.
func sessionAllowLabel(raw json.RawMessage) string {
	var suggestions []struct {
		Type  string `json:"type"`
		Mode  string `json:"mode"`
		Rules []struct {
			ToolName    string `json:"toolName"`
			RuleContent string `json:"ruleContent"`
		} `json:"rules"`
		Directories []string `json:"directories"`
	}
	if json.Unmarshal(raw, &suggestions) != nil || len(suggestions) == 0 {
		return l10n.T("Always allow in this session")
	}
	for _, s := range suggestions {
		switch s.Type {
		case "addRules":
			if len(s.Rules) == 0 {
				continue
			}
			r := s.Rules[0]
			content := strings.TrimSpace(r.RuleContent)
			if r.ToolName == "Bash" && content != "" {
				return l10n.T("Allow similar commands in this session (") + truncateRunes(content, 36) + l10n.T(")")
			}
			if r.ToolName != "" && content != "" {
				return l10n.T("Always allow in this session: ") + r.ToolName + l10n.T(" (") + truncateRunes(content, 32) + l10n.T(")")
			}
			if r.ToolName != "" {
				return l10n.T("Always allow in this session: ") + r.ToolName
			}
		case "setMode":
			if s.Mode == "acceptEdits" {
				return l10n.T("Accept edits automatically in this session")
			}
		case "addDirectories":
			if len(s.Directories) > 0 {
				return l10n.T("Allow access to this directory in this session")
			}
		}
	}
	return l10n.T("Always allow in this session")
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
