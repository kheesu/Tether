package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultRequestTimeout = 120 * time.Second
)

const (
	APIFormatOpenAI    = "openai"
	APIFormatAnthropic = "anthropic"
	APIFormatGemini    = "gemini"

	StructuredAuto       = "auto"
	StructuredJSONSchema = "json_schema"
	StructuredJSONObject = "json_object"
	StructuredPrompt     = "prompt"
)

// LLMConfig configures any supported LLM inference endpoint (Basalt, vLLM,
// llama-server, Ollama, OpenRouter, Groq, Cerebras, OpenAI, Anthropic, Gemini).
type LLMConfig struct {
	APIFormat      string // "openai" (default), "anthropic", "gemini"
	BaseURL        string
	APIKey         string
	Model          string
	StructuredMode string            // "auto" (default), "json_schema", "json_object", "prompt"
	ExtraHeaders   map[string]string // e.g. OpenRouter HTTP-Referer, X-Title
	Timeout        time.Duration
}

// LLMClient calls local or hosted LLM APIs with structured JSON output.
type LLMClient struct {
	cfg    LLMConfig
	http   *http.Client
	mu     sync.Mutex
	cached string // auto-discovered model id when cfg.Model is empty
	// fallbackMode caches a downgraded OpenAI structured mode when "auto" hits
	// a provider/model that rejects json_schema (or json_object) with 400/422.
	fallbackMode string
}

// Usage tracks token and timing metrics for worker LLM calls.
type Usage struct {
	Calls            int     `json:"calls"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	DurationMS       int64   `json:"duration_ms"`
	TokPerSec        float64 `json:"tok_per_sec,omitempty"`
}

func (u *Usage) Add(other Usage) {
	u.Calls += other.Calls
	u.PromptTokens += other.PromptTokens
	u.CompletionTokens += other.CompletionTokens
	u.DurationMS += other.DurationMS
	if u.DurationMS > 0 && u.CompletionTokens > 0 {
		u.TokPerSec = float64(u.CompletionTokens) / (float64(u.DurationMS) / 1000.0)
	}
}

func NewLLMClient(cfg LLMConfig) *LLMClient {
	cfg.APIFormat = normalizeAPIFormat(cfg.APIFormat)
	cfg.StructuredMode = normalizeStructuredMode(cfg.StructuredMode)
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultRequestTimeout
	}
	return &LLMClient{
		cfg:  cfg,
		http: &http.Client{Timeout: cfg.Timeout},
	}
}

func normalizeAPIFormat(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", APIFormatOpenAI, "openai-compatible", "openrouter":
		return APIFormatOpenAI
	case APIFormatAnthropic, "claude":
		return APIFormatAnthropic
	case APIFormatGemini, "google":
		return APIFormatGemini
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

func normalizeStructuredMode(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", StructuredAuto:
		return StructuredAuto
	case StructuredJSONSchema, StructuredJSONObject, StructuredPrompt:
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return StructuredAuto
	}
}

// ParseExtraHeaders parses either a JSON object `{"Key":"Val"}` or
// newline/semicolon-separated `Key: Value` pairs.
func ParseExtraHeaders(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]string
		if json.Unmarshal([]byte(raw), &m) == nil && len(m) > 0 {
			return m
		}
	}
	out := make(map[string]string)
	for _, line := range strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == ';' }) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *LLMClient) requireBaseURL() error {
	if c.cfg.BaseURL == "" {
		return errors.New("TAILNET_LLM_BASE_URL (or --base-url) is not configured")
	}
	return nil
}

type ModelInfo struct {
	ID      string `json:"id"`
	OwnedBy string `json:"owned_by,omitempty"`
}

// ListModels queries available models for the configured API format.
func (c *LLMClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	if err := c.requireBaseURL(); err != nil {
		return nil, err
	}
	switch c.cfg.APIFormat {
	case APIFormatOpenAI:
		return c.listOpenAIModels(ctx)
	case APIFormatAnthropic:
		return c.listAnthropicModels(ctx)
	case APIFormatGemini:
		return c.listGeminiModels(ctx)
	default:
		return nil, fmt.Errorf("unsupported api_format %q (use openai, anthropic, or gemini)", c.cfg.APIFormat)
	}
}

func (c *LLMClient) listOpenAIModels(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	c.setOpenAIHeaders(req)
	body, err := c.do(req)
	if err != nil {
		return nil, err
	}
	var out struct {
		Data []ModelInfo `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode /models response: %w", err)
	}
	return out.Data, nil
}

func (c *LLMClient) listAnthropicModels(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	c.setAnthropicHeaders(req)
	body, err := c.do(req)
	if err != nil {
		return nil, err
	}
	var out struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode anthropic /models response: %w", err)
	}
	models := make([]ModelInfo, 0, len(out.Data))
	for _, m := range out.Data {
		models = append(models, ModelInfo{ID: m.ID, OwnedBy: "anthropic"})
	}
	return models, nil
}

func (c *LLMClient) listGeminiModels(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	c.setGeminiHeaders(req)
	body, err := c.do(req)
	if err != nil {
		return nil, err
	}
	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode gemini /models response: %w", err)
	}
	models := make([]ModelInfo, 0, len(out.Models))
	for _, m := range out.Models {
		id := strings.TrimPrefix(m.Name, "models/")
		models = append(models, ModelInfo{ID: id, OwnedBy: "google"})
	}
	return models, nil
}

// ResolveModel returns the configured model ID, or queries /models once to
// pick the first available model.
func (c *LLMClient) ResolveModel(ctx context.Context) (string, error) {
	if c.cfg.Model != "" {
		return c.cfg.Model, nil
	}
	c.mu.Lock()
	if c.cached != "" {
		m := c.cached
		c.mu.Unlock()
		return m, nil
	}
	c.mu.Unlock()

	models, err := c.ListModels(ctx)
	if err != nil {
		return "", err
	}
	if len(models) == 0 {
		return "", errors.New("LLM server returned no models from /models; configure TAILNET_LLM_MODEL explicitly")
	}
	c.mu.Lock()
	c.cached = models[0].ID
	c.mu.Unlock()
	return models[0].ID, nil
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type StructuredRequest struct {
	Model       string
	Messages    []ChatMessage
	SchemaName  string
	Schema      map[string]any
	Temperature float64
	MaxTokens   int
}

// CompleteStructured invokes the configured LLM API and unmarshals the
// schema-conforming JSON response into dst.
func (c *LLMClient) CompleteStructured(ctx context.Context, req StructuredRequest, dst any) (Usage, error) {
	if err := c.requireBaseURL(); err != nil {
		return Usage{}, err
	}
	model := req.Model
	if model == "" {
		var err error
		model, err = c.ResolveModel(ctx)
		if err != nil {
			return Usage{}, err
		}
	}
	req.Model = model

	switch c.cfg.APIFormat {
	case APIFormatOpenAI:
		return c.completeOpenAI(ctx, req, dst)
	case APIFormatAnthropic:
		return c.completeAnthropic(ctx, req, dst)
	case APIFormatGemini:
		return c.completeGemini(ctx, req, dst)
	default:
		return Usage{}, fmt.Errorf("unsupported api_format %q (use openai, anthropic, or gemini)", c.cfg.APIFormat)
	}
}

func (c *LLMClient) activeOpenAIMode() string {
	if c.cfg.StructuredMode != StructuredAuto {
		return c.cfg.StructuredMode
	}
	c.mu.Lock()
	fb := c.fallbackMode
	c.mu.Unlock()
	if fb != "" {
		return fb
	}
	return StructuredJSONSchema
}

func (c *LLMClient) completeOpenAI(ctx context.Context, req StructuredRequest, dst any) (Usage, error) {
	mode := c.activeOpenAIMode()
	modes := []string{mode}
	if c.cfg.StructuredMode == StructuredAuto {
		switch mode {
		case StructuredJSONSchema:
			modes = []string{StructuredJSONSchema, StructuredJSONObject, StructuredPrompt}
		case StructuredJSONObject:
			modes = []string{StructuredJSONObject, StructuredPrompt}
		}
	}

	var lastErr error
	for i, m := range modes {
		usage, err := c.callOpenAIMode(ctx, req, m, dst)
		if err == nil {
			if i > 0 && c.cfg.StructuredMode == StructuredAuto {
				c.mu.Lock()
				c.fallbackMode = m
				c.mu.Unlock()
			}
			return usage, nil
		}
		lastErr = err
		var he *HTTPError
		if !errors.As(err, &he) || (he.StatusCode != 400 && he.StatusCode != 422) {
			return usage, err
		}
	}
	return Usage{}, lastErr
}

func (c *LLMClient) callOpenAIMode(ctx context.Context, req StructuredRequest, mode string, dst any) (Usage, error) {
	msgs := req.Messages
	if mode != StructuredJSONSchema {
		msgs = withSchemaInstruction(req.Messages, req.Schema)
	}
	payload := map[string]any{
		"model":       req.Model,
		"messages":    msgs,
		"temperature": req.Temperature,
	}
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	switch mode {
	case StructuredJSONSchema:
		payload["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   req.SchemaName,
				"strict": true,
				"schema": req.Schema,
			},
		}
	case StructuredJSONObject:
		payload["response_format"] = map[string]any{"type": "json_object"}
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return Usage{}, err
	}
	start := time.Now()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+"/chat/completions", bytes.NewReader(rawBody))
	if err != nil {
		return Usage{}, err
	}
	c.setOpenAIHeaders(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")

	body, err := c.do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		return Usage{}, err
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Usage{}, fmt.Errorf("decode chat/completions response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return Usage{}, errors.New("chat/completions returned no choices")
	}

	usage := makeUsage(parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens, elapsed)
	content := extractJSONPayload(parsed.Choices[0].Message.Content)
	if err := json.Unmarshal([]byte(content), dst); err != nil {
		return usage, fmt.Errorf("parse structured JSON output (mode=%s, finish_reason=%q): %w\nraw: %s",
			mode, parsed.Choices[0].FinishReason, err, truncate(content, 400))
	}
	return usage, nil
}

// completeAnthropic uses Anthropic Messages API with a single forced tool_use
// matching req.Schema, guaranteeing schema-valid JSON without brittle parsing.
func (c *LLMClient) completeAnthropic(ctx context.Context, req StructuredRequest, dst any) (Usage, error) {
	var systemParts []string
	var msgs []map[string]any
	for _, m := range req.Messages {
		if m.Role == "system" {
			systemParts = append(systemParts, m.Content)
			continue
		}
		msgs = append(msgs, map[string]any{"role": m.Role, "content": m.Content})
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	toolName := req.SchemaName
	if toolName == "" {
		toolName = "structured_output"
	}
	payload := map[string]any{
		"model":       req.Model,
		"max_tokens":  maxTokens,
		"temperature": req.Temperature,
		"messages":    msgs,
		"tools": []map[string]any{{
			"name":         toolName,
			"description":  "Return the structured JSON result matching this exact schema.",
			"input_schema": req.Schema,
		}},
		"tool_choice": map[string]any{"type": "tool", "name": toolName},
	}
	if len(systemParts) > 0 {
		payload["system"] = strings.Join(systemParts, "\n\n")
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return Usage{}, err
	}
	start := time.Now()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+"/messages", bytes.NewReader(rawBody))
	if err != nil {
		return Usage{}, err
	}
	c.setAnthropicHeaders(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")

	body, err := c.do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		return Usage{}, err
	}

	var parsed struct {
		Content []struct {
			Type  string          `json:"type"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
			Text  string          `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Usage{}, fmt.Errorf("decode anthropic /messages response: %w", err)
	}
	usage := makeUsage(parsed.Usage.InputTokens, parsed.Usage.OutputTokens, elapsed)

	for _, blk := range parsed.Content {
		if blk.Type == "tool_use" && len(blk.Input) > 0 {
			if err := json.Unmarshal(blk.Input, dst); err != nil {
				return usage, fmt.Errorf("parse anthropic tool_use input: %w", err)
			}
			return usage, nil
		}
	}
	// Fallback if a proxy returned plain text JSON instead of tool_use.
	for _, blk := range parsed.Content {
		if blk.Type == "text" && strings.TrimSpace(blk.Text) != "" {
			if err := json.Unmarshal([]byte(extractJSONPayload(blk.Text)), dst); err == nil {
				return usage, nil
			}
		}
	}
	return usage, fmt.Errorf("anthropic /messages returned no tool_use block (stop_reason=%q)", parsed.StopReason)
}

// completeGemini calls Google Gemini's generateContent API with native JSON
// schema output.
func (c *LLMClient) completeGemini(ctx context.Context, req StructuredRequest, dst any) (Usage, error) {
	var systemParts []string
	var contents []map[string]any
	for _, m := range req.Messages {
		if m.Role == "system" {
			systemParts = append(systemParts, m.Content)
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, map[string]any{
			"role":  role,
			"parts": []map[string]any{{"text": m.Content}},
		})
	}
	genCfg := map[string]any{
		"temperature":        req.Temperature,
		"responseMimeType":   "application/json",
		"responseJsonSchema": req.Schema,
	}
	if req.MaxTokens > 0 {
		genCfg["maxOutputTokens"] = req.MaxTokens
	}
	payload := map[string]any{
		"contents":         contents,
		"generationConfig": genCfg,
	}
	if len(systemParts) > 0 {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": strings.Join(systemParts, "\n\n")}},
		}
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return Usage{}, err
	}
	modelPath := strings.TrimPrefix(req.Model, "models/")
	endpoint := fmt.Sprintf("%s/models/%s:generateContent", c.cfg.BaseURL, url.PathEscape(modelPath))

	start := time.Now()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return Usage{}, err
	}
	c.setGeminiHeaders(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")

	body, err := c.do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		return Usage{}, err
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int64 `json:"promptTokenCount"`
			CandidatesTokenCount int64 `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Usage{}, fmt.Errorf("decode gemini generateContent response: %w", err)
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return Usage{}, errors.New("gemini generateContent returned no candidates")
	}
	usage := makeUsage(parsed.UsageMetadata.PromptTokenCount, parsed.UsageMetadata.CandidatesTokenCount, elapsed)
	content := extractJSONPayload(parsed.Candidates[0].Content.Parts[0].Text)
	if err := json.Unmarshal([]byte(content), dst); err != nil {
		return usage, fmt.Errorf("parse gemini JSON output (finish=%q): %w\nraw: %s",
			parsed.Candidates[0].FinishReason, err, truncate(content, 400))
	}
	return usage, nil
}

func makeUsage(in, out int64, elapsed time.Duration) Usage {
	u := Usage{
		Calls:            1,
		PromptTokens:     in,
		CompletionTokens: out,
		DurationMS:       elapsed.Milliseconds(),
	}
	if u.DurationMS > 0 && u.CompletionTokens > 0 {
		u.TokPerSec = float64(u.CompletionTokens) / (float64(u.DurationMS) / 1000.0)
	}
	return u
}

func withSchemaInstruction(msgs []ChatMessage, schema map[string]any) []ChatMessage {
	schemaJSON, _ := json.Marshal(schema)
	inst := "\n\nRespond ONLY with a single raw JSON object (no markdown, no explanation) strictly conforming to this JSON Schema:\n" + string(schemaJSON)
	out := append([]ChatMessage(nil), msgs...)
	for i := range out {
		if out[i].Role == "system" {
			out[i].Content += inst
			return out
		}
	}
	return append([]ChatMessage{{Role: "system", Content: strings.TrimSpace(inst)}}, out...)
}

func (c *LLMClient) do(req *http.Request) ([]byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", c.cfg.BaseURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, formatHTTPError(resp.StatusCode, body)
	}
	return body, nil
}

func (c *LLMClient) setOpenAIHeaders(req *http.Request) {
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	c.setExtraHeaders(req)
}

func (c *LLMClient) setAnthropicHeaders(req *http.Request) {
	if c.cfg.APIKey != "" {
		req.Header.Set("x-api-key", c.cfg.APIKey)
	}
	req.Header.Set("anthropic-version", "2023-06-01")
	c.setExtraHeaders(req)
}

func (c *LLMClient) setGeminiHeaders(req *http.Request) {
	if c.cfg.APIKey != "" {
		req.Header.Set("x-goog-api-key", c.cfg.APIKey)
	}
	c.setExtraHeaders(req)
}

func (c *LLMClient) setExtraHeaders(req *http.Request) {
	for k, v := range c.cfg.ExtraHeaders {
		req.Header.Set(k, v)
	}
}

// HTTPError is returned when the LLM endpoint replies with an HTTP >= 400 status.
type HTTPError struct {
	StatusCode int
	Type       string
	Message    string
}

func (e *HTTPError) Error() string {
	if e.Type != "" {
		return fmt.Sprintf("HTTP %d (%s): %s", e.StatusCode, e.Type, e.Message)
	}
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
}

func formatHTTPError(status int, body []byte) error {
	var apiErr struct {
		Error struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &apiErr) == nil && apiErr.Error.Message != "" {
		typ := apiErr.Error.Type
		if typ == "" {
			typ = apiErr.Error.Status
		}
		return &HTTPError{StatusCode: status, Type: typ, Message: apiErr.Error.Message}
	}
	return &HTTPError{StatusCode: status, Message: truncate(strings.TrimSpace(string(body)), 400)}
}

// extractJSONPayload strips optional <think>...</think> reasoning blocks,
// trims whitespace, removes markdown fences, and slices to the outermost JSON
// object if surrounded by stray text.
func extractJSONPayload(s string) string {
	s = strings.TrimSpace(s)
	// Strip <think>...</think> blocks emitted by reasoning models.
	for {
		start := strings.Index(s, "<think>")
		if start < 0 {
			break
		}
		end := strings.Index(s[start:], "</think>")
		if end < 0 {
			break
		}
		s = strings.TrimSpace(s[:start] + s[start+end+len("</think>"):])
	}
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	// If there is leading/trailing prose outside the JSON object, extract {...}.
	if !strings.HasPrefix(s, "{") && !strings.HasPrefix(s, "[") {
		if first := strings.IndexByte(s, '{'); first >= 0 {
			if last := strings.LastIndexByte(s, '}'); last > first {
				s = s[first : last+1]
			}
		}
	}
	return s
}

func truncate(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	return s[:maxChars] + "...(truncated)"
}
