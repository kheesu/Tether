package acp

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	_ "modernc.org/sqlite"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	agySubagentPollInterval = 500 * time.Millisecond
	agyMaxTranscriptBytes   = 8 << 20
	agyMaxStepOutputBytes   = 16 << 10
)

var uuidRe = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

func compactToolName(name string) string {
	r := strings.NewReplacer("_", "", "-", "", " ", "")
	return strings.ToLower(r.Replace(strings.TrimSpace(name)))
}

func isSubagentToolName(agentID, name string) bool {
	switch compactToolName(name) {
	case "invokesubagent", "task", "agent", "subagent", "dispatchagent":
		return true
	case "sendmessage":
		return agentID == "antigravity"
	}
	return false
}

func supportsOpenCodeChildSessions(meta json.RawMessage) bool {
	if len(meta) == 0 {
		return false
	}
	var m map[string]any
	if json.Unmarshal(meta, &m) != nil {
		return false
	}
	v, _ := m["opencode/child-session-updates"].(bool)
	return v
}

// applySubagentMeta classifies native ACP subagent tool calls (Antigravity
// invoke_subagent, OpenCode task, etc.) as TOOL_KIND_TASK, fills SubagentDetail,
// registers child-session routing, and starts Antigravity transcript tracking.
func (c *conn) applySubagentMeta(it *nodev1.Item, call *nodev1.ToolCall, u *toolCallUpdate) {
	if !isSubagentToolName(c.agentID, call.Name) && call.Kind != nodev1.ToolKind_TOOL_KIND_TASK {
		return
	}
	call.Kind = nodev1.ToolKind_TOOL_KIND_TASK
	sub := ensureACPSubagent(call)

	inRaw := u.RawInput
	if len(inRaw) == 0 || bytes.Equal(bytes.TrimSpace(inRaw), []byte("null")) {
		inRaw = u.Args
	}
	if len(inRaw) > 0 && !bytes.Equal(bytes.TrimSpace(inRaw), []byte("null")) {
		var in map[string]any
		if json.Unmarshal(inRaw, &in) == nil {
			role := stringField(in, "Role", "role", "subagent_type", "agent_type", "TypeName", "type_name", "agent")
			desc := stringField(in, "Description", "description", "title")
			prompt := stringField(in, "Prompt", "prompt", "Message", "message", "task")
			model := stringField(in, "Model", "model")
			childID := stringField(in, "subagent_id", "subagentId", "agent_id", "agentId", "session_id", "sessionId", "Recipient", "recipient")
			if role != "" {
				sub.SubagentType = role
			}
			if model != "" && model != "inherit" {
				sub.Model = model
			}
			if prompt != "" {
				sub.Prompt = prompt
			}
			if childID != "" && sub.SubagentId == "" {
				sub.SubagentId = childID
			}
			if bg, ok := in["run_in_background"].(bool); ok {
				sub.Background = bg
			}
			if call.Title == "" || compactToolName(call.Title) == compactToolName(call.Name) {
				first, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
				call.Title = cmp.Or(desc, role, first, call.Name)
			}
		}
	}

	var logURI string
	if len(u.RawOutput) > 0 && !bytes.Equal(bytes.TrimSpace(u.RawOutput), []byte("null")) {
		var out map[string]any
		if json.Unmarshal(u.RawOutput, &out) == nil {
			if id := stringField(out, "conversationId", "conversation_id", "subagent_id", "subagentId", "agent_id", "agentId", "session_id", "sessionId", "childSessionId", "cascade_id"); id != "" {
				sub.SubagentId = id
			}
			if meta, ok := out["metadata"].(map[string]any); ok {
				if id := stringField(meta, "sessionId", "session_id", "childSessionId", "subagent_id", "conversationId"); id != "" {
					sub.SubagentId = id
				}
			}
			logURI = stringField(out, "logAbsoluteUri", "log_absolute_uri")
		}
	}
	if len(u.Meta) > 0 {
		var meta map[string]any
		if json.Unmarshal(u.Meta, &meta) == nil {
			if id := stringField(meta, "opencode/child-session", "childSessionId", "sessionId", "subagentId"); id != "" {
				sub.SubagentId = id
			}
		}
	}
	if sub.SubagentId == "" && c.agentID == "antigravity" && call.Output != "" {
		if m := uuidRe.FindString(call.Output); m != "" {
			sub.SubagentId = m
		}
	}
	if compactToolName(call.Name) == "invokesubagent" {
		sub.Background = true
	}

	// Track active OpenCode/ACP task tool call so child-session updates bind cleanly.
	if call.Status == nodev1.ToolStatus_TOOL_STATUS_RUNNING {
		c.mu.Lock()
		c.activeTaskToolID = u.ToolCallID
		if sub.SubagentId != "" {
			c.childSessionTool[sub.SubagentId] = u.ToolCallID
		}
		supportsChild := c.supportsChildSessions
		var genericTaskID string
		if c.agentID != "antigravity" && (!supportsChild || sub.SubagentId != "") {
			genericTaskID = c.taskIDForToolLocked(u.ToolCallID, sub.SubagentId)
		}
		c.mu.Unlock()
		if genericTaskID != "" {
			c.upsertACPSubagentTask(genericTaskID, u.ToolCallID, cmp.Or(call.Title, sub.SubagentType, l10n.T("Subagent")), nodev1.TaskState_TASK_STATE_RUNNING, sub.Progress, sub.Tokens, sub.ToolUses, sub.Background)
		}
	} else {
		c.finishChildSessionTask(u.ToolCallID, sub.SubagentId, call.Status)
	}

	// Preserve any live fields already populated by a watcher goroutine, then
	// snapshot the parent tool item BEFORE starting the watcher so its first poll sees it.
	c.mu.Lock()
	if prev, ok := c.subagentParentTools[u.ToolCallID]; ok {
		if psub := prev.GetTool().GetSubagent(); psub != nil {
			if sub.Model == "" {
				sub.Model = psub.Model
			}
			if psub.Tokens > sub.Tokens {
				sub.Tokens = psub.Tokens
			}
			if psub.ToolUses > sub.ToolUses {
				sub.ToolUses = psub.ToolUses
			}
			if sub.Progress == "" {
				sub.Progress = psub.Progress
			}
		}
	}
	isAgySpawn := c.agentID == "antigravity" && isValidUUID(sub.SubagentId) && compactToolName(call.Name) == "invokesubagent"
	if isAgySpawn && call.Status == nodev1.ToolStatus_TOOL_STATUS_COMPLETED {
		// invoke_subagent completes as soon as the background subagent is spawned;
		// keep the card running unless the watcher already observed completion.
		if t, ok := c.subagentTasks[sub.SubagentId]; !ok || t.State == nodev1.TaskState_TASK_STATE_RUNNING {
			call.Status = nodev1.ToolStatus_TOOL_STATUS_RUNNING
		}
	}
	c.subagentParentTools[u.ToolCallID] = proto.Clone(it).(*nodev1.Item)
	c.mu.Unlock()

	// Start Antigravity local transcript + status watcher once we know the child UUID.
	if isAgySpawn {
		c.startAntigravitySubagentWatcher(u.ToolCallID, sub.SubagentId, cmp.Or(call.Title, sub.SubagentType, l10n.T("Subagent")), logURI)
	}
}

func ensureACPSubagent(call *nodev1.ToolCall) *nodev1.SubagentDetail {
	if sub := call.GetSubagent(); sub != nil {
		return sub
	}
	sub := &nodev1.SubagentDetail{}
	call.Detail = &nodev1.ToolCall_Subagent{Subagent: sub}
	return sub
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func isValidUUID(s string) bool {
	return len(s) == 36 && uuidRe.FindString(s) == s
}

// --- OpenCode / ACP child-session streaming ---

func (c *conn) resolveChildSessionParent(childSessionID string, rawUpdate json.RawMessage) string {
	c.mu.Lock()
	if tid, ok := c.childSessionTool[childSessionID]; ok {
		c.mu.Unlock()
		return tid
	}
	supported := c.supportsChildSessions
	activeTask := c.activeTaskToolID
	c.mu.Unlock()

	// Check explicit _meta hints on the update itself.
	var env struct {
		Meta map[string]any `json:"_meta"`
	}
	if json.Unmarshal(rawUpdate, &env) == nil && env.Meta != nil {
		if ptid := stringField(env.Meta, "parentToolCallId", "codebuddy.ai/parentToolCallId", "opencode/parent-tool-call-id"); ptid != "" {
			c.mu.Lock()
			c.childSessionTool[childSessionID] = ptid
			c.mu.Unlock()
			return ptid
		}
		if _, hasChildMeta := env.Meta["opencode/child-session"]; hasChildMeta {
			supported = true
		}
	}
	if !supported || activeTask == "" {
		return ""
	}
	c.mu.Lock()
	c.childSessionTool[childSessionID] = activeTask
	c.mu.Unlock()
	c.bindChildSessionToTool(activeTask, childSessionID)
	return activeTask
}

func (c *conn) bindChildSessionToTool(toolCallID, childSessionID string) {
	pit, ok := c.tools[toolCallID]
	if !ok {
		return
	}
	pcall := pit.GetTool()
	if pcall == nil || pcall.Kind != nodev1.ToolKind_TOOL_KIND_TASK {
		return
	}
	sub := ensureACPSubagent(pcall)
	if sub.SubagentId == "" {
		sub.SubagentId = childSessionID
		c.emitItem(pit)
	}
	c.upsertACPSubagentTask(childSessionID, toolCallID, cmp.Or(pcall.Title, sub.SubagentType, l10n.T("Subagent")), nodev1.TaskState_TASK_STATE_RUNNING, sub.Progress, sub.Tokens, sub.ToolUses, sub.Background)
}

func (c *conn) handleChildSessionUpdate(childSessionID, parentToolID string, rawUpdate json.RawMessage) {
	var kind updateKind
	if err := json.Unmarshal(rawUpdate, &kind); err != nil {
		return
	}
	switch kind.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk":
		var chunk contentChunk
		if err := json.Unmarshal(rawUpdate, &chunk); err != nil {
			return
		}
		if chunk.Content.Type == "text" && chunk.Content.Text != "" {
			streamKind := strings.TrimSuffix(strings.TrimPrefix(kind.SessionUpdate, "agent_"), "_chunk")
			c.appendChildStream(childSessionID, parentToolID, streamKind, chunk.MessageID, chunk.Content.Text)
		}
	case "tool_call", "tool_call_update":
		var u toolCallUpdate
		if err := json.Unmarshal(rawUpdate, &u); err != nil {
			return
		}
		c.endChildStream(childSessionID, parentToolID)
		childItemID := "sub-" + childSessionID + "-" + u.ToolCallID
		it, existed := c.tools[childItemID]
		if !existed {
			it = &nodev1.Item{
				Id:           childItemID,
				ParentToolId: parentToolID,
				Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
					Kind:   nodev1.ToolKind_TOOL_KIND_OTHER,
					Status: nodev1.ToolStatus_TOOL_STATUS_RUNNING,
				}},
			}
			c.tools[childItemID] = it
		}
		origID := u.ToolCallID
		u.ToolCallID = childItemID
		call := c.updateTool(&u)
		u.ToolCallID = origID
		it.ParentToolId = parentToolID
		c.emitItem(it)

		if pit, ok := c.tools[parentToolID]; ok {
			if pcall := pit.GetTool(); pcall != nil {
				sub := ensureACPSubagent(pcall)
				if !existed {
					sub.ToolUses++
				}
				if label := cmp.Or(call.Title, call.Name); label != "" {
					sub.Progress = label
				}
				c.emitItem(pit)
				c.upsertACPSubagentTask(childSessionID, parentToolID, cmp.Or(pcall.Title, sub.SubagentType, l10n.T("Subagent")), nodev1.TaskState_TASK_STATE_RUNNING, sub.Progress, sub.Tokens, sub.ToolUses, sub.Background)
			}
		}
	case "usage_update":
		var u usageUpdate
		if err := json.Unmarshal(rawUpdate, &u); err != nil || u.Used <= 0 {
			return
		}
		if pit, ok := c.tools[parentToolID]; ok {
			if pcall := pit.GetTool(); pcall != nil {
				sub := ensureACPSubagent(pcall)
				if u.Used > sub.Tokens {
					sub.Tokens = u.Used
					c.emitItem(pit)
					c.upsertACPSubagentTask(childSessionID, parentToolID, cmp.Or(pcall.Title, sub.SubagentType, l10n.T("Subagent")), nodev1.TaskState_TASK_STATE_RUNNING, sub.Progress, sub.Tokens, sub.ToolUses, sub.Background)
				}
			}
		}
	}
}

func (c *conn) appendChildStream(childSessionID, parentToolID, kind, messageID, text string) {
	var events []driver.Event
	c.mu.Lock()
	s := c.childStreams[childSessionID]
	if s == nil || s.kind != kind || (messageID != "" && messageID != s.messageID) {
		if s != nil {
			fin := streamItem(s, false)
			fin.ParentToolId = parentToolID
			events = append(events, driver.Upsert{Item: fin})
		}
		s = &stream{id: c.newItemID("sub-" + childSessionID), kind: kind, messageID: messageID}
		c.childStreams[childSessionID] = s
		start := streamItem(s, true)
		start.ParentToolId = parentToolID
		events = append(events, driver.Upsert{Item: start})
	}
	s.text.WriteString(text)
	c.mu.Unlock()
	for _, ev := range append(events, driver.Delta{Item: s.id, Text: text}) {
		c.emit(ev)
	}
}

func (c *conn) endChildStream(childSessionID, parentToolID string) {
	c.mu.Lock()
	s := c.childStreams[childSessionID]
	delete(c.childStreams, childSessionID)
	var final *nodev1.Item
	if s != nil {
		final = streamItem(s, false)
		final.ParentToolId = parentToolID
	}
	c.mu.Unlock()
	if final != nil {
		c.emit(driver.Upsert{Item: final})
	}
}

func (c *conn) taskIDForToolLocked(toolCallID, preferred string) string {
	for id, t := range c.subagentTasks {
		if t.ToolItem == toolCallID {
			return id
		}
	}
	return cmp.Or(preferred, toolCallID)
}

func (c *conn) finishChildSessionTask(toolCallID, childSessionID string, status nodev1.ToolStatus) {
	c.mu.Lock()
	if c.activeTaskToolID == toolCallID {
		c.activeTaskToolID = ""
	}
	if childSessionID == "" {
		for cid, tid := range c.childSessionTool {
			if tid == toolCallID {
				childSessionID = cid
				break
			}
		}
	}
	taskID := c.taskIDForToolLocked(toolCallID, childSessionID)
	c.mu.Unlock()
	if childSessionID != "" {
		c.endChildStream(childSessionID, toolCallID)
	}
	if c.agentID == "antigravity" {
		// Antigravity invoke_subagent completes as soon as it spawns a background subagent;
		// the transcript/DB watcher owns the task's terminal state.
		return
	}
	state := nodev1.TaskState_TASK_STATE_COMPLETED
	switch status {
	case nodev1.ToolStatus_TOOL_STATUS_FAILED:
		state = nodev1.TaskState_TASK_STATE_FAILED
	case nodev1.ToolStatus_TOOL_STATUS_CANCELED:
		state = nodev1.TaskState_TASK_STATE_STOPPED
	}
	if pit, ok := c.tools[toolCallID]; ok {
		if pcall := pit.GetTool(); pcall != nil {
			sub := pcall.GetSubagent()
			var tokens int64
			var toolUses int32
			var bg bool
			var role string
			summary := pcall.Output
			if sub != nil {
				tokens, toolUses, bg, role = sub.Tokens, sub.ToolUses, sub.Background, sub.SubagentType
				if summary == "" {
					summary = sub.Progress
				}
			}
			c.upsertACPSubagentTask(taskID, toolCallID, cmp.Or(pcall.Title, role, l10n.T("Subagent")), state, summary, tokens, toolUses, bg)
		}
	}
}

func (c *conn) upsertACPSubagentTask(taskID, toolItem, title string, state nodev1.TaskState, summary string, tokens int64, toolUses int32, background bool) {
	c.mu.Lock()
	t, ok := c.subagentTasks[taskID]
	if !ok {
		t = &nodev1.Task{
			Name:       taskID,
			Kind:       nodev1.TaskKind_TASK_KIND_AGENT,
			Title:      title,
			ToolItem:   toolItem,
			Background: background,
			State:      nodev1.TaskState_TASK_STATE_RUNNING,
			CreateTime: timestamppb.Now(),
		}
		c.subagentTasks[taskID] = t
	}
	if title != "" {
		t.Title = title
	}
	if summary != "" {
		t.Summary = summary
	}
	if tokens > t.Tokens {
		t.Tokens = tokens
	}
	if toolUses > t.ToolUses {
		t.ToolUses = toolUses
	}
	if state != nodev1.TaskState_TASK_STATE_UNSPECIFIED && (t.State == nodev1.TaskState_TASK_STATE_RUNNING || state == nodev1.TaskState_TASK_STATE_RUNNING) {
		t.State = state
		if state != nodev1.TaskState_TASK_STATE_RUNNING && t.EndTime == nil {
			t.EndTime = timestamppb.Now()
		}
	}
	snap := proto.Clone(t).(*nodev1.Task)
	c.mu.Unlock()
	c.emit(driver.TaskUpdate{Task: snap})
}

// --- Antigravity local transcript & status watcher ---

type agyTranscriptStep struct {
	StepIndex       int           `json:"step_index"`
	Source          string        `json:"source"`
	Type            string        `json:"type"`
	Status          string        `json:"status"`
	Model           string        `json:"model"`
	InputTokens     int64         `json:"input_tokens"`
	OutputTokens    int64         `json:"output_tokens"`
	CacheReadTokens int64         `json:"cache_read_tokens"`
	Thinking        string        `json:"thinking"`
	Content         string        `json:"content"`
	ToolCalls       []agyToolCall `json:"tool_calls"`
}

type agyToolCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type agyWatchState struct {
	emittedSteps map[int]string // step_index -> last emitted status
	pendingTools []*nodev1.Item // child tool items awaiting matching GENERIC step
	lastModTime  time.Time
	lastSize     int64
	lastTokens   int64
	toolUses     int32
	lastModel    string
	lastProgress string
	lastText     string
	lastStatus   string
}

func (c *conn) antigravityHomeDir() string {
	if c.agyHome != "" {
		return c.agyHome
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

func (c *conn) startAntigravitySubagentWatcher(toolCallID, childID, title, logURI string) {
	c.mu.Lock()
	if c.watchedAgySubagents[childID] {
		c.mu.Unlock()
		return
	}
	c.watchedAgySubagents[childID] = true
	parentSessionID := c.sessionID
	c.mu.Unlock()

	c.upsertACPSubagentTask(childID, toolCallID, title, nodev1.TaskState_TASK_STATE_RUNNING, "", 0, 0, true)

	homeDir := c.antigravityHomeDir()
	transcriptPath := resolveAgyTranscriptPath(homeDir, childID, logURI)
	if transcriptPath == "" {
		return
	}

	c.goEmit(func() {
		state := &agyWatchState{emittedSteps: make(map[int]string)}
		poll := func() bool {
			status, owned := readAgySubagentDBStatus(homeDir, parentSessionID, childID)
			if !owned {
				return true
			}
			c.pollAntigravityTranscript(toolCallID, childID, title, transcriptPath, state)
			if status == "completed" || status == "failed" {
				// Final pass after terminal DB state to capture the last line written.
				c.pollAntigravityTranscript(toolCallID, childID, title, transcriptPath, state)
				finalState := nodev1.TaskState_TASK_STATE_COMPLETED
				if status == "failed" || state.lastStatus == "ERROR" {
					finalState = nodev1.TaskState_TASK_STATE_FAILED
				}
				c.finalizeAntigravitySubagent(toolCallID, childID, title, finalState, state)
				return true
			}
			return false
		}
		if poll() {
			return
		}
		ticker := time.NewTicker(agySubagentPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-c.subagentCtx.Done():
				return
			case <-ticker.C:
				if poll() {
					return
				}
			}
		}
	})
}

func resolveAgyTranscriptPath(homeDir, childID, logURI string) string {
	if !isValidUUID(childID) || homeDir == "" {
		return ""
	}
	expected := filepath.Join(homeDir, "brain", childID, ".system_generated", "logs", "transcript.jsonl")
	if logURI != "" {
		candidate := logURI
		if strings.HasPrefix(logURI, "file://") {
			if u, err := url.Parse(logURI); err == nil && u.Path != "" {
				candidate = u.Path
			}
		}
		cleanCand := filepath.Clean(candidate)
		allowedRoot := filepath.Clean(filepath.Join(homeDir, "brain", childID)) + string(filepath.Separator)
		if strings.HasPrefix(cleanCand, allowedRoot) {
			return cleanCand
		}
	}
	return expected
}

func (c *conn) pollAntigravityTranscript(toolCallID, childID, title, path string, st *agyWatchState) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if info.Size() == st.lastSize && info.ModTime().Equal(st.lastModTime) {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, agyMaxTranscriptBytes))
	f.Close()
	if err != nil {
		return
	}
	st.lastSize = info.Size()
	st.lastModTime = info.ModTime()

	steps := parseAgyTranscriptSteps(data)
	changedSummary := false
	for _, step := range steps {
		st.lastStatus = step.Status
		if prevStatus, seen := st.emittedSteps[step.StepIndex]; seen && prevStatus == step.Status {
			continue
		}
		if step.Model != "" {
			st.lastModel = step.Model
		}
		if tok := step.InputTokens + step.CacheReadTokens + step.OutputTokens; tok > st.lastTokens {
			st.lastTokens = tok
			changedSummary = true
		}
		switch step.Type {
		case "PLANNER_RESPONSE":
			isDone := step.Status == "DONE" || step.Status == "ERROR"
			if t := strings.TrimSpace(step.Thinking); t != "" {
				thinkItem := &nodev1.Item{
					Id:           fmt.Sprintf("agy-sub-%s-%d-think", childID, step.StepIndex),
					ParentToolId: toolCallID,
					Body: &nodev1.Item_Reasoning{Reasoning: &nodev1.Reasoning{
						Text:      t,
						Streaming: !isDone,
					}},
				}
				c.emitItem(thinkItem)
				if first := firstNonEmptyLine(t); first != "" {
					st.lastProgress = first
					changedSummary = true
				}
			}
			if _, alreadySeen := st.emittedSteps[step.StepIndex]; !alreadySeen {
				for j, tc := range step.ToolCalls {
					toolIt := agyChildToolItem(fmt.Sprintf("agy-sub-%s-%d-tool-%d", childID, step.StepIndex, j), toolCallID, tc)
					st.pendingTools = append(st.pendingTools, toolIt)
					st.toolUses++
					c.emitItem(toolIt)
					if lbl := cmp.Or(toolIt.GetTool().GetTitle(), tc.Name); lbl != "" {
						st.lastProgress = tc.Name + ": " + truncateAgyRunes(lbl, 80)
					}
					changedSummary = true
				}
			}
			if txt := strings.TrimSpace(step.Content); txt != "" {
				textIt := &nodev1.Item{
					Id:           fmt.Sprintf("agy-sub-%s-%d-text", childID, step.StepIndex),
					ParentToolId: toolCallID,
					Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{
						Text:      txt,
						Streaming: !isDone,
					}},
				}
				c.emitItem(textIt)
				st.lastText = txt
				changedSummary = true
			}
		case "GENERIC":
			if step.Source == "MODEL" && len(st.pendingTools) > 0 {
				toolIt := st.pendingTools[0]
				st.pendingTools = st.pendingTools[1:]
				call := toolIt.GetTool()
				if step.Status == "ERROR" {
					call.Status = nodev1.ToolStatus_TOOL_STATUS_FAILED
				} else {
					call.Status = nodev1.ToolStatus_TOOL_STATUS_COMPLETED
				}
				out := step.Content
				if len(out) > agyMaxStepOutputBytes {
					n := agyMaxStepOutputBytes
					for !utf8.RuneStart(out[n]) {
						n--
					}
					out = out[:n] + l10n.T("\n… (output truncated)")
				}
				call.Output = out
				c.emitItem(toolIt)
			}
		}
		st.emittedSteps[step.StepIndex] = step.Status
	}

	if changedSummary {
		c.syncAgyParentTool(toolCallID, childID, st, nodev1.ToolStatus_TOOL_STATUS_UNSPECIFIED)
		c.upsertACPSubagentTask(childID, toolCallID, title, nodev1.TaskState_TASK_STATE_RUNNING, st.lastProgress, st.lastTokens, st.toolUses, true)
	}
}

func (c *conn) finalizeAntigravitySubagent(toolCallID, childID, title string, finalState nodev1.TaskState, st *agyWatchState) {
	// Settle any pending child tool calls that had no matching GENERIC step.
	for _, toolIt := range st.pendingTools {
		if call := toolIt.GetTool(); call != nil && call.Status == nodev1.ToolStatus_TOOL_STATUS_RUNNING {
			if finalState == nodev1.TaskState_TASK_STATE_FAILED {
				call.Status = nodev1.ToolStatus_TOOL_STATUS_FAILED
			} else {
				call.Status = nodev1.ToolStatus_TOOL_STATUS_COMPLETED
			}
			c.emitItem(toolIt)
		}
	}
	st.pendingTools = nil

	toolStatus := nodev1.ToolStatus_TOOL_STATUS_COMPLETED
	if finalState == nodev1.TaskState_TASK_STATE_FAILED {
		toolStatus = nodev1.ToolStatus_TOOL_STATUS_FAILED
	}
	c.syncAgyParentTool(toolCallID, childID, st, toolStatus)
	summary := firstNonEmptyLine(st.lastText)
	if summary == "" {
		summary = st.lastProgress
	}
	c.upsertACPSubagentTask(childID, toolCallID, title, finalState, summary, st.lastTokens, st.toolUses, true)
}

func (c *conn) syncAgyParentTool(toolCallID, childID string, st *agyWatchState, finalStatus nodev1.ToolStatus) {
	c.mu.Lock()
	pit, ok := c.subagentParentTools[toolCallID]
	if !ok {
		c.mu.Unlock()
		return
	}
	cp := proto.Clone(pit).(*nodev1.Item)
	c.mu.Unlock()

	call := cp.GetTool()
	if call == nil {
		return
	}
	sub := ensureACPSubagent(call)
	sub.SubagentId = childID
	if st.lastModel != "" {
		sub.Model = st.lastModel
	}
	if st.lastTokens > sub.Tokens {
		sub.Tokens = st.lastTokens
	}
	if st.toolUses > sub.ToolUses {
		sub.ToolUses = st.toolUses
	}
	if st.lastProgress != "" {
		sub.Progress = st.lastProgress
	}
	if finalStatus != nodev1.ToolStatus_TOOL_STATUS_UNSPECIFIED {
		call.Status = finalStatus
		if st.lastText != "" {
			call.Output = st.lastText
		}
	}
	c.mu.Lock()
	c.subagentParentTools[toolCallID] = cp
	c.mu.Unlock()
	c.emitItem(cp)
}

func parseAgyTranscriptSteps(data []byte) []agyTranscriptStep {
	lines := bytes.Split(data, []byte("\n"))
	var steps []agyTranscriptStep
	for i, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var step agyTranscriptStep
		if err := json.Unmarshal(trimmed, &step); err != nil {
			// Ignore incomplete trailing line while agy is actively writing.
			if i == len(lines)-1 {
				break
			}
			continue
		}
		steps = append(steps, step)
	}
	return steps
}

func agyChildToolItem(id, parentToolID string, tc agyToolCall) *nodev1.Item {
	call := &nodev1.ToolCall{
		Name:   tc.Name,
		Kind:   agyChildToolKind(tc.Name),
		Title:  tc.Name,
		Status: nodev1.ToolStatus_TOOL_STATUS_RUNNING,
	}
	var rawArgs map[string]any
	if len(tc.Args) > 0 && json.Unmarshal(tc.Args, &rawArgs) == nil {
		// Antigravity sometimes double-encodes string arg values inside transcript.jsonl.
		clean := make(map[string]any, len(rawArgs))
		for k, v := range rawArgs {
			if s, ok := v.(string); ok {
				var unq string
				if len(s) >= 2 && s[0] == '"' && json.Unmarshal([]byte(s), &unq) == nil {
					clean[k] = unq
					continue
				}
			}
			clean[k] = v
		}
		if b, err := json.Marshal(clean); err == nil {
			call.Input = structOf(b)
		}
		switch call.Kind {
		case nodev1.ToolKind_TOOL_KIND_SHELL:
			cmd := stringField(clean, "CommandLine", "command", "command_line")
			summary := stringField(clean, "toolSummary", "tool_summary", "description")
			call.Title = cmp.Or(summary, cmd, tc.Name)
			if cmd != "" {
				call.Detail = &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: cmd}}
			}
		case nodev1.ToolKind_TOOL_KIND_READ, nodev1.ToolKind_TOOL_KIND_EDIT:
			call.Title = cmp.Or(stringField(clean, "Path", "TargetFile", "file_path", "path"), tc.Name)
		case nodev1.ToolKind_TOOL_KIND_SEARCH:
			call.Title = cmp.Or(stringField(clean, "Query", "Pattern", "query", "pattern", "SearchPath"), tc.Name)
		case nodev1.ToolKind_TOOL_KIND_FETCH:
			call.Title = cmp.Or(stringField(clean, "query", "Url", "url"), tc.Name)
		default:
			call.Title = cmp.Or(stringField(clean, "toolSummary", "Role", "Description", "Path"), tc.Name)
		}
	}
	return &nodev1.Item{
		Id:           id,
		ParentToolId: parentToolID,
		Body:         &nodev1.Item_Tool{Tool: call},
	}
}

func agyChildToolKind(name string) nodev1.ToolKind {
	switch compactToolName(name) {
	case "runcommand", "bash", "execute":
		return nodev1.ToolKind_TOOL_KIND_SHELL
	case "readfile", "viewfile", "viewfileoutline", "viewcodeitem":
		return nodev1.ToolKind_TOOL_KIND_READ
	case "writefile", "editfile", "writetofile", "replacefilecontent", "multireplacefilecontent":
		return nodev1.ToolKind_TOOL_KIND_EDIT
	case "grepsearch", "findbyname", "listdir", "grep", "glob":
		return nodev1.ToolKind_TOOL_KIND_SEARCH
	case "searchweb", "readurlcontent", "webfetch", "websearch":
		return nodev1.ToolKind_TOOL_KIND_FETCH
	case "invokesubagent":
		return nodev1.ToolKind_TOOL_KIND_TASK
	default:
		return nodev1.ToolKind_TOOL_KIND_OTHER
	}
}

func readAgySubagentDBStatus(homeDir, parentSessionID, childID string) (status string, owned bool) {
	if homeDir == "" {
		return "", true
	}
	dbPath := filepath.Join(homeDir, "conversation_summaries.db")
	if _, err := os.Stat(dbPath); err != nil {
		return "", true
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro&_busy_timeout=500")
	if err != nil {
		return "", true
	}
	defer db.Close()
	var rowStatus sql.NullString
	var rowParent sql.NullString
	err = db.QueryRow(`SELECT status, parent_conversation_id FROM conversation_summaries WHERE conversation_id = ?`, childID).Scan(&rowStatus, &rowParent)
	if err != nil {
		return "", true
	}
	if parentSessionID != "" && rowParent.Valid && rowParent.String != "" && rowParent.String != parentSessionID {
		return "", false
	}
	switch rowStatus.String {
	case "CASCADE_RUN_STATUS_RUNNING":
		return "running", true
	case "CASCADE_RUN_STATUS_IDLE":
		return "completed", true
	case "CASCADE_RUN_STATUS_FAILED", "CASCADE_RUN_STATUS_ERROR":
		return "failed", true
	default:
		return "", true
	}
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		t = strings.TrimLeft(t, "#-*>` ")
		if t != "" {
			return truncateAgyRunes(t, 120)
		}
	}
	return ""
}

func truncateAgyRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
