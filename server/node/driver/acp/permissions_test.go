package acp

import (
	"encoding/json"
	"strings"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

func TestAgyTwoTierAllowAndSessionAutoApprove(t *testing.T) {
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{})
	c.agentID = "antigravity"
	c.sessionID = "s-agy"

	// 1. Real agy 1.5.x permission payload: only allow_once + reject_once.
	req1 := `{"jsonrpc":"2.0","id":"1","method":"session/request_permission","params":{"sessionId":"s-agy","toolCall":{"toolCallId":"c1","name":"run_command","kind":"execute","title":"git status","rawInput":{"CommandLine":"git status"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req1), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert
	it1 := (<-c.events).(driver.Upsert).Item
	p1 := it1.GetPrompt()
	if len(p1.Options) != 3 {
		t.Fatalf("got %d options %v, want 3 (allow once, allow session class, deny)", len(p1.Options), p1.Options)
	}
	if p1.Options[0].Id != "allow" || p1.Options[0].Label != "仅允许本次" || p1.Options[0].Kind != nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE {
		t.Fatalf("option 0 = %v", p1.Options[0])
	}
	if !strings.HasPrefix(p1.Options[1].Id, sessionAllowPrefix) || p1.Options[1].Kind != nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ALWAYS || !strings.Contains(p1.Options[1].Label, "git status") {
		t.Fatalf("option 1 = %v", p1.Options[1])
	}
	if p1.Options[2].Id != "deny" || p1.Options[2].Label != "拒绝" || p1.Options[2].Kind != nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY {
		t.Fatalf("option 2 = %v", p1.Options[2])
	}

	// Answering with allow_once approves once without remembering the class.
	if err := c.Answer(it1, "allow", ""); err != nil {
		t.Fatal(err)
	}
	if len(w.lines) != 1 || w.lines[0]["result"].(map[string]any)["outcome"].(map[string]any)["optionId"] != "allow" {
		t.Fatalf("reply 1 = %v", w.lines)
	}

	// 2. Next `git status -s` still prompts because only allow_once was picked.
	req2 := `{"jsonrpc":"2.0","id":"2","method":"session/request_permission","params":{"sessionId":"s-agy","toolCall":{"toolCallId":"c2","name":"run_command","kind":"execute","title":"git status -s","rawInput":{"CommandLine":"git status -s"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req2), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert
	it2 := (<-c.events).(driver.Upsert).Item
	// Choose the session-class allow option.
	if err := c.Answer(it2, it2.GetPrompt().Options[1].Id, ""); err != nil {
		t.Fatal(err)
	}
	if len(w.lines) != 2 || w.lines[1]["result"].(map[string]any)["outcome"].(map[string]any)["optionId"] != "allow" {
		t.Fatalf("reply 2 = %v", w.lines)
	}

	// 3. Subsequent `git status --short` auto-approves immediately without emitting a prompt!
	req3 := `{"jsonrpc":"2.0","id":"3","method":"session/request_permission","params":{"sessionId":"s-agy","toolCall":{"toolCallId":"c3","name":"run_command","kind":"execute","title":"git status --short","rawInput":{"CommandLine":"git status --short"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req3), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert only
	select {
	case ev := <-c.events:
		t.Fatalf("expected auto-approve with no prompt, got %#v", ev)
	default:
	}
	if len(w.lines) != 3 || w.lines[2]["id"] != "3" || w.lines[2]["result"].(map[string]any)["outcome"].(map[string]any)["optionId"] != "allow" {
		t.Fatalf("auto-approve reply 3 = %v", w.lines)
	}

	// 4. Same command with BypassSandbox=true MUST still prompt (separate sandbox tier).
	req4 := `{"jsonrpc":"2.0","id":"4","method":"session/request_permission","params":{"sessionId":"s-agy","toolCall":{"toolCallId":"c4","name":"run_command","kind":"execute","title":"git status","rawInput":{"CommandLine":"git status","BypassSandbox":true}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req4), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert
	it4 := (<-c.events).(driver.Upsert).Item
	if p4 := it4.GetPrompt(); p4 == nil || len(p4.Options) != 3 || !strings.Contains(p4.Options[1].Label, "无沙箱") {
		t.Fatalf("expected unsandboxed prompt, got %v", it4)
	}

	// 5. Different subcommand `git diff` MUST still prompt.
	req5 := `{"jsonrpc":"2.0","id":"5","method":"session/request_permission","params":{"sessionId":"s-agy","toolCall":{"toolCallId":"c5","name":"run_command","kind":"execute","title":"git diff","rawInput":{"CommandLine":"git diff"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req5), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert
	it5 := (<-c.events).(driver.Upsert).Item
	if p5 := it5.GetPrompt(); p5 == nil || !strings.Contains(p5.Options[1].Label, "git diff") {
		t.Fatalf("expected git diff prompt, got %v", it5)
	}
}

func TestSessionRuleSafetyGuards(t *testing.T) {
	shell := func(cmd string, bypass bool) sessionAllowRule {
		raw, _ := json.Marshal(map[string]any{"CommandLine": cmd, "BypassSandbox": bypass})
		call := &nodev1.ToolCall{
			Name:   "run_command",
			Kind:   nodev1.ToolKind_TOOL_KIND_SHELL,
			Title:  cmd,
			Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: cmd}},
		}
		return sessionRuleFor(call, raw)
	}

	// Destructive / shell wrapper / mutating subcommands never synthesize a session rule.
	for _, cmd := range []string{
		"rm -rf /tmp/foo",
		"sudo git status",
		"bash -c 'echo hi'",
		"sh -c 'ls'",
		"git push origin main",
		"git reset --hard HEAD",
		"ls && rm -f a.txt",
		"kubectl delete pod foo",
	} {
		if r := shell(cmd, false); r.Key != "" {
			t.Errorf("cmd %q unexpectedly got session rule %+v", cmd, r)
		}
	}

	// Inline interpreter eval and network tools only match exact command, never broad prefix.
	for _, cmd := range []string{
		`python3 -c "print(1)"`,
		`node -e "console.log(1)"`,
		`curl -I https://example.com`,
		`ssh vps-89 uptime`,
		`echo a && echo b`,
		`CGO_ENABLED=0 go test ./...`,
	} {
		r := shell(cmd, false)
		if !strings.HasPrefix(r.Key, "shell:exact:sandbox:") {
			t.Errorf("cmd %q got key %q, want shell:exact:sandbox:*", cmd, r.Key)
		}
	}

	// Concrete script invocation generalizes by interpreter + script path.
	if r := shell("python3 scripts/check.py --fast", false); r.Key != "shell:prefix:sandbox:python3 scripts/check.py" {
		t.Errorf("python script rule = %+v", r)
	}

	// Multi-subcommand CLI with full path generalizes by binary + subcommand.
	if r := shell("/root/.tether/bin/abc/tether-node delegate start --agent claude", true); r.Key != "shell:prefix:unsandboxed:/root/.tether/bin/abc/tether-node delegate" || !strings.Contains(r.Label, "tether-node delegate") {
		t.Errorf("tether-node rule = %+v", r)
	}

	// Non-shell edit/read tools map to category rules.
	editRule := sessionRuleFor(&nodev1.ToolCall{Name: "write_file", Kind: nodev1.ToolKind_TOOL_KIND_EDIT}, nil)
	if editRule.Key != "tool:edit" || editRule.Label != "本会话内允许编辑文件" {
		t.Errorf("edit rule = %+v", editRule)
	}
}

func TestNativeAllowAlwaysAndSecurityWarning(t *testing.T) {
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{})
	c.sessionID = "s-native"

	// Agent already offers allow_always + agy.security.warning metadata:
	// must NOT add a duplicate synthetic option, must preserve custom label, and must surface warning.
	line := `{"jsonrpc":"2.0","id":9,"method":"session/request_permission","params":{"sessionId":"s-native","toolCall":{"toolCallId":"tc9","kind":"execute","title":"go test ./...","rawInput":{"command":"go test ./..."}},"options":[{"optionId":"once","name":"Allow once","kind":"allow_once"},{"optionId":"always","name":"Always allow 'go test'","kind":"allow_always","_meta":{"agy.security.warning":{"title":"Risk","message":"Allows any go test invocation"}}},{"optionId":"reject","name":"Reject","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(line), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert
	p := (<-c.events).(driver.Upsert).Item.GetPrompt()
	if len(p.Options) != 3 {
		t.Fatalf("got %d options %v, want 3 (no synthetic duplicate)", len(p.Options), p.Options)
	}
	if p.Options[0].Label != "仅允许本次" || p.Options[1].Label != "Always allow 'go test'" || p.Options[2].Label != "拒绝" {
		t.Fatalf("option labels = %v", p.Options)
	}
	if !strings.Contains(p.Body, "安全提示") || !strings.Contains(p.Body, "Allows any go test invocation") {
		t.Fatalf("expected security warning in prompt body, got %q", p.Body)
	}
}

func TestToolCallUpdateSettlesPendingPrompt(t *testing.T) {
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{})
	c.agentID = "antigravity"
	c.sessionID = "s-settle"

	// 1. Tool completes while its permission prompt is still pending -> ANSWERED with allowOnceID.
	req1 := `{"jsonrpc":"2.0","id":"p1","method":"session/request_permission","params":{"sessionId":"s-settle","toolCall":{"toolCallId":"tc-ok","name":"run_command","kind":"execute","title":"go test","rawInput":{"CommandLine":"go test"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req1), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert
	prompt1 := (<-c.events).(driver.Upsert).Item
	if prompt1.GetPrompt().GetState() != nodev1.PromptState_PROMPT_STATE_PENDING {
		t.Fatalf("prompt1 state = %v", prompt1.GetPrompt().GetState())
	}

	upd1 := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-settle","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-ok","status":"completed"}}}`
	if err := c.peer.Dispatch([]byte(upd1), c); err != nil {
		t.Fatal(err)
	}
	toolDone := (<-c.events).(driver.Upsert).Item
	if toolDone.GetTool().GetStatus() != nodev1.ToolStatus_TOOL_STATUS_COMPLETED {
		t.Fatalf("toolDone = %v", toolDone)
	}
	settled1 := (<-c.events).(driver.Upsert).Item
	if settled1.Id != prompt1.Id || settled1.GetPrompt().GetState() != nodev1.PromptState_PROMPT_STATE_ANSWERED || settled1.GetPrompt().GetAnswerOption() != "allow" {
		t.Fatalf("settled1 = %v", settled1)
	}
	// Duplicate terminal update must be a no-op (no double prompt settlement).
	if err := c.peer.Dispatch([]byte(upd1), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert only
	select {
	case ev := <-c.events:
		t.Fatalf("unexpected duplicate settlement event: %#v", ev)
	default:
	}

	// 2. Tool fails while prompt is pending -> CANCELED.
	req2 := `{"jsonrpc":"2.0","id":"p2","method":"session/request_permission","params":{"sessionId":"s-settle","toolCall":{"toolCallId":"tc-fail","name":"run_command","kind":"execute","title":"false","rawInput":{"CommandLine":"false"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req2), c); err != nil {
		t.Fatal(err)
	}
	<-c.events
	prompt2 := (<-c.events).(driver.Upsert).Item
	upd2 := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-settle","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-fail","status":"failed"}}}`
	if err := c.peer.Dispatch([]byte(upd2), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert
	settled2 := (<-c.events).(driver.Upsert).Item
	if settled2.Id != prompt2.Id || settled2.GetPrompt().GetState() != nodev1.PromptState_PROMPT_STATE_CANCELED {
		t.Fatalf("settled2 = %v", settled2)
	}
}

func TestSessionAllowSettlesSiblingPendingPrompts(t *testing.T) {
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{})
	c.agentID = "antigravity"
	c.sessionID = "s-sib"

	req1 := `{"jsonrpc":"2.0","id":"10","method":"session/request_permission","params":{"sessionId":"s-sib","toolCall":{"toolCallId":"c1","name":"run_command","kind":"execute","title":"git status","rawInput":{"CommandLine":"git status"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	req2 := `{"jsonrpc":"2.0","id":"11","method":"session/request_permission","params":{"sessionId":"s-sib","toolCall":{"toolCallId":"c2","name":"run_command","kind":"execute","title":"git status -s","rawInput":{"CommandLine":"git status -s"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req1), c); err != nil {
		t.Fatal(err)
	}
	<-c.events
	p1 := (<-c.events).(driver.Upsert).Item
	if err := c.peer.Dispatch([]byte(req2), c); err != nil {
		t.Fatal(err)
	}
	<-c.events
	p2 := (<-c.events).(driver.Upsert).Item

	// Approving p1 with synthetic session-allow must also reply to and settle p2.
	sessionOpt := p1.GetPrompt().Options[1].Id
	if err := c.Answer(p1, sessionOpt, ""); err != nil {
		t.Fatal(err)
	}
	sibSettled := (<-c.events).(driver.Upsert).Item
	if sibSettled.Id != p2.Id || sibSettled.GetPrompt().GetState() != nodev1.PromptState_PROMPT_STATE_ANSWERED || sibSettled.GetPrompt().GetAnswerOption() != sessionOpt {
		t.Fatalf("sibling settled = %v", sibSettled)
	}
	if len(w.lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC replies, got %d: %v", len(w.lines), w.lines)
	}
}

func TestInterruptEmitsCanceledForPendingPrompts(t *testing.T) {
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{})
	c.sessionID = "s-int"
	close(c.ready)

	req := `{"jsonrpc":"2.0","id":"77","method":"session/request_permission","params":{"sessionId":"s-int","toolCall":{"toolCallId":"tc-int","name":"run_command","kind":"execute","title":"sleep 10","rawInput":{"CommandLine":"sleep 10"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(req), c); err != nil {
		t.Fatal(err)
	}
	<-c.events
	p := (<-c.events).(driver.Upsert).Item

	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	canceled := (<-c.events).(driver.Upsert).Item
	if canceled.Id != p.Id || canceled.GetPrompt().GetState() != nodev1.PromptState_PROMPT_STATE_CANCELED {
		t.Fatalf("expected CANCELED prompt after Interrupt, got %v", canceled)
	}
}

func TestTetherOrchAutoApproveAndInjectionGuards(t *testing.T) {
	cli := "/root/.tether/bin/abc123/tether-node"

	// Clean invocations match both env var and literal cliPath.
	for _, cmd := range []string{
		`"$TETHER_CLI" nodes`,
		`"$TETHER_CLI" delegate --agent claude --watch --title "UI"`,
		`${TETHER_CLI} thread read vps-89/sessions/s1`,
		`"$TETHER_CLI" thread answer vps-89/sessions/s1 --item perm-1 --option allow`,
		cli + ` thread watch vps-89/sessions/s1`,
	} {
		if sub, ok := isTetherOrchInvocation(cmd, cli); !ok || sub == "" {
			t.Errorf("expected clean orchestration invocation to match: %q (sub=%q ok=%v)", cmd, sub, ok)
		}
		raw, _ := json.Marshal(map[string]any{"CommandLine": cmd, "BypassSandbox": true})
		call := &nodev1.ToolCall{Name: "run_command", Kind: nodev1.ToolKind_TOOL_KIND_SHELL, Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: cmd}}}
		rule := sessionRuleForWithCLI(call, raw, cli)
		if !strings.HasPrefix(rule.Key, "shell:prefix:unsandboxed:tether-node ") {
			t.Errorf("clean CLI cmd %q got rule %+v, want tether-node prefix", cmd, rule)
		}
	}

	// Shell metacharacters, command chaining, substitution, or unknown subcommands must NEVER auto-approve.
	for _, cmd := range []string{
		`"$TETHER_CLI" nodes && rm -rf /`,
		`"$TETHER_CLI" thread read $(id)`,
		`"$TETHER_CLI" thread read ` + "`id`",
		`"$TETHER_CLI" thread read $HOME`,
		`"$TETHER_CLI" nodes; id`,
		`"$TETHER_CLI" nodes | cat`,
		`"$TETHER_CLI" nodes > /tmp/out`,
		`"$TETHER_CLI" daemon`,
		`echo "$TETHER_CLI" nodes`,
	} {
		if sub, ok := isTetherOrchInvocation(cmd, cli); ok {
			t.Errorf("unsafe command MUST NOT match orchestration auto-approve: %q (sub=%q)", cmd, sub)
		}
	}

	// End-to-end handlePermission: clean $TETHER_CLI auto-approves in auto mode, NOT in plan mode.
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{
		Settings: driver.Settings{Mode: "auto"},
		Env:      []string{"TETHER_CLI=" + cli},
	})
	c.agentID = "antigravity"
	c.sessionID = "s-orch"
	c.mode = "auto"

	reqClean := `{"jsonrpc":"2.0","id":"o1","method":"session/request_permission","params":{"sessionId":"s-orch","toolCall":{"toolCallId":"tc-o1","name":"run_command","kind":"execute","title":"read child","rawInput":{"CommandLine":"\"$TETHER_CLI\" thread read vps-89/sessions/s1","BypassSandbox":true}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(reqClean), c); err != nil {
		t.Fatal(err)
	}
	<-c.events // tool upsert only
	select {
	case ev := <-c.events:
		t.Fatalf("clean $TETHER_CLI should auto-approve without prompt, got %#v", ev)
	default:
	}
	if len(w.lines) != 1 || w.lines[0]["result"].(map[string]any)["outcome"].(map[string]any)["optionId"] != "allow" {
		t.Fatalf("auto-approve reply = %v", w.lines)
	}

	// Injection attempt must still prompt!
	reqInject := `{"jsonrpc":"2.0","id":"o2","method":"session/request_permission","params":{"sessionId":"s-orch","toolCall":{"toolCallId":"tc-o2","name":"run_command","kind":"execute","title":"bad","rawInput":{"CommandLine":"\"$TETHER_CLI\" nodes && id","BypassSandbox":true}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(reqInject), c); err != nil {
		t.Fatal(err)
	}
	<-c.events
	if it := (<-c.events).(driver.Upsert).Item; it.GetPrompt() == nil {
		t.Fatalf("expected prompt for chained command, got %v", it)
	}

	// In read-only/plan mode, even clean $TETHER_CLI must prompt.
	c.mode = "read-only"
	reqPlan := `{"jsonrpc":"2.0","id":"o3","method":"session/request_permission","params":{"sessionId":"s-orch","toolCall":{"toolCallId":"tc-o3","name":"run_command","kind":"execute","title":"nodes","rawInput":{"CommandLine":"\"$TETHER_CLI\" nodes"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := c.peer.Dispatch([]byte(reqPlan), c); err != nil {
		t.Fatal(err)
	}
	<-c.events
	if it := (<-c.events).(driver.Upsert).Item; it.GetPrompt() == nil {
		t.Fatalf("expected prompt in read-only mode, got %v", it)
	}

	// When spec.ReadOnly is true, even clean $TETHER_CLI in default/auto mode must NOT auto-approve.
	wRO := &captureWriter{}
	cRO := newConn(wRO, nil, driver.Spec{
		ReadOnly: true,
		Settings: driver.Settings{Mode: "default"},
		Env:      []string{"TETHER_CLI=" + cli},
	})
	cRO.agentID = "antigravity"
	cRO.sessionID = "s-ro"
	cRO.mode = "default"
	reqRO := `{"jsonrpc":"2.0","id":"o4","method":"session/request_permission","params":{"sessionId":"s-ro","toolCall":{"toolCallId":"tc-o4","name":"run_command","kind":"execute","title":"nodes","rawInput":{"CommandLine":"\"$TETHER_CLI\" nodes"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`
	if err := cRO.peer.Dispatch([]byte(reqRO), cRO); err != nil {
		t.Fatal(err)
	}
	<-cRO.events
	if it := (<-cRO.events).(driver.Upsert).Item; it.GetPrompt() == nil {
		t.Fatalf("expected prompt when spec.ReadOnly=true, got %v", it)
	}
	if len(wRO.lines) != 0 {
		t.Fatalf("spec.ReadOnly=true should not auto-reply, got %v", wRO.lines)
	}
}

func TestAntigravityLaunchArgsExtraDirsAndSkipMode(t *testing.T) {
	dirs := orchExtraDirs(
		"/root/.tether/node/orch/tether-node",
		"/root/.tether/node/orch/s.sock",
		"/root/project",
	)
	if len(dirs) != 1 || dirs[0] != "/root/.tether/node/orch" {
		t.Fatalf("orchExtraDirs = %v, want [/root/.tether/node/orch]", dirs)
	}
	// Standard system bin dirs and workspace/ancestors are excluded.
	if got := orchExtraDirs("/usr/local/bin/tether-node", "/root/project/sub/s.sock", "/root/project/sub"); len(got) != 0 {
		t.Fatalf("expected excluded dirs to be empty, got %v", got)
	}

	args := buildLaunchArgs(
		Agent{ID: "antigravity", Args: []string{"acp"}},
		dirs,
		true,
	)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--dangerously-skip-permissions") ||
		!strings.Contains(joined, "--add-dir /root/.tether/node/orch") ||
		strings.Contains(joined, "/run") {
		t.Fatalf("launch args = %v", args)
	}

	// Non-antigravity agents do not receive agy-specific flags.
	otherArgs := buildLaunchArgs(
		Agent{ID: "opencode", Args: []string{"acp"}},
		dirs,
		true,
	)
	if strings.Contains(strings.Join(otherArgs, " "), "--dangerously-skip-permissions") || strings.Contains(strings.Join(otherArgs, " "), "--add-dir") {
		t.Fatalf("opencode should not receive agy flags: %v", otherArgs)
	}

	// learnConfig appends dangerously-skip-permissions for antigravity, pins c.mode when skipPermissions=true,
	// ignores current_mode_update while pinned, and apply() requests ErrRestart on toggle.
	w := &captureWriter{}
	c := newConn(w, nil, driver.Spec{Settings: driver.Settings{Mode: antigravitySkipPermissionsMode}})
	c.agentID = "antigravity"
	c.skipPermissions = true
	var ms modeState
	if err := json.Unmarshal([]byte(`{"currentModeId":"default","availableModes":[{"id":"default","name":"Default"},{"id":"auto","name":"Auto"}]}`), &ms); err != nil {
		t.Fatal(err)
	}
	cat, sel := c.learnConfig(nil, &ms, nil)
	hasSkip := false
	for _, m := range cat.Modes {
		if m.Id == antigravitySkipPermissionsMode && m.Level == nodev1.ModeLevel_MODE_LEVEL_FULL_ACCESS {
			hasSkip = true
		}
	}
	if !hasSkip {
		t.Fatalf("antigravity catalog missing %s: %v", antigravitySkipPermissionsMode, cat.Modes)
	}
	if c.mode != antigravitySkipPermissionsMode || sel.Mode != antigravitySkipPermissionsMode {
		t.Fatalf("c.mode=%q sel.Mode=%q, want %q", c.mode, sel.Mode, antigravitySkipPermissionsMode)
	}

	// Agent's current_mode_update must not overwrite pinned skipPermissions mode.
	upd := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"","update":{"sessionUpdate":"current_mode_update","currentModeId":"default"}}}`
	if err := c.peer.Dispatch([]byte(upd), c); err != nil {
		t.Fatal(err)
	}
	if c.mode != antigravitySkipPermissionsMode {
		t.Fatalf("current_mode_update overwrote pinned mode: %q", c.mode)
	}

	// Switching away from or into dangerously-skip-permissions requires restart.
	if err := c.apply(t.Context(), driver.Settings{Mode: "auto"}); err != driver.ErrRestart {
		t.Fatalf("apply(auto) from skipPermissions = %v, want ErrRestart", err)
	}
	c.skipPermissions = false
	c.mode = "auto"
	if err := c.apply(t.Context(), driver.Settings{Mode: antigravitySkipPermissionsMode}); err != driver.ErrRestart {
		t.Fatalf("apply(skipPermissions) from auto = %v, want ErrRestart", err)
	}
}
