package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	defaultChunkLines     = 250
	defaultChunkOverlap   = 20
	defaultMaxConcurrency = 4
	defaultMaxFileBytes   = 512 << 10
	defaultVerifyTimeout  = 60 * time.Second
	maxDiffBytes          = 24 << 10
	maxVerifyOutputBytes  = 8 << 10
)

var ignoredDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	".next":        true,
	".venv":        true,
	"__pycache__":  true,
}

// Worker runs bounded, schema-enforced local LLM tasks over workspace files.
type Worker struct {
	LLM            *LLMClient
	Engine         *EngineController
	DefaultCwd     string
	MaxConcurrency int
}

func (w *Worker) resolveCwd(cwd string) (string, error) {
	if strings.TrimSpace(cwd) == "" {
		cwd = w.DefaultCwd
	}
	if strings.TrimSpace(cwd) == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("cwd %q: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("cwd %q is not a directory", abs)
	}
	return abs, nil
}

// resolveSafePath resolves rel inside root, rejecting any escape outside root.
func resolveSafePath(root, rel string) (absPath string, normRel string, err error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", "", errors.New("empty file path")
	}
	var candidate string
	if filepath.IsAbs(rel) {
		candidate = filepath.Clean(rel)
	} else {
		candidate = filepath.Join(root, rel)
	}
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", "", err
	}
	r, err := filepath.Rel(root, abs)
	if err != nil {
		return "", "", err
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("path %q escapes workspace root %q", rel, root)
	}
	return abs, filepath.ToSlash(r), nil
}

func (w *Worker) concurrency(requested int) int {
	c := requested
	if c <= 0 {
		c = w.MaxConcurrency
	}
	if c <= 0 {
		c = defaultMaxConcurrency
	}
	if c > 16 {
		c = 16
	}
	return c
}

// expandFiles resolves explicit file paths and/or a recursive glob pattern
// within root, returning deduplicated relative slash paths.
func expandFiles(root string, files []string, glob string, maxFiles int) ([]string, error) {
	if maxFiles <= 0 {
		maxFiles = 200
	}
	seen := make(map[string]bool)
	var out []string
	add := func(rel string) error {
		abs, norm, err := resolveSafePath(root, rel)
		if err != nil {
			return err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return fmt.Errorf("file %q: %w", norm, err)
		}
		if info.IsDir() {
			return nil
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
		return nil
	}

	for _, f := range files {
		if err := add(f); err != nil {
			return nil, err
		}
	}

	if strings.TrimSpace(glob) != "" {
		pat := filepath.ToSlash(strings.TrimSpace(glob))
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root && ignoredDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				return nil
			}
			norm := filepath.ToSlash(rel)
			if matchGlob(pat, norm) {
				if !seen[norm] {
					seen[norm] = true
					out = append(out, norm)
				}
				if len(out) >= maxFiles {
					return fs.SkipAll
				}
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.SkipAll) {
			return nil, err
		}
	}
	slices.Sort(out)
	return out, nil
}

// matchGlob matches slash-separated paths supporting ** recursive segments.
func matchGlob(pattern, path string) bool {
	patParts := strings.Split(pattern, "/")
	pathParts := strings.Split(path, "/")
	return matchSegments(patParts, pathParts)
}

func matchSegments(pat, path []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			pat = pat[1:]
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(path); i++ {
				if matchSegments(pat, path[i:]) {
					return true
				}
			}
			return false
		}
		if len(path) == 0 {
			return false
		}
		ok, err := filepath.Match(pat[0], path[0])
		if err != nil || !ok {
			return false
		}
		pat = pat[1:]
		path = path[1:]
	}
	return len(path) == 0
}

func readTextFile(absPath string, maxBytes int64) (string, bool, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return "", false, err
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return "", false, nil
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", false, err
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return "", false, nil
	}
	return string(data), true, nil
}

type textChunk struct {
	File      string
	StartLine int
	EndLine   int
	Numbered  string
}

func splitChunks(file, content string, chunkLines, overlap int) []textChunk {
	if chunkLines <= 0 {
		chunkLines = defaultChunkLines
	}
	if overlap < 0 || overlap >= chunkLines {
		overlap = defaultChunkOverlap
		if overlap >= chunkLines {
			overlap = 0
		}
	}
	lines := strings.Split(content, "\n")
	if len(lines) == 0 {
		return nil
	}
	step := chunkLines - overlap
	var chunks []textChunk
	for start := 0; start < len(lines); start += step {
		end := min(start+chunkLines, len(lines))
		var b strings.Builder
		for i := start; i < end; i++ {
			fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
		}
		chunks = append(chunks, textChunk{
			File:      file,
			StartLine: start + 1,
			EndLine:   end,
			Numbered:  b.String(),
		})
		if end == len(lines) {
			break
		}
	}
	return chunks
}

// =============================================================================
// Tool 1: local_scan (MinionS / RLM map-reduce over files)
// =============================================================================

type ScanInput struct {
	Cwd            string            `json:"cwd,omitempty"`
	Files          []string          `json:"files,omitempty"`
	Glob           string            `json:"glob,omitempty"`
	Question       string            `json:"question"`
	Fields         map[string]string `json:"fields,omitempty"`
	Schema         map[string]any    `json:"schema,omitempty"`
	ChunkLines     int               `json:"chunk_lines,omitempty"`
	MaxFiles       int               `json:"max_files,omitempty"`
	MaxConcurrency int               `json:"max_concurrency,omitempty"`
}

type ScanMatch struct {
	File      string         `json:"file"`
	StartLine int            `json:"start_line"`
	EndLine   int            `json:"end_line"`
	Data      map[string]any `json:"data"`
}

type ScanOutput struct {
	Matches       []ScanMatch `json:"matches"`
	ScannedFiles  int         `json:"scanned_files"`
	SkippedFiles  []string    `json:"skipped_files,omitempty"`
	ScannedChunks int         `json:"scanned_chunks"`
	MatchedChunks int         `json:"matched_chunks"`
	Errors        []string    `json:"errors,omitempty"`
	LocalUsage    Usage       `json:"local_usage"`
}

func buildScanSchema(in ScanInput) map[string]any {
	if len(in.Schema) > 0 {
		return in.Schema
	}
	props := map[string]any{
		"relevant": map[string]any{
			"type":        "boolean",
			"description": "True if this chunk contains information answering the question.",
		},
		"line_ranges": map[string]any{
			"type":        "array",
			"items":       map[string]any{"type": "string"},
			"description": "Line ranges like '42-68' supporting the answer; empty if not relevant.",
		},
		"symbols": map[string]any{
			"type":        "array",
			"items":       map[string]any{"type": "string"},
			"description": "Relevant function/type/variable names in this chunk.",
		},
		"summary": map[string]any{
			"type":        "string",
			"description": "Concise factual answer extracted from this chunk; empty string if not relevant.",
		},
	}
	req := []string{"relevant", "line_ranges", "symbols", "summary"}
	for k, desc := range in.Fields {
		if k == "relevant" {
			continue
		}
		if _, exists := props[k]; !exists {
			req = append(req, k)
		}
		props[k] = map[string]any{
			"type":        "string",
			"description": desc,
		}
	}
	slices.Sort(req)
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             req,
		"additionalProperties": false,
	}
}

func (w *Worker) Scan(ctx context.Context, in ScanInput) (ScanOutput, error) {
	if strings.TrimSpace(in.Question) == "" {
		return ScanOutput{}, errors.New("question is required")
	}
	if len(in.Files) == 0 && strings.TrimSpace(in.Glob) == "" {
		return ScanOutput{}, errors.New("files or glob is required")
	}
	root, err := w.resolveCwd(in.Cwd)
	if err != nil {
		return ScanOutput{}, err
	}
	files, err := expandFiles(root, in.Files, in.Glob, in.MaxFiles)
	if err != nil {
		return ScanOutput{}, err
	}

	var chunks []textChunk
	var skipped []string
	scannedFiles := 0
	for _, rel := range files {
		abs, _, err := resolveSafePath(root, rel)
		if err != nil {
			continue
		}
		content, ok, err := readTextFile(abs, defaultMaxFileBytes)
		if err != nil || !ok {
			skipped = append(skipped, rel)
			continue
		}
		scannedFiles++
		chunks = append(chunks, splitChunks(rel, content, in.ChunkLines, defaultChunkOverlap)...)
	}

	out := ScanOutput{
		Matches:       []ScanMatch{},
		ScannedFiles:  scannedFiles,
		SkippedFiles:  skipped,
		ScannedChunks: len(chunks),
	}
	if len(chunks) == 0 {
		return out, nil
	}

	schema := buildScanSchema(in)
	conc := w.concurrency(in.MaxConcurrency)
	sem := make(chan struct{}, conc)

	type chunkResult struct {
		match *ScanMatch
		usage Usage
		err   string
	}
	results := make([]chunkResult, len(chunks))

	var wg sync.WaitGroup
	for i, ch := range chunks {
		wg.Add(1)
		go func(idx int, c textChunk) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx].err = ctx.Err().Error()
				return
			}

			var data map[string]any
			usage, err := w.LLM.CompleteStructured(ctx, StructuredRequest{
				SchemaName:  "chunk_scan_result",
				Schema:      schema,
				Temperature: 0.0,
				MaxTokens:   1024,
				Messages: []ChatMessage{
					{
						Role: "system",
						Content: "You are a strict code/log scanner. Inspect ONLY the provided numbered chunk. " +
							"Never invent facts outside the chunk. Set relevant=false if the chunk does not address the question. " +
							"Return valid JSON matching the schema.",
					},
					{
						Role: "user",
						Content: fmt.Sprintf("Question: %s\n\nFile: %s (lines %d-%d)\n```\n%s```",
							in.Question, c.File, c.StartLine, c.EndLine, c.Numbered),
					},
				},
			}, &data)
			results[idx].usage = usage
			if err != nil {
				results[idx].err = fmt.Sprintf("%s:%d-%d: %v", c.File, c.StartLine, c.EndLine, err)
				return
			}
			if rel, ok := data["relevant"].(bool); ok && !rel {
				return
			}
			delete(data, "relevant")
			results[idx].match = &ScanMatch{
				File:      c.File,
				StartLine: c.StartLine,
				EndLine:   c.EndLine,
				Data:      data,
			}
		}(i, ch)
	}
	wg.Wait()

	for _, r := range results {
		out.LocalUsage.Add(r.usage)
		if r.err != "" {
			out.Errors = append(out.Errors, r.err)
		}
		if r.match != nil {
			out.Matches = append(out.Matches, *r.match)
		}
	}
	out.MatchedChunks = len(out.Matches)
	return out, nil
}

// =============================================================================
// Structured Edit Plan, Scope Fence, Snapshot & Rollback
// =============================================================================

type fileEdit struct {
	File    string `json:"file"`
	Mode    string `json:"mode"` // "replace" or "write_full"
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
}

type editPlan struct {
	Edits []fileEdit `json:"edits"`
	Notes string     `json:"notes"`
}

func editPlanSchema(allowedFiles []string) map[string]any {
	fileProp := map[string]any{
		"type":        "string",
		"description": "Relative path of the file to edit.",
	}
	if len(allowedFiles) > 0 {
		fileProp["enum"] = allowedFiles
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"edits": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"file": fileProp,
						"mode": map[string]any{
							"type":        "string",
							"enum":        []string{"replace", "write_full"},
							"description": "Use 'replace' for exact substring replacement or 'write_full' to write the entire file.",
						},
						"old_text": map[string]any{
							"type":        "string",
							"description": "Exact existing text to replace (must match uniquely when mode='replace'; empty string when mode='write_full').",
						},
						"new_text": map[string]any{
							"type":        "string",
							"description": "Replacement text (or full file content when mode='write_full').",
						},
					},
					"required":             []string{"file", "mode", "old_text", "new_text"},
					"additionalProperties": false,
				},
			},
			"notes": map[string]any{
				"type":        "string",
				"description": "Short summary of changes made.",
			},
		},
		"required":             []string{"edits", "notes"},
		"additionalProperties": false,
	}
}

type fileSnapshot struct {
	absPath string
	existed bool
	data    []byte
	perm    os.FileMode
}

type workspaceSnapshot struct {
	files map[string]fileSnapshot
}

func takeSnapshot(root string, relFiles []string) (*workspaceSnapshot, error) {
	snap := &workspaceSnapshot{files: make(map[string]fileSnapshot, len(relFiles))}
	for _, rel := range relFiles {
		abs, norm, err := resolveSafePath(root, rel)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if errors.Is(err, os.ErrNotExist) {
			snap.files[norm] = fileSnapshot{absPath: abs, existed: false, perm: 0o644}
			continue
		}
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		snap.files[norm] = fileSnapshot{absPath: abs, existed: true, data: data, perm: info.Mode().Perm()}
	}
	return snap, nil
}

func (s *workspaceSnapshot) Restore() error {
	var errs []error
	for _, f := range s.files {
		if !f.existed {
			if err := os.Remove(f.absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		if err := os.WriteFile(f.absPath, f.data, f.perm); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// applyEditsToMemory validates every edit against allowedSet and applies them
// in-memory onto a copy of snap before touching disk.
func applyEditsToMemory(root string, snap *workspaceSnapshot, allowedSet map[string]bool, edits []fileEdit) (map[string][]byte, error) {
	if len(edits) == 0 {
		return nil, errors.New("model returned 0 edits")
	}
	buffers := make(map[string]string, len(snap.files))
	for norm, f := range snap.files {
		if f.existed {
			buffers[norm] = string(f.data)
		}
	}
	touched := make(map[string]bool)
	for i, e := range edits {
		_, norm, err := resolveSafePath(root, e.File)
		if err != nil {
			return nil, fmt.Errorf("edit[%d]: %w", i, err)
		}
		if !allowedSet[norm] {
			return nil, fmt.Errorf("edit[%d]: file %q is outside allowed_files", i, norm)
		}
		switch e.Mode {
		case "write_full":
			buffers[norm] = e.NewText
			touched[norm] = true
		case "replace":
			cur, ok := buffers[norm]
			if !ok {
				return nil, fmt.Errorf("edit[%d]: file %q does not exist yet; use mode='write_full'", i, norm)
			}
			if e.OldText == "" {
				return nil, fmt.Errorf("edit[%d]: old_text must be non-empty when mode='replace'", i)
			}
			count := strings.Count(cur, e.OldText)
			if count == 0 {
				return nil, fmt.Errorf("edit[%d]: old_text not found in %q", i, norm)
			}
			if count > 1 {
				return nil, fmt.Errorf("edit[%d]: old_text matched %d times in %q; provide more surrounding context", i, count, norm)
			}
			buffers[norm] = strings.Replace(cur, e.OldText, e.NewText, 1)
			touched[norm] = true
		default:
			return nil, fmt.Errorf("edit[%d]: invalid mode %q", i, e.Mode)
		}
	}
	out := make(map[string][]byte, len(touched))
	for norm := range touched {
		out[norm] = []byte(buffers[norm])
	}
	return out, nil
}

func writeBuffersToDisk(snap *workspaceSnapshot, buffers map[string][]byte) error {
	for norm, data := range buffers {
		f := snap.files[norm]
		if err := os.MkdirAll(filepath.Dir(f.absPath), 0o755); err != nil {
			return err
		}
		perm := f.perm
		if perm == 0 {
			perm = 0o644
		}
		if err := os.WriteFile(f.absPath, data, perm); err != nil {
			return err
		}
	}
	return nil
}

func runVerifyCommand(ctx context.Context, cwd, command string, timeout time.Duration) (bool, string) {
	if timeout <= 0 {
		timeout = defaultVerifyTimeout
	}
	vctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(vctx, "sh", "-c", command)
	cmd.Dir = cwd
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	output := strings.TrimSpace(buf.String())
	if len(output) > maxVerifyOutputBytes {
		output = output[:maxVerifyOutputBytes] + "\n...(verify output truncated)"
	}
	if err != nil {
		if vctx.Err() == context.DeadlineExceeded {
			return false, fmt.Sprintf("verify_cmd timed out after %s\n%s", timeout, output)
		}
		if output == "" {
			output = err.Error()
		}
		return false, output
	}
	return true, output
}

func computeDiff(ctx context.Context, root string, snap *workspaceSnapshot, touched []string) string {
	args := append([]string{"diff", "--"}, touched...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	if out, err := cmd.Output(); err == nil && len(bytes.TrimSpace(out)) > 0 {
		s := string(out)
		if len(s) > maxDiffBytes {
			return s[:maxDiffBytes] + "\n...(diff truncated)"
		}
		return s
	}
	// Fallback when not in a git repo or for newly created untracked files.
	var b strings.Builder
	slices.Sort(touched)
	for _, norm := range touched {
		f := snap.files[norm]
		cur, _ := os.ReadFile(f.absPath)
		if !f.existed {
			fmt.Fprintf(&b, "+++ %s (new file, %d bytes)\n%s\n", norm, len(cur), truncate(string(cur), 2000))
		} else {
			fmt.Fprintf(&b, "--- %s (%d bytes -> %d bytes)\n", norm, len(f.data), len(cur))
		}
	}
	return truncate(b.String(), maxDiffBytes)
}

// =============================================================================
// Tool 2: local_implement (Bounded Generate -> Verify -> Repair / Best-of-N)
// =============================================================================

type ImplementInput struct {
	Cwd            string   `json:"cwd,omitempty"`
	AllowedFiles   []string `json:"allowed_files"`
	ContextFiles   []string `json:"context_files,omitempty"`
	Spec           string   `json:"spec"`
	VerifyCmd      string   `json:"verify_cmd"`
	BestOfN        int      `json:"best_of_n,omitempty"`
	MaxRetries     int      `json:"max_retries,omitempty"`
	VerifyTimeoutS int      `json:"verify_timeout_s,omitempty"`
}

type ImplementOutput struct {
	Passed       bool     `json:"passed"`
	RolledBack   bool     `json:"rolled_back,omitempty"`
	Attempts     int      `json:"attempts"`
	EditedFiles  []string `json:"edited_files,omitempty"`
	Notes        string   `json:"notes,omitempty"`
	VerifyOutput string   `json:"verify_output,omitempty"`
	Diff         string   `json:"diff,omitempty"`
	LastError    string   `json:"last_error,omitempty"`
	LocalUsage   Usage    `json:"local_usage"`
}

func (w *Worker) Implement(ctx context.Context, in ImplementInput) (ImplementOutput, error) {
	if len(in.AllowedFiles) == 0 {
		return ImplementOutput{}, errors.New("allowed_files is required")
	}
	if strings.TrimSpace(in.Spec) == "" {
		return ImplementOutput{}, errors.New("spec is required")
	}
	if strings.TrimSpace(in.VerifyCmd) == "" {
		return ImplementOutput{}, errors.New("verify_cmd is required (deterministic oracle prevents silent hallucinations)")
	}
	root, err := w.resolveCwd(in.Cwd)
	if err != nil {
		return ImplementOutput{}, err
	}

	bestOfN := in.BestOfN
	if bestOfN <= 0 {
		bestOfN = 1
	}
	if bestOfN > 5 {
		bestOfN = 5
	}
	maxRetries := in.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	if maxRetries > 8 {
		maxRetries = 8
	}
	verifyTimeout := defaultVerifyTimeout
	if in.VerifyTimeoutS > 0 {
		verifyTimeout = time.Duration(in.VerifyTimeoutS) * time.Second
	}

	allowedSet := make(map[string]bool, len(in.AllowedFiles))
	allowedNorm := make([]string, 0, len(in.AllowedFiles))
	for _, f := range in.AllowedFiles {
		_, norm, err := resolveSafePath(root, f)
		if err != nil {
			return ImplementOutput{}, fmt.Errorf("allowed_files: %w", err)
		}
		if !allowedSet[norm] {
			allowedSet[norm] = true
			allowedNorm = append(allowedNorm, norm)
		}
	}
	slices.Sort(allowedNorm)

	snap, err := takeSnapshot(root, allowedNorm)
	if err != nil {
		return ImplementOutput{}, err
	}

	basePrompt, err := buildImplementPrompt(root, snap, allowedNorm, in.ContextFiles, in.Spec, in.VerifyCmd)
	if err != nil {
		return ImplementOutput{}, err
	}
	schema := editPlanSchema(allowedNorm)

	var totalUsage Usage
	attempts := 0

	systemMsg := ChatMessage{
		Role: "system",
		Content: "You are a strict code implementation worker. Edit ONLY files in allowed_files. " +
			"Follow the specification exactly. Prefer mode='replace' with exact unique old_text; " +
			"use mode='write_full' only for new or very small files. Output valid JSON matching the schema.",
	}

	// Phase 1: Initial generation (Best-of-N in parallel when best_of_n > 1).
	type draftResult struct {
		plan  editPlan
		usage Usage
		err   error
	}
	drafts := make([]draftResult, bestOfN)
	temp := 0.1
	if bestOfN > 1 {
		temp = 0.45
	}
	var wg sync.WaitGroup
	for i := 0; i < bestOfN; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var plan editPlan
			u, err := w.LLM.CompleteStructured(ctx, StructuredRequest{
				SchemaName:  "code_edit_plan",
				Schema:      schema,
				Temperature: temp,
				MaxTokens:   4096,
				Messages:    []ChatMessage{systemMsg, {Role: "user", Content: basePrompt}},
			}, &plan)
			drafts[idx] = draftResult{plan: plan, usage: u, err: err}
		}(i)
	}
	wg.Wait()

	var bestFailedPlan *editPlan
	var bestFailedErr string
	bestScore := -1 // 0 = LLM/JSON error, 1 = patch error, 2 = verify_cmd failed

	tryPlan := func(plan editPlan) (bool, []string, string, error) {
		buffers, err := applyEditsToMemory(root, snap, allowedSet, plan.Edits)
		if err != nil {
			return false, nil, "", err
		}
		if err := snap.Restore(); err != nil {
			return false, nil, "", err
		}
		if err := writeBuffersToDisk(snap, buffers); err != nil {
			_ = snap.Restore()
			return false, nil, "", err
		}
		ok, verifyOut := runVerifyCommand(ctx, root, in.VerifyCmd, verifyTimeout)
		edited := make([]string, 0, len(buffers))
		for k := range buffers {
			edited = append(edited, k)
		}
		slices.Sort(edited)
		return ok, edited, verifyOut, nil
	}

	for _, d := range drafts {
		totalUsage.Add(d.usage)
		attempts++
		if d.err != nil {
			if bestScore < 0 {
				bestScore = 0
				bestFailedErr = d.err.Error()
			}
			continue
		}
		ok, edited, verifyOut, applyErr := tryPlan(d.plan)
		if applyErr != nil {
			if bestScore < 1 {
				bestScore = 1
				p := d.plan
				bestFailedPlan = &p
				bestFailedErr = "patch apply error: " + applyErr.Error()
			}
			continue
		}
		if ok {
			return ImplementOutput{
				Passed:       true,
				Attempts:     attempts,
				EditedFiles:  edited,
				Notes:        d.plan.Notes,
				VerifyOutput: verifyOut,
				Diff:         computeDiff(ctx, root, snap, edited),
				LocalUsage:   totalUsage,
			}, nil
		}
		if bestScore < 2 {
			bestScore = 2
			p := d.plan
			bestFailedPlan = &p
			bestFailedErr = "verify_cmd failed:\n" + verifyOut
		}
	}

	// Phase 2: Deterministic feedback repair loop.
	for retry := 0; retry < maxRetries; retry++ {
		if ctx.Err() != nil {
			break
		}
		var prevJSON string
		if bestFailedPlan != nil {
			b, _ := json.Marshal(bestFailedPlan)
			prevJSON = truncate(string(b), 4000)
		}
		repairPrompt := fmt.Sprintf(
			"%s\n\nPrevious attempt failed.\nPrevious edits JSON:\n%s\n\nExact error / verify output:\n```\n%s\n```\n\n"+
				"Fix the error cleanly. Produce a complete set of edits against the ORIGINAL files shown above.",
			basePrompt, prevJSON, bestFailedErr,
		)

		var plan editPlan
		u, err := w.LLM.CompleteStructured(ctx, StructuredRequest{
			SchemaName:  "code_edit_plan",
			Schema:      schema,
			Temperature: 0.15,
			MaxTokens:   4096,
			Messages:    []ChatMessage{systemMsg, {Role: "user", Content: repairPrompt}},
		}, &plan)
		totalUsage.Add(u)
		attempts++
		if err != nil {
			bestFailedErr = err.Error()
			continue
		}
		ok, edited, verifyOut, applyErr := tryPlan(plan)
		if applyErr != nil {
			p := plan
			bestFailedPlan = &p
			bestFailedErr = "patch apply error: " + applyErr.Error()
			continue
		}
		if ok {
			return ImplementOutput{
				Passed:       true,
				Attempts:     attempts,
				EditedFiles:  edited,
				Notes:        plan.Notes,
				VerifyOutput: verifyOut,
				Diff:         computeDiff(ctx, root, snap, edited),
				LocalUsage:   totalUsage,
			}, nil
		}
		p := plan
		bestFailedPlan = &p
		bestFailedErr = "verify_cmd failed:\n" + verifyOut
	}

	// Exhausted retries: leave workspace completely clean.
	_ = snap.Restore()
	return ImplementOutput{
		Passed:     false,
		RolledBack: true,
		Attempts:   attempts,
		LastError:  bestFailedErr,
		LocalUsage: totalUsage,
	}, nil
}

func buildImplementPrompt(root string, snap *workspaceSnapshot, allowedNorm, contextFiles []string, spec, verifyCmd string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "## Specification\n%s\n\n", spec)
	fmt.Fprintf(&b, "## Verification Command\n`%s`\n\n", verifyCmd)
	fmt.Fprintf(&b, "## Allowed Files (editable)\n")
	for _, norm := range allowedNorm {
		f := snap.files[norm]
		if !f.existed {
			fmt.Fprintf(&b, "### %s (NEW FILE)\n\n", norm)
			continue
		}
		fmt.Fprintf(&b, "### %s\n```\n%s\n```\n\n", norm, string(f.data))
	}
	if len(contextFiles) > 0 {
		fmt.Fprintf(&b, "## Context Files (READ-ONLY — DO NOT EDIT)\n")
		for _, cf := range contextFiles {
			abs, norm, err := resolveSafePath(root, cf)
			if err != nil {
				return "", fmt.Errorf("context_files: %w", err)
			}
			content, ok, err := readTextFile(abs, defaultMaxFileBytes)
			if err != nil {
				return "", fmt.Errorf("context_files %q: %w", norm, err)
			}
			if !ok {
				continue
			}
			fmt.Fprintf(&b, "### %s\n```\n%s\n```\n\n", norm, content)
		}
	}
	return b.String(), nil
}

// =============================================================================
// Tool 3: local_map_edit (Few-Shot Bulk Mechanical Fan-Out)
// =============================================================================

type MapEditInput struct {
	Cwd            string   `json:"cwd,omitempty"`
	Files          []string `json:"files,omitempty"`
	Glob           string   `json:"glob,omitempty"`
	Instruction    string   `json:"instruction"`
	ExampleBefore  string   `json:"example_before,omitempty"`
	ExampleAfter   string   `json:"example_after,omitempty"`
	VerifyCmd      string   `json:"verify_cmd,omitempty"`
	MaxRetries     int      `json:"max_retries,omitempty"`
	MaxConcurrency int      `json:"max_concurrency,omitempty"`
	MaxFiles       int      `json:"max_files,omitempty"`
}

type MapEditFailure struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

type MapEditOutput struct {
	Succeeded    []string         `json:"succeeded"`
	Skipped      []string         `json:"skipped,omitempty"`
	Failed       []MapEditFailure `json:"failed,omitempty"`
	VerifyPassed *bool            `json:"verify_passed,omitempty"`
	VerifyOutput string           `json:"verify_output,omitempty"`
	RolledBack   bool             `json:"rolled_back,omitempty"`
	LocalUsage   Usage            `json:"local_usage"`
}

type singleFileMapPlan struct {
	Changed bool       `json:"changed"`
	Edits   []fileEdit `json:"edits"`
}

func mapEditSchema(file string) map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"changed": map[string]any{
				"type":        "boolean",
				"description": "True if this file needs edits under the rule; false if no changes are needed.",
			},
			"edits": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"file":     map[string]any{"type": "string", "enum": []string{file}},
						"mode":     map[string]any{"type": "string", "enum": []string{"replace", "write_full"}},
						"old_text": map[string]any{"type": "string"},
						"new_text": map[string]any{"type": "string"},
					},
					"required":             []string{"file", "mode", "old_text", "new_text"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"changed", "edits"},
		"additionalProperties": false,
	}
}

func (w *Worker) MapEdit(ctx context.Context, in MapEditInput) (MapEditOutput, error) {
	if strings.TrimSpace(in.Instruction) == "" {
		return MapEditOutput{}, errors.New("instruction is required")
	}
	if len(in.Files) == 0 && strings.TrimSpace(in.Glob) == "" {
		return MapEditOutput{}, errors.New("files or glob is required")
	}
	root, err := w.resolveCwd(in.Cwd)
	if err != nil {
		return MapEditOutput{}, err
	}
	files, err := expandFiles(root, in.Files, in.Glob, in.MaxFiles)
	if err != nil {
		return MapEditOutput{}, err
	}

	out := MapEditOutput{
		Succeeded: []string{},
	}
	if len(files) == 0 {
		return out, nil
	}

	globalSnap, err := takeSnapshot(root, files)
	if err != nil {
		return MapEditOutput{}, err
	}

	maxRetries := in.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 2
	}
	if maxRetries > 5 {
		maxRetries = 5
	}
	perFileVerify := strings.Contains(in.VerifyCmd, "{file}")
	conc := w.concurrency(in.MaxConcurrency)
	sem := make(chan struct{}, conc)

	type fileOutcome struct {
		file    string
		status  string // "ok", "skipped", "failed"
		errMsg  string
		usage   Usage
	}
	outcomes := make([]fileOutcome, len(files))

	var wg sync.WaitGroup
	for i, rel := range files {
		wg.Add(1)
		go func(idx int, norm string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				outcomes[idx] = fileOutcome{file: norm, status: "failed", errMsg: ctx.Err().Error()}
				return
			}

			snapFile := globalSnap.files[norm]
			if !snapFile.existed || bytes.IndexByte(snapFile.data, 0) >= 0 || !utf8.Valid(snapFile.data) || int64(len(snapFile.data)) > defaultMaxFileBytes {
				outcomes[idx] = fileOutcome{file: norm, status: "skipped"}
				return
			}

			oneSnap := &workspaceSnapshot{files: map[string]fileSnapshot{norm: snapFile}}
			allowed := map[string]bool{norm: true}
			schema := mapEditSchema(norm)

			var promptBuf strings.Builder
			fmt.Fprintf(&promptBuf, "Apply this mechanical rule to `%s`:\n%s\n\n", norm, in.Instruction)
			if in.ExampleBefore != "" || in.ExampleAfter != "" {
				fmt.Fprintf(&promptBuf, "Golden Example:\nBefore:\n```\n%s\n```\nAfter:\n```\n%s\n```\n\n", in.ExampleBefore, in.ExampleAfter)
			}
			fmt.Fprintf(&promptBuf, "Target File `%s`:\n```\n%s\n```\n", norm, string(snapFile.data))
			basePrompt := promptBuf.String()

			sysMsg := ChatMessage{
				Role: "system",
				Content: "You apply mechanical code transformations strictly following the rule and example. " +
					"Do not make unrelated changes. If the file needs no changes, set changed=false and edits=[]. " +
					"Return valid JSON matching the schema.",
			}

			var uTotal Usage
			var lastErr string
			for attempt := 0; attempt <= maxRetries; attempt++ {
				prompt := basePrompt
				if lastErr != "" {
					prompt += fmt.Sprintf("\nPrevious attempt failed:\n%s\nFix and retry against the original file above.", lastErr)
				}
				var plan singleFileMapPlan
				u, err := w.LLM.CompleteStructured(ctx, StructuredRequest{
					SchemaName:  "map_edit_plan",
					Schema:      schema,
					Temperature: 0.0,
					MaxTokens:   4096,
					Messages:    []ChatMessage{sysMsg, {Role: "user", Content: prompt}},
				}, &plan)
				uTotal.Add(u)
				if err != nil {
					lastErr = err.Error()
					continue
				}
				if !plan.Changed || len(plan.Edits) == 0 {
					outcomes[idx] = fileOutcome{file: norm, status: "skipped", usage: uTotal}
					return
				}
				buffers, err := applyEditsToMemory(root, oneSnap, allowed, plan.Edits)
				if err != nil {
					lastErr = "patch apply error: " + err.Error()
					continue
				}
				if err := writeBuffersToDisk(oneSnap, buffers); err != nil {
					_ = oneSnap.Restore()
					lastErr = err.Error()
					continue
				}
				if perFileVerify {
					cmdStr := strings.ReplaceAll(in.VerifyCmd, "{file}", shellQuote(norm))
					ok, vout := runVerifyCommand(ctx, root, cmdStr, defaultVerifyTimeout)
					if !ok {
						_ = oneSnap.Restore()
						lastErr = "verify failed:\n" + vout
						continue
					}
				}
				outcomes[idx] = fileOutcome{file: norm, status: "ok", usage: uTotal}
				return
			}
			_ = oneSnap.Restore()
			outcomes[idx] = fileOutcome{file: norm, status: "failed", errMsg: lastErr, usage: uTotal}
		}(i, rel)
	}
	wg.Wait()

	for _, o := range outcomes {
		out.LocalUsage.Add(o.usage)
		switch o.status {
		case "ok":
			out.Succeeded = append(out.Succeeded, o.file)
		case "skipped":
			out.Skipped = append(out.Skipped, o.file)
		default:
			out.Failed = append(out.Failed, MapEditFailure{File: o.file, Error: o.errMsg})
		}
	}

	// Global verification command (when verify_cmd has no {file} placeholder).
	if strings.TrimSpace(in.VerifyCmd) != "" && !perFileVerify && len(out.Succeeded) > 0 {
		ok, vout := runVerifyCommand(ctx, root, in.VerifyCmd, defaultVerifyTimeout)
		out.VerifyPassed = &ok
		out.VerifyOutput = vout
		if !ok {
			_ = globalSnap.Restore()
			out.RolledBack = true
		}
	}

	return out, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
