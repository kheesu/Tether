package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	apiFormat := os.Getenv("TAILNET_LLM_API_FORMAT")
	baseURL := os.Getenv("TAILNET_LLM_BASE_URL")
	apiKey := os.Getenv("TAILNET_LLM_API_KEY")
	model := os.Getenv("TAILNET_LLM_MODEL")
	structuredMode := os.Getenv("TAILNET_LLM_STRUCTURED_MODE")
	extraHeadersRaw := os.Getenv("TAILNET_LLM_EXTRA_HEADERS")
	startCmd := os.Getenv("TAILNET_LLM_START_CMD")
	stopCmd := os.Getenv("TAILNET_LLM_STOP_CMD")
	maxConc := envInt("TAILNET_LLM_MAX_CONCURRENCY", defaultMaxConcurrency)
	timeoutS := envInt("TAILNET_LLM_TIMEOUT_S", int(defaultRequestTimeout.Seconds()))
	readyTimeoutS := envInt("TAILNET_LLM_READY_TIMEOUT_S", int(defaultReadyTimeout.Seconds()))

	fs := flag.NewFlagSet("tailnet-worker", flag.ExitOnError)
	fs.StringVar(&apiFormat, "api-format", apiFormat, "API dialect: openai (default), anthropic, or gemini (env: TAILNET_LLM_API_FORMAT)")
	fs.StringVar(&baseURL, "base-url", baseURL, "API base URL (env: TAILNET_LLM_BASE_URL)")
	fs.StringVar(&apiKey, "api-key", apiKey, "Optional API key (env: TAILNET_LLM_API_KEY)")
	fs.StringVar(&model, "model", model, "Model ID (empty = auto-discover first from /models; env: TAILNET_LLM_MODEL)")
	fs.StringVar(&structuredMode, "structured-mode", structuredMode, "OpenAI structured output mode: auto (default), json_schema, json_object, prompt (env: TAILNET_LLM_STRUCTURED_MODE)")
	fs.StringVar(&extraHeadersRaw, "extra-headers", extraHeadersRaw, "Extra HTTP headers as JSON object or 'Key: Value' lines (env: TAILNET_LLM_EXTRA_HEADERS)")
	fs.StringVar(&startCmd, "start-cmd", startCmd, "Pre-configured command to start the engine (env: TAILNET_LLM_START_CMD)")
	fs.StringVar(&stopCmd, "stop-cmd", stopCmd, "Pre-configured command to stop the engine (env: TAILNET_LLM_STOP_CMD)")
	fs.IntVar(&maxConc, "concurrency", maxConc, "Default parallel requests (env: TAILNET_LLM_MAX_CONCURRENCY)")
	fs.IntVar(&timeoutS, "timeout", timeoutS, "Per-request HTTP timeout in seconds (env: TAILNET_LLM_TIMEOUT_S)")
	fs.IntVar(&readyTimeoutS, "ready-timeout", readyTimeoutS, "Seconds to wait for engine readiness after start-cmd (env: TAILNET_LLM_READY_TIMEOUT_S)")
	_ = fs.Parse(os.Args[1:])

	llm := NewLLMClient(LLMConfig{
		APIFormat:      apiFormat,
		BaseURL:        baseURL,
		APIKey:         apiKey,
		Model:          model,
		StructuredMode: structuredMode,
		ExtraHeaders:   ParseExtraHeaders(extraHeadersRaw),
		Timeout:        time.Duration(timeoutS) * time.Second,
	})
	worker := &Worker{
		LLM: llm,
		Engine: NewEngineController(EngineConfig{
			StartCmd:     startCmd,
			StopCmd:      stopCmd,
			ReadyTimeout: time.Duration(readyTimeoutS) * time.Second,
		}, llm),
		MaxConcurrency: maxConc,
	}

	args := fs.Args()
	subcmd := "mcp"
	if len(args) > 0 {
		subcmd = args[0]
		args = args[1:]
	}

	switch subcmd {
	case "mcp":
		if err := runMCPServer(ctx, os.Stdin, os.Stdout, worker); err != nil {
			fmt.Fprintf(os.Stderr, "tailnet-worker mcp error: %v\n", err)
			os.Exit(1)
		}
	case "probe":
		models, err := worker.LLM.ListModels(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "probe failed (%s): %v\n", baseURL, err)
			os.Exit(1)
		}
		printJSON(map[string]any{
			"status":           "running",
			"api_format":       llm.cfg.APIFormat,
			"structured_mode":  llm.cfg.StructuredMode,
			"base_url":         baseURL,
			"configured_model": model,
			"can_start":        worker.Engine.CanStart(),
			"can_stop":         worker.Engine.CanStop(),
			"models":           models,
		})
	case "start":
		res, err := worker.Engine.Start(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "start failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)
	case "stop":
		res, err := worker.Engine.Stop(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "stop failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)
	case "scan":
		sfs := flag.NewFlagSet("scan", flag.ExitOnError)
		var glob, question, cwd string
		var filesCSV string
		var chunkLines int
		sfs.StringVar(&glob, "glob", "", "Recursive glob pattern (e.g. 'server/**/*.go')")
		sfs.StringVar(&filesCSV, "files", "", "Comma-separated file paths")
		sfs.StringVar(&question, "question", "", "Question to answer per chunk")
		sfs.StringVar(&cwd, "cwd", "", "Workspace directory")
		sfs.IntVar(&chunkLines, "chunk-lines", defaultChunkLines, "Lines per chunk")
		_ = sfs.Parse(args)
		res, err := worker.Scan(ctx, ScanInput{
			Cwd:        cwd,
			Files:      splitCSV(filesCSV),
			Glob:       glob,
			Question:   question,
			ChunkLines: chunkLines,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "scan failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)
	case "implement":
		ifs := flag.NewFlagSet("implement", flag.ExitOnError)
		var allowedCSV, contextCSV, spec, verifyCmd, cwd string
		var bestOfN, maxRetries int
		ifs.StringVar(&allowedCSV, "allowed", "", "Comma-separated allowed files")
		ifs.StringVar(&contextCSV, "context", "", "Comma-separated read-only context files")
		ifs.StringVar(&spec, "spec", "", "Implementation specification")
		ifs.StringVar(&verifyCmd, "verify", "", "Verification shell command")
		ifs.StringVar(&cwd, "cwd", "", "Workspace directory")
		ifs.IntVar(&bestOfN, "best-of-n", 1, "Parallel initial candidates (1-5)")
		ifs.IntVar(&maxRetries, "max-retries", 3, "Repair retries after initial drafts")
		_ = ifs.Parse(args)
		res, err := worker.Implement(ctx, ImplementInput{
			Cwd:          cwd,
			AllowedFiles: splitCSV(allowedCSV),
			ContextFiles: splitCSV(contextCSV),
			Spec:         spec,
			VerifyCmd:    verifyCmd,
			BestOfN:      bestOfN,
			MaxRetries:   maxRetries,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "implement failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)
		if !res.Passed {
			os.Exit(1)
		}
	case "map-edit":
		mfs := flag.NewFlagSet("map-edit", flag.ExitOnError)
		var glob, filesCSV, instruction, exBefore, exAfter, verifyCmd, cwd string
		mfs.StringVar(&glob, "glob", "", "Recursive glob pattern")
		mfs.StringVar(&filesCSV, "files", "", "Comma-separated file paths")
		mfs.StringVar(&instruction, "instruction", "", "Mechanical edit rule")
		mfs.StringVar(&exBefore, "example-before", "", "Golden before example")
		mfs.StringVar(&exAfter, "example-after", "", "Golden after example")
		mfs.StringVar(&verifyCmd, "verify", "", "Verification command (optional '{file}' placeholder)")
		mfs.StringVar(&cwd, "cwd", "", "Workspace directory")
		_ = mfs.Parse(args)
		res, err := worker.MapEdit(ctx, MapEditInput{
			Cwd:           cwd,
			Files:         splitCSV(filesCSV),
			Glob:          glob,
			Instruction:   instruction,
			ExampleBefore: exBefore,
			ExampleAfter:  exAfter,
			VerifyCmd:     verifyCmd,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "map-edit failed: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)
	default:
		fmt.Fprintf(os.Stderr, "Usage: tailnet-worker [flags] [mcp|probe|start|stop|scan|implement|map-edit]\n")
		fs.PrintDefaults()
		os.Exit(2)
	}
}

func envInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
