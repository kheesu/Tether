package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const defaultReadyTimeout = 90 * time.Second

// EngineConfig configures owner-defined lifecycle commands for the tailnet LLM
// engine (e.g. `ssh hsutop "systemctl --user start basalt"`). Commands come
// strictly from operator config/env — never from LLM tool arguments.
type EngineConfig struct {
	StartCmd     string
	StopCmd      string
	ReadyTimeout time.Duration
	PollInterval time.Duration
}

type EngineController struct {
	cfg EngineConfig
	llm *LLMClient
	mu  sync.Mutex
}

func NewEngineController(cfg EngineConfig, llm *LLMClient) *EngineController {
	if cfg.ReadyTimeout <= 0 {
		cfg.ReadyTimeout = defaultReadyTimeout
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	return &EngineController{cfg: cfg, llm: llm}
}

func (e *EngineController) CanStart() bool {
	return e != nil && strings.TrimSpace(e.cfg.StartCmd) != ""
}

func (e *EngineController) CanStop() bool {
	return e != nil && strings.TrimSpace(e.cfg.StopCmd) != ""
}

type EngineStartOutput struct {
	Status     string      `json:"status"` // "already_running" or "started"
	StartupMS  int64       `json:"startup_ms,omitempty"`
	CmdOutput  string      `json:"cmd_output,omitempty"`
	Models     []ModelInfo `json:"models"`
}

type EngineStopOutput struct {
	Status    string `json:"status"`
	CmdOutput string `json:"cmd_output,omitempty"`
}

// Start idempotently ensures the tailnet LLM engine is up:
// 1. Probes /models first; if already healthy, returns immediately.
// 2. Runs the pre-configured StartCmd.
// 3. Polls /models until ready (failing fast on 401/403 auth/host errors).
func (e *EngineController) Start(ctx context.Context) (EngineStartOutput, error) {
	if !e.CanStart() {
		return EngineStartOutput{}, errors.New("engine start is not configured (set TAILNET_LLM_START_CMD)")
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	if models, err := e.llm.ListModels(ctx); err == nil {
		return EngineStartOutput{
			Status: "already_running",
			Models: models,
		}, nil
	} else if isFatalProbeError(err) {
		return EngineStartOutput{}, fmt.Errorf("engine is reachable but rejected probe: %w", err)
	}

	start := time.Now()
	cmdOut, err := runLifecycleCommand(ctx, e.cfg.StartCmd, e.cfg.ReadyTimeout)
	if err != nil {
		return EngineStartOutput{}, fmt.Errorf("start command failed: %w\noutput: %s", err, cmdOut)
	}

	deadline := time.Now().Add(e.cfg.ReadyTimeout)
	var lastErr error
	for {
		models, err := e.llm.ListModels(ctx)
		if err == nil {
			return EngineStartOutput{
				Status:    "started",
				StartupMS: time.Since(start).Milliseconds(),
				CmdOutput: cmdOut,
				Models:    models,
			}, nil
		}
		if isFatalProbeError(err) {
			return EngineStartOutput{}, fmt.Errorf("engine started but rejected probe: %w", err)
		}
		lastErr = err
		if time.Now().After(deadline) {
			return EngineStartOutput{}, fmt.Errorf("timed out after %s waiting for engine at %s to become ready (last error: %v)",
				e.cfg.ReadyTimeout, e.llm.cfg.BaseURL, lastErr)
		}
		select {
		case <-ctx.Done():
			return EngineStartOutput{}, ctx.Err()
		case <-time.After(e.cfg.PollInterval):
		}
	}
}

// Stop runs the pre-configured StopCmd.
func (e *EngineController) Stop(ctx context.Context) (EngineStopOutput, error) {
	if !e.CanStop() {
		return EngineStopOutput{}, errors.New("engine stop is not configured (set TAILNET_LLM_STOP_CMD)")
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	cmdOut, err := runLifecycleCommand(ctx, e.cfg.StopCmd, 30*time.Second)
	if err != nil {
		return EngineStopOutput{}, fmt.Errorf("stop command failed: %w\noutput: %s", err, cmdOut)
	}
	return EngineStopOutput{
		Status:    "stopped",
		CmdOutput: cmdOut,
	}, nil
}

// isFatalProbeError returns true for errors that mean the HTTP server is
// already up and rejecting us (401/403/404), so polling won't help.
func isFatalProbeError(err error) bool {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.StatusCode == 401 || he.StatusCode == 403 || he.StatusCode == 404
	}
	return false
}

// isConnUnavailable reports whether err looks like the remote engine isn't
// listening yet (connection refused / 503 / dial error).
func isConnUnavailable(err error) bool {
	if err == nil {
		return false
	}
	var he *HTTPError
	if errors.As(err, &he) {
		return he.StatusCode == 502 || he.StatusCode == 503
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection refused") ||
		strings.Contains(s, "connect to") ||
		strings.Contains(s, "no such host") ||
		strings.Contains(s, "eof")
}

func runLifecycleCommand(ctx context.Context, command string, timeout time.Duration) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "sh", "-c", command)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return truncate(strings.TrimSpace(buf.String()), 4000), err
}
