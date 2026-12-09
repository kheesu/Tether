package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
)

const (
	mcpProtocolVersion = "2024-11-05"
	serverVersion      = "0.1.0"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallResult struct {
	Content []mcpTextContent `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

func mcpTools(worker *Worker) []mcpTool {
	tools := []mcpTool{
		{
			Name:        "local_models",
			Description: "List models available on the configured tailnet LLM server (Basalt/OpenAI-compatible) and show active endpoint config.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name: "local_scan",
			Description: "Map-reduce scan over workspace files/globs using the fast local LLM with strict structured output. " +
				"Reads files directly from disk (saving orchestrator input tokens), filters out irrelevant chunks in parallel, and returns only compact matching JSON.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"files": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Explicit relative file paths to scan.",
					},
					"glob": map[string]any{
						"type":        "string",
						"description": "Recursive glob pattern inside cwd (e.g. 'server/**/*.go').",
					},
					"question": map[string]any{
						"type":        "string",
						"description": "Narrow, factual extraction question to answer per chunk.",
					},
					"fields": map[string]any{
						"type":                 "object",
						"additionalProperties": map[string]any{"type": "string"},
						"description":          "Optional extra string fields (name -> description) to extract for each relevant chunk.",
					},
					"schema": map[string]any{
						"type":        "object",
						"description": "Optional full JSON Schema overriding the default extraction schema (include a boolean 'relevant' property to filter).",
					},
					"chunk_lines": map[string]any{
						"type":        "integer",
						"description": "Lines per chunk (default 250).",
					},
					"max_files": map[string]any{
						"type":        "integer",
						"description": "Cap on matched files (default 200).",
					},
					"max_concurrency": map[string]any{
						"type":        "integer",
						"description": "Parallel local LLM requests (default 4, max 16).",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional workspace root directory (defaults to server cwd).",
					},
				},
				"required": []string{"question"},
			},
		},
		{
			Name: "local_implement",
			Description: "Bounded code implementation worker with strict allowed_files fence, Best-of-N parallel drafting, deterministic verify_cmd execution, " +
				"local stderr repair loop, and automatic rollback if verification never passes. Always write the spec/test contract first and supply a reliable verify_cmd.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"allowed_files": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Exact relative file paths the local model is permitted to create or edit.",
					},
					"context_files": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Read-only reference files (tests, interfaces, types) shown to the local model.",
					},
					"spec": map[string]any{
						"type":        "string",
						"description": "Strict specification: signatures, behavior, edge cases, invariants.",
					},
					"verify_cmd": map[string]any{
						"type":        "string",
						"description": "Shell command executed in cwd that must exit 0 (e.g. 'go test ./pkg -run TestFoo').",
					},
					"best_of_n": map[string]any{
						"type":        "integer",
						"description": "Parallel candidate drafts on round 1 (default 1, max 5). Higher N exploits high tok/s with early exit on first pass.",
					},
					"max_retries": map[string]any{
						"type":        "integer",
						"description": "Local compiler/test stderr repair rounds after initial drafts (default 3, max 8).",
					},
					"verify_timeout_s": map[string]any{
						"type":        "integer",
						"description": "Timeout in seconds for verify_cmd (default 60).",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional workspace root directory.",
					},
				},
				"required": []string{"allowed_files", "spec", "verify_cmd"},
			},
		},
		{
			Name: "local_map_edit",
			Description: "Apply a mechanical code transformation across many files in parallel using a golden before/after example and optional verify_cmd " +
				"(use '{file}' placeholder for per-file checks, or omit '{file}' for a final repo-wide check with rollback on failure).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"files": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Explicit relative file paths to transform.",
					},
					"glob": map[string]any{
						"type":        "string",
						"description": "Recursive glob pattern inside cwd.",
					},
					"instruction": map[string]any{
						"type":        "string",
						"description": "Exact mechanical transformation rule.",
					},
					"example_before": map[string]any{
						"type":        "string",
						"description": "Golden 'before' snippet demonstrating the pattern.",
					},
					"example_after": map[string]any{
						"type":        "string",
						"description": "Golden 'after' snippet demonstrating the desired output.",
					},
					"verify_cmd": map[string]any{
						"type":        "string",
						"description": "Optional verification command. Include '{file}' for per-file validation, or omit for a final whole-repo check.",
					},
					"max_retries": map[string]any{
						"type":        "integer",
						"description": "Per-file retry count on patch/verify error (default 2, max 5).",
					},
					"max_concurrency": map[string]any{
						"type":        "integer",
						"description": "Parallel files processed concurrently (default 4, max 16).",
					},
					"max_files": map[string]any{
						"type":        "integer",
						"description": "Cap on matched files (default 200).",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional workspace root directory.",
					},
				},
				"required": []string{"instruction"},
			},
		},
	}
	if worker != nil && worker.Engine.CanStart() {
		tools = append(tools, mcpTool{
			Name: "local_engine_start",
			Description: "Manually start the tailnet LLM engine using the operator's pre-configured start command and wait until /v1/models is healthy. " +
				"Safe and idempotent (returns immediately if already running). Only call when the engine is stopped and you need local offloading.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		})
	}
	if worker != nil && worker.Engine.CanStop() {
		tools = append(tools, mcpTool{
			Name:        "local_engine_stop",
			Description: "Stop the tailnet LLM engine using the operator's pre-configured stop command to free GPU VRAM.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		})
	}
	return tools
}

func runMCPServer(ctx context.Context, r io.Reader, w io.Writer, worker *Worker) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)

	var writeMu sync.Mutex
	var writeErr error
	writeResp := func(resp rpcResponse) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if writeErr != nil {
			return writeErr
		}
		if err := enc.Encode(resp); err != nil {
			writeErr = err
			return err
		}
		return nil
	}

	var wg sync.WaitGroup
	defer wg.Wait()

	for scanner.Scan() {
		if ctx.Err() != nil {
			return nil
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			if err := writeResp(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			}); err != nil {
				return err
			}
			continue
		}
		if len(req.ID) == 0 || strings.TrimSpace(string(req.ID)) == "null" {
			continue
		}
		if req.Method == "tools/call" {
			wg.Add(1)
			go func(rq rpcRequest) {
				defer wg.Done()
				_ = writeResp(handleMCPRequest(ctx, rq, worker))
			}(req)
			continue
		}
		if err := writeResp(handleMCPRequest(ctx, req, worker)); err != nil {
			return err
		}
	}
	wg.Wait()
	if writeErr != nil {
		return writeErr
	}
	return scanner.Err()
}

func handleMCPRequest(ctx context.Context, req rpcRequest, worker *Worker) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "tailnet-worker",
					"version": serverVersion,
				},
			},
		}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": mcpTools(worker)},
		}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid params: " + err.Error()},
			}
		}
		res, err := dispatchTool(ctx, params.Name, params.Arguments, worker)
		if err != nil {
			msg := err.Error()
			if params.Name != "local_engine_start" && worker != nil && worker.Engine.CanStart() && !isFatalProbeError(err) && isConnUnavailable(err) {
				msg += "\nHint: the tailnet LLM engine appears stopped. Call local_engine_start to start it, or handle this task directly."
			}
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: mcpCallResult{
					Content: []mcpTextContent{{Type: "text", Text: msg}},
					IsError: true,
				},
			}
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: mcpCallResult{
				Content: []mcpTextContent{{Type: "text", Text: string(b)}},
			},
		}
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func dispatchTool(ctx context.Context, name string, rawArgs json.RawMessage, worker *Worker) (any, error) {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage("{}")
	}
	switch name {
	case "local_models":
		models, err := worker.LLM.ListModels(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":           "running",
			"api_format":       worker.LLM.cfg.APIFormat,
			"structured_mode":  worker.LLM.cfg.StructuredMode,
			"base_url":         worker.LLM.cfg.BaseURL,
			"configured_model": worker.LLM.cfg.Model,
			"can_start":        worker.Engine.CanStart(),
			"can_stop":         worker.Engine.CanStop(),
			"models":           models,
		}, nil
	case "local_engine_start":
		return worker.Engine.Start(ctx)
	case "local_engine_stop":
		return worker.Engine.Stop(ctx)
	case "local_scan":
		var in ScanInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		return worker.Scan(ctx, in)
	case "local_implement":
		var in ImplementInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		return worker.Implement(ctx, in)
	case "local_map_edit":
		var in MapEditInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		return worker.MapEdit(ctx, in)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}
