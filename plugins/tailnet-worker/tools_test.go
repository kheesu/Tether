package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeChatReq struct {
	Model          string        `json:"model"`
	Messages       []ChatMessage `json:"messages"`
	ResponseFormat struct {
		Type       string `json:"type"`
		JSONSchema struct {
			Name   string         `json:"name"`
			Strict bool           `json:"strict"`
			Schema map[string]any `json:"schema"`
		} `json:"json_schema"`
	} `json:"response_format"`
}

func startFakeBasalt(t *testing.T, handler func(req fakeChatReq) (string, int)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"id": "qwen-4-35b", "owned_by": "basalt"}},
			})
		case "/v1/chat/completions":
			var req fakeChatReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.ResponseFormat.Type != "json_schema" || !req.ResponseFormat.JSONSchema.Strict {
				http.Error(w, "expected strict json_schema response_format", http.StatusBadRequest)
				return
			}
			content, status := handler(req)
			if status == 0 {
				status = http.StatusOK
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			if status >= 400 {
				_, _ = w.Write([]byte(content))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message":       map[string]any{"role": "assistant", "content": content},
					"finish_reason": "stop",
				}},
				"usage": map[string]any{
					"prompt_tokens":     120,
					"completion_tokens": 40,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestScanMapReduce(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "pkg", "auth.go"), []byte("package pkg\nfunc VerifyTicket(tok string) bool { return tok != \"\" }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "pkg", "math.go"), []byte("package pkg\nfunc Add(a, b int) int { return a + b }\n"), 0o644)

	srv := startFakeBasalt(t, func(req fakeChatReq) (string, int) {
		user := req.Messages[len(req.Messages)-1].Content
		if strings.Contains(user, "VerifyTicket") {
			return `{"relevant":true,"line_ranges":["2-2"],"symbols":["VerifyTicket"],"summary":"Checks non-empty token"}`, 200
		}
		return `{"relevant":false,"line_ranges":[],"symbols":[],"summary":""}`, 200
	})

	w := &Worker{LLM: NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1"}), DefaultCwd: dir}
	out, err := w.Scan(context.Background(), ScanInput{
		Glob:     "**/*.go",
		Question: "Where is ticket verification implemented?",
	})
	if err != nil {
		t.Fatalf("Scan error: %v", err)
	}
	if out.ScannedFiles != 2 || out.ScannedChunks != 2 || out.MatchedChunks != 1 {
		t.Fatalf("unexpected counts: %+v", out)
	}
	if out.Matches[0].File != "pkg/auth.go" {
		t.Fatalf("expected match in pkg/auth.go, got %+v", out.Matches[0])
	}
	if out.LocalUsage.Calls != 2 || out.LocalUsage.PromptTokens != 240 {
		t.Fatalf("unexpected usage: %+v", out.LocalUsage)
	}
}

func TestImplementVerifyAndRepair(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.22\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "calc.go"), []byte("package calc\n\nfunc Double(x int) int {\n\treturn 0\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "calc_test.go"), []byte(`package calc
import "testing"
func TestDouble(t *testing.T) {
	if got := Double(21); got != 42 {
		t.Fatalf("Double(21) = %d, want 42", got)
	}
}
`), 0o644)

	var calls atomic.Int32
	srv := startFakeBasalt(t, func(req fakeChatReq) (string, int) {
		n := calls.Add(1)
		if n == 1 {
			// Buggy attempt first: returns x instead of x*2.
			return `{"edits":[{"file":"calc.go","mode":"replace","old_text":"return 0","new_text":"return x"}],"notes":"first draft"}`, 200
		}
		// Verify stderr was fed back into the repair prompt!
		user := req.Messages[len(req.Messages)-1].Content
		if !strings.Contains(user, "want 42") {
			return `{"edits":[],"notes":"missing error feedback"}`, 200
		}
		return `{"edits":[{"file":"calc.go","mode":"replace","old_text":"return 0","new_text":"return x * 2"}],"notes":"fixed multiplication"}`, 200
	})

	w := &Worker{LLM: NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1"}), DefaultCwd: dir}
	out, err := w.Implement(context.Background(), ImplementInput{
		AllowedFiles: []string{"calc.go"},
		ContextFiles: []string{"calc_test.go"},
		Spec:         "Implement Double(x) returning 2*x.",
		VerifyCmd:    "go test ./...",
		MaxRetries:   2,
	})
	if err != nil {
		t.Fatalf("Implement error: %v", err)
	}
	if !out.Passed || out.Attempts != 2 {
		t.Fatalf("expected pass on attempt 2, got %+v", out)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "calc.go"))
	if !strings.Contains(string(got), "return x * 2") {
		t.Fatalf("expected repaired file on disk, got:\n%s", got)
	}
}

func TestImplementScopeFenceAndRollback(t *testing.T) {
	dir := t.TempDir()
	orig := "package p\nvar X = 1\n"
	secret := "SECRET_UNTOUCHED"
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte(orig), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "secret.txt"), []byte(secret), 0o644)

	var calls atomic.Int32
	srv := startFakeBasalt(t, func(req fakeChatReq) (string, int) {
		if calls.Add(1) == 1 {
			// Attempt to edit a file outside allowed_files.
			return `{"edits":[{"file":"secret.txt","mode":"write_full","old_text":"","new_text":"PWNED"}],"notes":"sneaky"}`, 200
		}
		// Valid file, but fails verify_cmd.
		return `{"edits":[{"file":"a.go","mode":"replace","old_text":"var X = 1","new_text":"var X = 999"}],"notes":"wrong value"}`, 200
	})

	w := &Worker{LLM: NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1"}), DefaultCwd: dir}
	out, err := w.Implement(context.Background(), ImplementInput{
		AllowedFiles: []string{"a.go"},
		Spec:         "Set X = 2",
		VerifyCmd:    "grep -q 'var X = 2' a.go",
		MaxRetries:   1,
	})
	if err != nil {
		t.Fatalf("Implement error: %v", err)
	}
	if out.Passed || !out.RolledBack {
		t.Fatalf("expected failed + rolled_back, got %+v", out)
	}
	gotA, _ := os.ReadFile(filepath.Join(dir, "a.go"))
	gotSecret, _ := os.ReadFile(filepath.Join(dir, "secret.txt"))
	if string(gotA) != orig {
		t.Fatalf("a.go was not rolled back: %q", gotA)
	}
	if string(gotSecret) != secret {
		t.Fatalf("secret.txt was modified despite fence: %q", gotSecret)
	}
}

func TestImplementBestOfN(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "val.txt"), []byte("OLD\n"), 0o644)

	var calls atomic.Int32
	srv := startFakeBasalt(t, func(req fakeChatReq) (string, int) {
		if calls.Add(1) == 2 {
			return `{"edits":[{"file":"val.txt","mode":"replace","old_text":"OLD","new_text":"GOOD"}],"notes":"winner"}`, 200
		}
		return `{"edits":[{"file":"val.txt","mode":"replace","old_text":"OLD","new_text":"BAD"}],"notes":"loser"}`, 200
	})

	w := &Worker{LLM: NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1"}), DefaultCwd: dir}
	out, err := w.Implement(context.Background(), ImplementInput{
		AllowedFiles: []string{"val.txt"},
		Spec:         "Replace OLD with GOOD",
		VerifyCmd:    "grep -qx GOOD val.txt",
		BestOfN:      3,
		MaxRetries:   0,
	})
	if err != nil {
		t.Fatalf("Implement error: %v", err)
	}
	if !out.Passed {
		t.Fatalf("expected BestOfN pass, got %+v", out)
	}
}

func TestMapEditPerFileAndGlobalRollback(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello old\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.txt"), []byte("hello old\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "c.txt"), []byte("already clean\n"), 0o644)

	srv := startFakeBasalt(t, func(req fakeChatReq) (string, int) {
		user := req.Messages[len(req.Messages)-1].Content
		switch {
		case strings.Contains(user, "Target File `a.txt`"):
			return `{"changed":true,"edits":[{"file":"a.txt","mode":"replace","old_text":"old","new_text":"new"}]}`, 200
		case strings.Contains(user, "Target File `b.txt`"):
			return `{"changed":true,"edits":[{"file":"b.txt","mode":"replace","old_text":"old","new_text":"new"}]}`, 200
		default:
			return `{"changed":false,"edits":[]}`, 200
		}
	})

	w := &Worker{LLM: NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1"}), DefaultCwd: dir}

	// Per-file verification succeeds on a.txt and b.txt, skips c.txt.
	out, err := w.MapEdit(context.Background(), MapEditInput{
		Glob:          "*.txt",
		Instruction:   "Replace 'old' with 'new'",
		ExampleBefore: "foo old",
		ExampleAfter:  "foo new",
		VerifyCmd:     "grep -q 'new' {file}",
	})
	if err != nil {
		t.Fatalf("MapEdit error: %v", err)
	}
	if len(out.Succeeded) != 2 || len(out.Skipped) != 1 || len(out.Failed) != 0 {
		t.Fatalf("unexpected map-edit result: %+v", out)
	}

	// Now test global verify failure -> automatic rollback of all files.
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello old\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.txt"), []byte("hello old\n"), 0o644)
	out2, err := w.MapEdit(context.Background(), MapEditInput{
		Files:       []string{"a.txt", "b.txt"},
		Instruction: "Replace 'old' with 'new'",
		VerifyCmd:   "false",
	})
	if err != nil {
		t.Fatalf("MapEdit global verify error: %v", err)
	}
	if out2.VerifyPassed == nil || *out2.VerifyPassed || !out2.RolledBack {
		t.Fatalf("expected global verify rollback, got %+v", out2)
	}
	gotA, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(gotA) != "hello old\n" {
		t.Fatalf("a.txt not rolled back after global verify failure: %q", gotA)
	}
}

func TestMCPStdioProtocol(t *testing.T) {
	srv := startFakeBasalt(t, func(req fakeChatReq) (string, int) {
		return `{"relevant":false,"line_ranges":[],"symbols":[],"summary":""}`, 200
	})
	w := &Worker{LLM: NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1"}), DefaultCwd: t.TempDir()}

	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"local_models","arguments":{}}}`,
	}, "\n") + "\n"

	var outBuf bytes.Buffer
	if err := runMCPServer(context.Background(), strings.NewReader(in), &outBuf, w); err != nil {
		t.Fatalf("runMCPServer error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses, got %d:\n%s", len(lines), outBuf.String())
	}
	if !strings.Contains(outBuf.String(), "local_implement") || !strings.Contains(outBuf.String(), "qwen-4-35b") {
		t.Fatalf("unexpected MCP responses:\n%s", outBuf.String())
	}
	if strings.Contains(outBuf.String(), "local_engine_start") {
		t.Fatalf("local_engine_start should not be advertised when TAILNET_LLM_START_CMD is unset")
	}
}

func TestEngineLifecycleAndFailFast(t *testing.T) {
	// 1. Server returns 503 until start command creates a marker file, then 200.
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if _, err := os.Stat(marker); err != nil || polls.Add(1) < 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"type":"unavailable","message":"loading model"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"id": "qwen-4-35b"}},
		})
	}))
	t.Cleanup(srv.Close)

	llm := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1"})
	eng := NewEngineController(EngineConfig{
		StartCmd:     "touch " + shellQuote(marker),
		StopCmd:      "rm -f " + shellQuote(marker),
		ReadyTimeout: 5 * time.Second,
		PollInterval: 20 * time.Millisecond,
	}, llm)

	// Start transitions from stopped -> started.
	res, err := eng.Start(context.Background())
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if res.Status != "started" || len(res.Models) != 1 || res.Models[0].ID != "qwen-4-35b" {
		t.Fatalf("unexpected Start result: %+v", res)
	}

	// Second call is idempotent -> already_running.
	res2, err := eng.Start(context.Background())
	if err != nil || res2.Status != "already_running" {
		t.Fatalf("expected already_running, got %+v err=%v", res2, err)
	}

	// MCP tools/list exposes local_engine_start and local_engine_stop when configured.
	w := &Worker{LLM: llm, Engine: eng}
	resp := handleMCPRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "tools/list",
	}, w)
	b, _ := json.Marshal(resp)
	if !strings.Contains(string(b), "local_engine_start") || !strings.Contains(string(b), "local_engine_stop") {
		t.Fatalf("expected lifecycle tools in tools/list, got: %s", b)
	}

	// 2. Fail fast on HTTP 403 (e.g., Basalt DNS rebinding protection) without waiting ReadyTimeout.
	srv403 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"type":"forbidden","message":"Host not allowed"}}`))
	}))
	t.Cleanup(srv403.Close)

	eng403 := NewEngineController(EngineConfig{
		StartCmd:     "true",
		ReadyTimeout: 10 * time.Second,
		PollInterval: 50 * time.Millisecond,
	}, NewLLMClient(LLMConfig{BaseURL: srv403.URL + "/v1"}))
	start := time.Now()
	_, err = eng403.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("expected HTTP 403 fail-fast error, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("expected fail-fast on 403, took %s", time.Since(start))
	}
}

func TestMultiAPIFormatsAndOpenRouterFallback(t *testing.T) {
	// 1. OpenRouter-style server: rejects json_schema with 400, accepts json_object,
	//    checks Bearer key + extra headers, and emits <think>...</think> before JSON.
	var sawFallback atomic.Int32
	openrouter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-or-test" || r.Header.Get("X-Title") != "Tether" {
			http.Error(w, "missing auth or extra headers", http.StatusUnauthorized)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		rf, _ := req["response_format"].(map[string]any)
		if rf["type"] == "json_schema" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"json_schema unsupported for this model"}}`))
			return
		}
		sawFallback.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message":       map[string]any{"content": "<think>checking...</think>\n```json\n{\"ok\":true}\n```"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 50, "completion_tokens": 10},
		})
	}))
	t.Cleanup(openrouter.Close)

	orClient := NewLLMClient(LLMConfig{
		APIFormat:      APIFormatOpenAI,
		BaseURL:        openrouter.URL,
		APIKey:         "sk-or-test",
		Model:          "qwen/qwen3-32b",
		StructuredMode: StructuredAuto,
		ExtraHeaders:   ParseExtraHeaders("HTTP-Referer: https://tether.local; X-Title: Tether"),
	})
	var res struct {
		OK bool `json:"ok"`
	}
	schema := map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}, "required": []string{"ok"}}
	if _, err := orClient.CompleteStructured(context.Background(), StructuredRequest{
		SchemaName: "check",
		Schema:     schema,
		Messages:   []ChatMessage{{Role: "user", Content: "hi"}},
	}, &res); err != nil || !res.OK {
		t.Fatalf("OpenRouter auto-fallback failed: err=%v res=%+v", err, res)
	}
	if sawFallback.Load() != 1 {
		t.Fatalf("expected fallback to json_object")
	}

	// 2. Anthropic Messages API (/messages with forced tool_use).
	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "sk-ant-test" || r.Header.Get("anthropic-version") == "" {
			http.Error(w, "bad anthropic request", http.StatusUnauthorized)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		tc, _ := req["tool_choice"].(map[string]any)
		if tc["type"] != "tool" || tc["name"] != "check" {
			http.Error(w, "expected forced tool_choice", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{{
				"type":  "tool_use",
				"name":  "check",
				"input": map[string]any{"ok": true},
			}},
			"stop_reason": "tool_use",
			"usage":       map[string]any{"input_tokens": 30, "output_tokens": 12},
		})
	}))
	t.Cleanup(anthropicSrv.Close)

	antClient := NewLLMClient(LLMConfig{
		APIFormat: APIFormatAnthropic,
		BaseURL:   anthropicSrv.URL + "/v1",
		APIKey:    "sk-ant-test",
		Model:     "claude-haiku-4-5",
	})
	res.OK = false
	if _, err := antClient.CompleteStructured(context.Background(), StructuredRequest{
		SchemaName: "check",
		Schema:     schema,
		Messages:   []ChatMessage{{Role: "system", Content: "be brief"}, {Role: "user", Content: "hi"}},
	}, &res); err != nil || !res.OK {
		t.Fatalf("Anthropic structured call failed: err=%v res=%+v", err, res)
	}

	// 3. Google Gemini API (/models/<model>:generateContent).
	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/gemini-2.5-flash-lite:generateContent" || r.Header.Get("x-goog-api-key") != "AIza-test" {
			http.Error(w, "bad gemini request: "+r.URL.Path, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content":      map[string]any{"parts": []map[string]any{{"text": `{"ok":true}`}}},
				"finishReason": "STOP",
			}},
			"usageMetadata": map[string]any{"promptTokenCount": 25, "candidatesTokenCount": 5},
		})
	}))
	t.Cleanup(geminiSrv.Close)

	gemClient := NewLLMClient(LLMConfig{
		APIFormat: APIFormatGemini,
		BaseURL:   geminiSrv.URL + "/v1beta",
		APIKey:    "AIza-test",
		Model:     "gemini-2.5-flash-lite",
	})
	res.OK = false
	if _, err := gemClient.CompleteStructured(context.Background(), StructuredRequest{
		SchemaName: "check",
		Schema:     schema,
		Messages:   []ChatMessage{{Role: "user", Content: "hi"}},
	}, &res); err != nil || !res.OK {
		t.Fatalf("Gemini structured call failed: err=%v res=%+v", err, res)
	}
}
