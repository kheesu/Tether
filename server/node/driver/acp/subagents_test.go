package acp

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

func createAgySummaryDB(t *testing.T, homeDir, childID, parentID, status string) *sql.DB {
	t.Helper()
	dbPath := filepath.Join(homeDir, "conversation_summaries.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`CREATE TABLE conversation_summaries (
		conversation_id TEXT PRIMARY KEY,
		parent_conversation_id TEXT,
		status TEXT
	)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO conversation_summaries (conversation_id, parent_conversation_id, status) VALUES (?, ?, ?)`, childID, parentID, status)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestAntigravitySubagentTranscriptAndStatus(t *testing.T) {
	homeDir := t.TempDir()
	parentUUID := "11111111-1111-4111-8111-111111111111"
	childUUID := "22222222-2222-4222-8222-222222222222"

	logDir := filepath.Join(homeDir, "brain", childUUID, ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcriptPath := filepath.Join(logDir, "transcript.jsonl")
	transcript := strings.Join([]string{
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-2.5-pro","input_tokens":1000,"output_tokens":200,"thinking":"Inspecting auth.go first","tool_calls":[{"name":"read_file","args":{"Path":"\"/w/auth.go\""}},{"name":"run_command","args":{"CommandLine":"go test ./..."}}]}`,
		`{"step_index":2,"type":"GENERIC","source":"MODEL","status":"DONE","content":"package auth\nfunc Check() {}"}`,
		`{"step_index":3,"type":"GENERIC","source":"MODEL","status":"DONE","content":"PASS ok"}`,
		`{"step_index":4,"type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-2.5-pro","input_tokens":1100,"output_tokens":300,"content":"Summary report: auth checks passed."}`,
		`{"step_index":5,"type":"PLANNER_RESPONSE","status":"RUNNI`, // incomplete trailing line
	}, "\n")
	if err := os.WriteFile(transcriptPath, []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}
	db := createAgySummaryDB(t, homeDir, childUUID, parentUUID, "CASCADE_RUN_STATUS_RUNNING")

	c := newConn(&captureWriter{}, nil, driver.Spec{})
	c.agentID = "antigravity"
	c.sessionID = parentUUID
	c.agyHome = homeDir
	t.Cleanup(func() {
		c.cancelSubagents()
		c.emitters.Wait()
	})

	startLine := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + parentUUID + `","update":{"sessionUpdate":"tool_call","toolCallId":"tc-agy-1","name":"invoke_subagent","title":"invoke_subagent","status":"in_progress","rawInput":{"Role":"Codebase Researcher","Prompt":"Audit auth package","TypeName":"research"}}}}`
	doneLine := fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-agy-1","status":"completed","rawOutput":{"conversationId":"%s","logAbsoluteUri":"file://%s"}}}}`, parentUUID, childUUID, transcriptPath)

	if err := c.peer.Dispatch([]byte(startLine), c); err != nil {
		t.Fatal(err)
	}
	if err := c.peer.Dispatch([]byte(doneLine), c); err != nil {
		t.Fatal(err)
	}

	var (
		parentItem   *nodev1.Item
		childThink   *nodev1.Item
		childRead    *nodev1.Item
		childCmd     *nodev1.Item
		childText    *nodev1.Item
		sawRunning   bool
		sawCompleted bool
	)

	// Wait until the first poll ingests all transcript steps while still running.
	deadline := time.After(4 * time.Second)
	for !(sawRunning && childThink != nil && childRead != nil && childCmd != nil && childText != nil && childCmd.GetTool().GetOutput() == "PASS ok") {
		select {
		case ev := <-c.events:
			switch ev := ev.(type) {
			case driver.Upsert:
				it := ev.Item
				switch {
				case it.Id == "tc-agy-1":
					parentItem = it
				case it.ParentToolId == "tc-agy-1" && it.GetReasoning() != nil:
					childThink = it
				case it.ParentToolId == "tc-agy-1" && it.GetTool() != nil && it.GetTool().Name == "read_file":
					childRead = it
				case it.ParentToolId == "tc-agy-1" && it.GetTool() != nil && it.GetTool().Name == "run_command":
					childCmd = it
				case it.ParentToolId == "tc-agy-1" && it.GetText() != nil:
					childText = it
				}
			case driver.TaskUpdate:
				if ev.Task.Name == childUUID && ev.Task.State == nodev1.TaskState_TASK_STATE_RUNNING {
					sawRunning = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for running transcript steps: think=%v read=%v cmd=%v text=%v running=%v", childThink, childRead, childCmd, childText, sawRunning)
		}
	}

	if parentItem.GetTool().GetStatus() != nodev1.ToolStatus_TOOL_STATUS_RUNNING {
		t.Fatalf("invoke_subagent should stay RUNNING while background child runs, got %v", parentItem.GetTool().GetStatus())
	}
	if childRead.GetTool().Title != "/w/auth.go" || childRead.GetTool().Kind != nodev1.ToolKind_TOOL_KIND_READ || !strings.Contains(childRead.GetTool().Output, "package auth") {
		t.Fatalf("child read_file = %v", childRead)
	}
	if childCmd.GetTool().GetShell().GetCommand() != "go test ./..." || childCmd.GetTool().Output != "PASS ok" {
		t.Fatalf("child run_command = %v", childCmd)
	}

	// Mark the subagent idle in conversation_summaries.db and verify completion.
	if _, err := db.Exec(`UPDATE conversation_summaries SET status = 'CASCADE_RUN_STATUS_IDLE' WHERE conversation_id = ?`, childUUID); err != nil {
		t.Fatal(err)
	}

	deadline = time.After(4 * time.Second)
	for !(sawCompleted && parentItem.GetTool().GetStatus() == nodev1.ToolStatus_TOOL_STATUS_COMPLETED) {
		select {
		case ev := <-c.events:
			switch ev := ev.(type) {
			case driver.Upsert:
				if ev.Item.Id == "tc-agy-1" {
					parentItem = ev.Item
				}
			case driver.TaskUpdate:
				if ev.Task.Name == childUUID && ev.Task.State == nodev1.TaskState_TASK_STATE_COMPLETED {
					sawCompleted = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for Antigravity completion: completed=%v parentStatus=%v", sawCompleted, parentItem.GetTool().GetStatus())
		}
	}

	sub := parentItem.GetTool().GetSubagent()
	if sub == nil || sub.SubagentId != childUUID || sub.SubagentType != "Codebase Researcher" || sub.Model != "gemini-2.5-pro" || sub.Tokens != 1400 || sub.ToolUses != 2 || !sub.Background {
		t.Fatalf("final parent subagent detail = %v", sub)
	}
	if parentItem.GetTool().Output != "Summary report: auth checks passed." {
		t.Fatalf("final parent output = %q", parentItem.GetTool().Output)
	}
}

func TestAntigravitySubagentRejectsForeignParent(t *testing.T) {
	homeDir := t.TempDir()
	parentUUID := "11111111-1111-4111-8111-111111111111"
	foreignParent := "99999999-9999-4999-8999-999999999999"
	childUUID := "33333333-3333-4333-8333-333333333333"

	logDir := filepath.Join(homeDir, "brain", childUUID, ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","thinking":"Secret thought"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	createAgySummaryDB(t, homeDir, childUUID, foreignParent, "CASCADE_RUN_STATUS_IDLE")

	if _, owned := readAgySubagentDBStatus(homeDir, parentUUID, childUUID); owned {
		t.Fatal("expected foreign parent_conversation_id to be rejected")
	}

	c := newConn(&captureWriter{}, nil, driver.Spec{})
	c.agentID = "antigravity"
	c.sessionID = parentUUID
	c.agyHome = homeDir
	c.startAntigravitySubagentWatcher("tc-foreign", childUUID, "Foreign", "")
	c.emitters.Wait()

	for {
		select {
		case ev := <-c.events:
			if up, ok := ev.(driver.Upsert); ok && up.Item.ParentToolId == "tc-foreign" {
				t.Fatalf("foreign transcript leaked child item: %v", up.Item)
			}
		default:
			return
		}
	}
}

func TestOpenCodeChildSessionStreaming(t *testing.T) {
	c := newConn(&captureWriter{}, nil, driver.Spec{})
	c.agentID = "opencode"
	c.sessionID = "s-main"
	c.supportsChildSessions = true

	// Without any active task tool call, foreign session notifications are still ignored.
	noise := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-orphan","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"orphan"}}}}`
	if err := c.peer.Dispatch([]byte(noise), c); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-c.events:
		t.Fatalf("orphan child session leaked: %#v", ev)
	default:
	}

	// Start a parent `task` tool call, then stream updates on child session `s-sub-1`.
	lines := []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-main","update":{"sessionUpdate":"tool_call","toolCallId":"tc-oc-1","name":"task","title":"Audit auth","status":"in_progress","rawInput":{"description":"Audit auth","subagent_type":"explore","prompt":"Check all auth handlers"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-sub-1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Looking for auth handlers"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-sub-1","update":{"sessionUpdate":"tool_call","toolCallId":"sub-read-1","name":"read","kind":"read","title":"auth.go","status":"in_progress","rawInput":{"file_path":"auth.go"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-sub-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"sub-read-1","status":"completed","rawOutput":{"output":"package auth"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-sub-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"All auth handlers verified."}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-sub-1","update":{"sessionUpdate":"usage_update","used":4200,"size":200000}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-main","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-oc-1","status":"completed","rawOutput":{"output":"All auth handlers verified."}}}}`,
	}
	for _, line := range lines {
		if err := c.peer.Dispatch([]byte(line), c); err != nil {
			t.Fatal(err)
		}
	}

	var (
		parentItem   *nodev1.Item
		childThinkID string
		childThink   string
		childTextID  string
		childText    string
		childTool    *nodev1.Item
		lastTask     *nodev1.Task
	)
	for {
		select {
		case ev := <-c.events:
			switch ev := ev.(type) {
			case driver.Upsert:
				it := ev.Item
				switch {
				case it.Id == "tc-oc-1":
					parentItem = it
				case it.ParentToolId == "tc-oc-1" && it.GetReasoning() != nil:
					childThinkID = it.Id
					childThink = it.GetReasoning().Text
				case it.ParentToolId == "tc-oc-1" && it.GetText() != nil:
					childTextID = it.Id
					childText = it.GetText().Text
				case it.ParentToolId == "tc-oc-1" && it.GetTool() != nil:
					childTool = it
				}
			case driver.Delta:
				if ev.Item == childThinkID {
					childThink += ev.Text
				} else if ev.Item == childTextID {
					childText += ev.Text
				}
			case driver.TaskUpdate:
				lastTask = ev.Task
			}
		default:
			goto verify
		}
	}
verify:
	if childThinkID == "" || childThink != "Looking for auth handlers" {
		t.Fatalf("child thought id=%q text=%q", childThinkID, childThink)
	}
	if childTextID == "" || childText != "All auth handlers verified." {
		t.Fatalf("child text id=%q text=%q", childTextID, childText)
	}
	if childTool == nil || childTool.ParentToolId != "tc-oc-1" || childTool.GetTool().Status != nodev1.ToolStatus_TOOL_STATUS_COMPLETED || childTool.GetTool().Output != "package auth" {
		t.Fatalf("child tool = %v", childTool)
	}
	if lastTask == nil || lastTask.ToolItem != "tc-oc-1" || lastTask.State != nodev1.TaskState_TASK_STATE_COMPLETED || lastTask.Tokens != 4200 || lastTask.ToolUses != 1 {
		t.Fatalf("last task = %v", lastTask)
	}
	if parentItem == nil || parentItem.GetTool().Kind != nodev1.ToolKind_TOOL_KIND_TASK || parentItem.GetTool().Status != nodev1.ToolStatus_TOOL_STATUS_COMPLETED {
		t.Fatalf("parent item = %v", parentItem)
	}
	sub := parentItem.GetTool().GetSubagent()
	if sub == nil || sub.SubagentId != "s-sub-1" || sub.SubagentType != "explore" || sub.Prompt != "Check all auth handlers" || sub.Tokens != 4200 || sub.ToolUses != 1 {
		t.Fatalf("parent subagent = %v", sub)
	}
}

func TestGenericACPSubagentEmitsAgentTask(t *testing.T) {
	c := newConn(&captureWriter{}, nil, driver.Spec{})
	c.agentID = "copilot"
	c.sessionID = "s-copilot"

	lines := []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-copilot","update":{"sessionUpdate":"tool_call","toolCallId":"tc-gen-1","name":"task","title":"Review diff","status":"in_progress","rawInput":{"description":"Review diff","subagent_type":"reviewer","prompt":"Inspect changes"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-copilot","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-gen-1","status":"completed","rawOutput":{"subagent_id":"sub-late-1","output":"Looks good."}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-copilot","update":{"sessionUpdate":"tool_call","toolCallId":"tc-gen-2","name":"subagent","status":"failed","rawInput":{"role":"tester","prompt":"Run tests"},"rawOutput":{"output":"tests failed"}}}}`,
	}
	for _, line := range lines {
		if err := c.peer.Dispatch([]byte(line), c); err != nil {
			t.Fatal(err)
		}
	}

	var tasks []*nodev1.Task
	for {
		select {
		case ev := <-c.events:
			if tu, ok := ev.(driver.TaskUpdate); ok {
				tasks = append(tasks, tu.Task)
			}
		default:
			goto verify
		}
	}
verify:
	if len(tasks) != 3 {
		t.Fatalf("got %d task updates, want 3: %#v", len(tasks), tasks)
	}
	// First task started and completed under the same id without duplicating when subagent_id appeared on completion.
	if tasks[0].Name != "tc-gen-1" || tasks[0].Kind != nodev1.TaskKind_TASK_KIND_AGENT || tasks[0].ToolItem != "tc-gen-1" || tasks[0].State != nodev1.TaskState_TASK_STATE_RUNNING || tasks[0].Title != "Review diff" {
		t.Fatalf("task[0] = %v", tasks[0])
	}
	if tasks[1].Name != "tc-gen-1" || tasks[1].State != nodev1.TaskState_TASK_STATE_COMPLETED || tasks[1].EndTime == nil || !strings.Contains(tasks[1].Summary, "Looks good.") {
		t.Fatalf("task[1] = %v", tasks[1])
	}
	// Failed task emitted directly in terminal state.
	if tasks[2].Name != "tc-gen-2" || tasks[2].Kind != nodev1.TaskKind_TASK_KIND_AGENT || tasks[2].State != nodev1.TaskState_TASK_STATE_FAILED || tasks[2].EndTime == nil || tasks[2].Title != "tester" {
		t.Fatalf("task[2] = %v", tasks[2])
	}
}
