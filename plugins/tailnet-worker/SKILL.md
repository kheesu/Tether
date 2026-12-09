---
name: tailnet-worker
description: Offload high-volume file scanning, bounded test-verified implementations, and bulk mechanical edits to a fast (~700 tok/s) local tailnet LLM via the tailnet-worker MCP server to save frontier tokens.
---

# Tailnet Worker — Bounded Offloading Protocol

You have access to a **fast, unlimited, but weaker** local model via the `tailnet-worker` MCP tools. Your job is to act as **Architect & Verifier**—provide strict boundaries, file paths, and deterministic verification commands so the local model saves you tokens without introducing bugs.

## Hard Rules

1. **Pass file paths, never paste large files** into tool arguments. The MCP server reads files directly from disk so your context window stays small.
2. **Use `local_scan` before reading many files or bulky logs.** Whenever you need to inspect >5 files, search unfamiliar modules, or sift long logs/outputs, call `local_scan` with a narrow factual `question` (and optional `fields`) first, then `Read` only the matching line ranges.
3. **TDD / Oracle boundary for `local_implement`:**
   - **You write the interface/contract and the test first** (or pick an existing targeted `verify_cmd` like `go test ./pkg -run TestFoo` or `tsc --noEmit`).
   - Never ask the local model to invent both the implementation *and* the test without an existing oracle.
   - Keep `allowed_files` as narrow as possible (ideally 1–2 files).
   - Set `best_of_n: 3` for non-trivial single-file functions to exploit the local model's speed with early exit on first pass.
   - If `local_implement` returns `passed: false` (it rolls back automatically), **take over directly** instead of retrying vaguely.
4. **Use `local_map_edit` for repetitive multi-file transforms** (wrapping strings for i18n, migrating call sites, adding docstrings/boilerplate, updating field names):
   - Always supply a concrete `example_before` and `example_after`.
   - Always supply a `verify_cmd` (use `{file}` for fast per-file checks, or omit `{file}` for a final `go vet ./...` / `tsc --noEmit` gate with automatic rollback).
5. **Never offload** system architecture, subtle concurrency/security fixes, cross-cutting design decisions, or open-ended debugging.
6. **Engine startup (`local_engine_start`, when exposed):** If a tool reports the tailnet LLM engine is stopped/unreachable and you have substantial offloading work ahead (e.g., scanning many files or bulk edits), call `local_engine_start` once and wait for readiness (it triggers an approval prompt in non-auto modes so the user stays in control of GPU VRAM). For tiny one-off tasks, just handle the task yourself instead of booting the engine.
