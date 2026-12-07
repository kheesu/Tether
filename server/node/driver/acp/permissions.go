package acp

import (
	"encoding/json"
	"path/filepath"
	"strings"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// sessionAllowPrefix marks a synthetic driver-level ALLOW_ALWAYS option added
// when an ACP agent (such as agy 1.5.x) only offers allow_once + reject_once.
const sessionAllowPrefix = "__trizano_session_allow__:"

const maxSecurityWarningRunes = 512

type sessionAllowRule struct {
	Key   string
	Label string
}

// extractSecurityWarning reads Antigravity's option._meta["agy.security.warning"]
// when present on any offered permission option.
func extractSecurityWarning(options []permissionOption) string {
	for _, opt := range options {
		if len(opt.Meta) == 0 {
			continue
		}
		var meta struct {
			Warning *struct {
				Title   string `json:"title"`
				Message string `json:"message"`
			} `json:"agy.security.warning"`
		}
		if json.Unmarshal(opt.Meta, &meta) != nil || meta.Warning == nil {
			continue
		}
		text := strings.TrimSpace(firstNonEmpty(meta.Warning.Message, meta.Warning.Title))
		if text == "" {
			continue
		}
		runes := []rune(text)
		if len(runes) > maxSecurityWarningRunes {
			text = string(runes[:maxSecurityWarningRunes])
		}
		return text
	}
	return ""
}

// optionLabel turns generic ACP option names (e.g. "Allow", "Always allow",
// "allow_once") into clear Chinese labels while preserving specific rule text
// provided by an agent (e.g. "Always allow 'git status'").
func optionLabel(o permissionOption, kind nodev1.PromptOptionKind) string {
	name := strings.TrimSpace(o.Name)
	lower := strings.ToLower(name)
	switch kind {
	case nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE:
		switch lower {
		case "", "allow", "allow once", "allow_once", "once", "approve", "approve once", "yes":
			return l10n.T("Allow once")
		}
	case nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ALWAYS:
		switch lower {
		case "", "always allow", "allow always", "allow_always", "always",
			"allow for session", "allow session", "allow_session", "allow for this session",
			"allow_for_session":
			return l10n.T("Always allow in this session")
		}
	case nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY:
		if o.Kind == "reject_always" {
			switch lower {
			case "", "reject", "deny", "always deny", "always reject", "reject always", "reject_always":
				return l10n.T("Always deny")
			}
		}
		switch lower {
		case "", "deny", "reject", "reject once", "reject_once", "no", "decline":
			return l10n.T("Deny")
		}
	}
	return firstNonEmpty(name, o.OptionID)
}

// multiSubcommandCLIs generalize by `<binary> <subcommand>` (e.g. `git status`, `go test`).
var multiSubcommandCLIs = map[string]bool{
	"git": true, "go": true, "cargo": true, "npm": true, "pnpm": true, "yarn": true,
	"docker": true, "docker-compose": true, "kubectl": true, "helm": true, "gh": true,
	"buf": true, "tauri": true, "gradle": true, "gradlew": true, "brew": true,
	"apt": true, "apt-get": true, "systemctl": true, "uv": true, "pip": true, "pip3": true,
	"poetry": true, "bazel": true, "blaze": true, "adb": true, "fastboot": true,
	"trizano-carbon": true, "trizano-h3": true, "agy": true, "claude": true, "codex": true,
	"opencode": true, "cmake": true, "mvn": true, "dotnet": true, "rustup": true,
	"gcloud": true, "aws": true, "az": true, "terraform": true, "flyctl": true,
	"wrangler": true, "tailscale": true,
}

// neverGeneralizeBinaries require explicit approval every time when an agent asks.
var neverGeneralizeBinaries = map[string]bool{
	"rm": true, "rmdir": true, "sudo": true, "su": true, "doas": true,
	"dd": true, "mkfs": true, "fdisk": true, "parted": true,
	"chmod": true, "chown": true, "chgrp": true,
	"kill": true, "pkill": true, "killall": true,
	"reboot": true, "shutdown": true, "poweroff": true, "halt": true,
	"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true,
	"ksh": true, "csh": true, "cmd": true, "cmd.exe": true, "powershell": true, "pwsh": true,
	"eval": true, "exec": true, "xargs": true, "env": true, "nohup": true, "timeout": true,
}

// exactOnlyBinaries can only repeat the exact command in a session, never a broad prefix.
var exactOnlyBinaries = map[string]bool{
	"curl": true, "wget": true, "ssh": true, "scp": true, "rsync": true,
	"nc": true, "ncat": true, "socat": true, "telnet": true,
}

// scriptInterpreters generalize only when invoking a concrete script path (never `-c`/`-e`).
var scriptInterpreters = map[string]bool{
	"python": true, "python3": true, "node": true, "deno": true, "bun": true,
	"ruby": true, "perl": true, "php": true, "osascript": true,
}

// unsafeSubcommands are mutating or destructive subcommands that should never
// generalize across arguments.
var unsafeSubcommands = map[string]map[string]bool{
	"git":        {"push": true, "reset": true, "clean": true, "rebase": true, "checkout": true, "branch": true, "tag": true, "rm": true},
	"docker":     {"rm": true, "rmi": true, "system": true, "volume": true, "prune": true},
	"kubectl":    {"delete": true, "apply": true, "patch": true, "replace": true, "exec": true},
	"helm":       {"uninstall": true, "delete": true, "upgrade": true, "install": true},
	"terraform":  {"apply": true, "destroy": true, "import": true},
	"systemctl":  {"start": true, "stop": true, "restart": true, "reload": true, "enable": true, "disable": true},
	"trizano-h3": {"serve": true, "attach": true, "stop": true, "join": true, "admin": true},
}

// trizanoOrchSubcommands are the authenticated local orchestration subcommands
// exposed by $TRIZANO_CLI for multi-agent coordination.
var trizanoOrchSubcommands = map[string]bool{
	"nodes":    true,
	"delegate": true,
	"thread":   true,
}

// isTrizanoOrchInvocation reports whether cmd is a clean single invocation of
// $TRIZANO_CLI (or the session's injected cliPath) calling one of the
// orchestration subcommands, with no shell control operators, redirections,
// subshells, or extra variable expansions in its arguments.
func isTrizanoOrchInvocation(cmd, cliPath string) (sub string, ok bool) {
	rest, matched := stripTrizanoCLILead(strings.TrimSpace(cmd), cliPath)
	if !matched {
		return "", false
	}
	if hasShellControl(rest) {
		return "", false
	}
	args, ok := splitShellWords(rest)
	if !ok || len(args) == 0 {
		return "", false
	}
	if !trizanoOrchSubcommands[args[0]] {
		return "", false
	}
	return args[0], true
}

func stripTrizanoCLILead(cmd, cliPath string) (string, bool) {
	prefixes := []string{
		`"$TRIZANO_CLI"`,
		`"${TRIZANO_CLI}"`,
		`$TRIZANO_CLI`,
		`${TRIZANO_CLI}`,
	}
	if cliPath != "" {
		prefixes = append(prefixes, `"`+cliPath+`"`, `'`+cliPath+`'`, cliPath)
	}
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(cmd, p); ok && (len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t')) {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

// sessionRuleFor derives a session-scoped permission rule for an ACP tool call.
// Returning an empty Key means the operation should always be confirmed individually.
func sessionRuleFor(call *nodev1.ToolCall, rawInput json.RawMessage) sessionAllowRule {
	return sessionRuleForWithCLI(call, rawInput, "")
}

func sessionRuleForWithCLI(call *nodev1.ToolCall, rawInput json.RawMessage, cliPath string) sessionAllowRule {
	if call == nil {
		return sessionAllowRule{}
	}
	switch call.Kind {
	case nodev1.ToolKind_TOOL_KIND_SHELL:
		cmd := strings.TrimSpace(firstNonEmpty(call.GetShell().GetCommand(), call.Title))
		if cmd == "" {
			return sessionAllowRule{}
		}
		return shellSessionRule(cmd, isBypassSandbox(call, rawInput), cliPath)
	case nodev1.ToolKind_TOOL_KIND_EDIT:
		return sessionAllowRule{Key: "tool:edit", Label: l10n.T("Allow editing files in this session")}
	case nodev1.ToolKind_TOOL_KIND_READ:
		return sessionAllowRule{Key: "tool:read", Label: l10n.T("Allow reading files in this session")}
	case nodev1.ToolKind_TOOL_KIND_SEARCH:
		return sessionAllowRule{Key: "tool:search", Label: l10n.T("Allow searching files in this session")}
	case nodev1.ToolKind_TOOL_KIND_FETCH:
		return sessionAllowRule{Key: "tool:fetch", Label: l10n.T("Allow web lookups in this session")}
	default:
		name := strings.TrimSpace(call.Name)
		if name == "" {
			return sessionAllowRule{}
		}
		return sessionAllowRule{Key: "tool:name:" + name, Label: l10n.T("Allow in this session: ") + name}
	}
}

func shellSessionRule(cmd string, bypassSandbox bool, cliPath string) sessionAllowRule {
	tier := "sandbox"
	tierNote := ""
	if bypassSandbox {
		tier = "unsandboxed"
		tierNote = l10n.T("No sandbox:")
	}

	if sub, ok := isTrizanoOrchInvocation(cmd, cliPath); ok {
		return sessionAllowRule{
			Key:   "shell:prefix:" + tier + ":trizano-h3 " + sub,
			Label: l10n.T("Allow similar commands in this session (") + tierNote + "trizano-h3 " + sub + l10n.T(" …)"),
		}
	}

	// Any shell control, redirection, substitution, or expansion operator cannot
	// be safely generalized by binary prefix.
	if hasShellControl(cmd) {
		if containsDangerousSegment(cmd) {
			return sessionAllowRule{}
		}
		label := l10n.T("Allow running this command again in this session")
		if bypassSandbox {
			label = l10n.T("Allow running this command again in this session (no sandbox)")
		}
		return sessionAllowRule{Key: "shell:exact:" + tier + ":" + cmd, Label: label}
	}

	tokens, ok := splitShellWords(cmd)
	if !ok || len(tokens) == 0 {
		return sessionAllowRule{}
	}
	bin := tokens[0]
	if isEnvAssignment(bin) {
		label := l10n.T("Allow running this command again in this session")
		if bypassSandbox {
			label = l10n.T("Allow running this command again in this session (no sandbox)")
		}
		return sessionAllowRule{Key: "shell:exact:" + tier + ":" + cmd, Label: label}
	}
	base := strings.ToLower(filepath.Base(bin))
	if neverGeneralizeBinaries[base] {
		return sessionAllowRule{}
	}
	if exactOnlyBinaries[base] {
		label := l10n.T("Allow running this command again in this session")
		if bypassSandbox {
			label = l10n.T("Allow running this command again in this session (no sandbox)")
		}
		return sessionAllowRule{Key: "shell:exact:" + tier + ":" + cmd, Label: label}
	}
	if scriptInterpreters[base] {
		// Only generalize when invoking a concrete non-flag script path, never `-c`/`-e`.
		if len(tokens) >= 2 && !strings.HasPrefix(tokens[1], "-") {
			prefix := bin + " " + tokens[1]
			display := filepath.Base(bin) + " " + filepath.Base(tokens[1])
			return sessionAllowRule{
				Key:   "shell:prefix:" + tier + ":" + prefix,
				Label: l10n.T("Allow similar commands in this session (") + tierNote + display + l10n.T(" …)"),
			}
		}
		label := l10n.T("Allow running this command again in this session")
		if bypassSandbox {
			label = l10n.T("Allow running this command again in this session (no sandbox)")
		}
		return sessionAllowRule{Key: "shell:exact:" + tier + ":" + cmd, Label: label}
	}
	if multiSubcommandCLIs[base] {
		if len(tokens) >= 2 && !strings.HasPrefix(tokens[1], "-") {
			sub := tokens[1]
			if unsafeSubcommands[base][strings.ToLower(sub)] {
				return sessionAllowRule{}
			}
			prefix := bin + " " + sub
			display := filepath.Base(bin) + " " + sub
			return sessionAllowRule{
				Key:   "shell:prefix:" + tier + ":" + prefix,
				Label: l10n.T("Allow similar commands in this session (") + tierNote + display + l10n.T(" …)"),
			}
		}
		// Multi-subcommand CLI invoked with only flags (e.g. `go version` handled above; `git --version`).
		label := l10n.T("Allow running this command again in this session")
		if bypassSandbox {
			label = l10n.T("Allow running this command again in this session (no sandbox)")
		}
		return sessionAllowRule{Key: "shell:exact:" + tier + ":" + cmd, Label: label}
	}

	return sessionAllowRule{
		Key:   "shell:prefix:" + tier + ":" + bin,
		Label: l10n.T("Allow similar commands in this session (") + tierNote + filepath.Base(bin) + l10n.T(" …)"),
	}
}

func isBypassSandbox(call *nodev1.ToolCall, rawInput json.RawMessage) bool {
	var in map[string]any
	if len(rawInput) > 0 && json.Unmarshal(rawInput, &in) == nil {
		if v, ok := boolField(in, "BypassSandbox", "bypassSandbox", "bypass_sandbox"); ok {
			return v
		}
	}
	if call != nil && call.Input != nil {
		if v, ok := boolField(call.Input.AsMap(), "BypassSandbox", "bypassSandbox", "bypass_sandbox"); ok {
			return v
		}
	}
	return false
}

func boolField(m map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		if b, ok := m[k].(bool); ok {
			return b, true
		}
	}
	return false, false
}

func hasShellControl(cmd string) bool {
	return strings.ContainsAny(cmd, "\n\r;&|><`$(){}")
}

func isEnvAssignment(token string) bool {
	eq := strings.IndexByte(token, '=')
	if eq <= 0 {
		return false
	}
	name := token[:eq]
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func containsDangerousSegment(cmd string) bool {
	segs := strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ';' || r == '&' || r == '|' || r == '\n' || r == '\r'
	})
	for _, seg := range segs {
		fields := strings.Fields(seg)
		for _, f := range fields {
			if isEnvAssignment(f) {
				continue
			}
			if neverGeneralizeBinaries[strings.ToLower(filepath.Base(f))] {
				return true
			}
			break
		}
	}
	return false
}

// splitShellWords splits a simple command line into tokens respecting single and
// double quotes and backslash escapes. Returns ok=false on unclosed quotes.
func splitShellWords(s string) ([]string, bool) {
	var words []string
	var cur strings.Builder
	inToken := false
	var quote byte
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			inToken = true
			escaped = false
			continue
		}
		if quote != 0 {
			if ch == '\\' && quote == '"' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
				continue
			}
			cur.WriteByte(ch)
			continue
		}
		switch ch {
		case '\\':
			escaped = true
			inToken = true
		case '\'', '"':
			quote = ch
			inToken = true
		case ' ', '\t':
			if inToken {
				words = append(words, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}
	if escaped || quote != 0 {
		return nil, false
	}
	if inToken {
		words = append(words, cur.String())
	}
	return words, true
}
