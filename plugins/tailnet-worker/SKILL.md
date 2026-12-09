---
name: tailnet-worker
description: Opt-in session offloading of high-volume file scanning, bounded test-verified implementations, and bulk mechanical edits to a fast local/external LLM via the tailnet-worker MCP server. Only activate when the user asks to use delegation / tailnet-worker (or invokes /tailnet-worker).
---

# Tailnet Worker — Bounded Offloading Protocol

You have access to a **fast, cheap, but weaker** worker model via the `tailnet-worker` MCP tools. Your job is to act as **Architect & Verifier**—provide strict boundaries, file paths, and deterministic verification commands so the worker model saves frontier tokens without introducing bugs.

## Session Toggle Rules (Opt-In)

- **Off by default:** Do **not** call `tailnet-worker` tools unless the user explicitly opts in during this session (e.g. *"use delegation"*, *"use tailnet-worker"*, *"offload this"*, or `/tailnet-worker`).
- **Stay active once enabled:** After the user enables delegation in a session, apply the rules below for eligible subtasks until they turn it off.
- **Stop immediately when disabled:** If the user says *"don't use delegation"* or *"do this directly"*, stop calling `tailnet-worker` tools for the remainder of the session unless they re-enable it.

## Hard Rules (When Active)

1. **Pass file paths, never paste large files** into tool arguments. The MCP server reads files directly from disk so your context window stays small.
2. **Use `local_scan` before reading many files or bulky logs.** Whenever you need to inspect >5 files, search unfamiliar modules, or sift long logs/outputs, call `local_scan` with a narrow factual `question` (and optional `fields`) first, then `Read` only the matching line ranges.
3. **TDD / Oracle boundary for `local_implement`:**
   - **You write the interface/contract and the test first** (or pick an existing targeted `verify_cmd` like `go test ./pkg -run TestFoo` or `tsc --noEmit`).
   - Never ask the worker model to invent both the implementation *and* the test without an existing oracle.
   - Keep `allowed_files` as narrow as possible (ideally 1–2 files).
   - Set `best_of_n: 3` for non-trivial single-file functions to exploit the worker's speed with early exit on first pass.
   - If `local_implement` returns `passed: false` (it rolls back automatically), **take over directly** instead of retrying vaguely.
4. **Use `local_map_edit` for repetitive multi-file transforms** (wrapping strings for i18n, migrating call sites, adding docstrings/boilerplate, updating field names):
   - Always supply a concrete `example_before` and `example_after`.
   - Always supply a `verify_cmd` (use `{file}` for fast per-file checks, or omit `{file}` for a final `go vet ./...` / `tsc --noEmit` gate with automatic rollback).
5. **Never offload** system architecture, subtle concurrency/security fixes, cross-cutting design decisions, or open-ended debugging.
6. **Engine startup (`local_engine_start`, when exposed):** If a tool reports the worker engine is stopped/unreachable and you have substantial offloading work ahead (e.g., scanning many files or bulk edits), call `local_engine_start` once and wait for readiness (it triggers an approval prompt in non-auto modes so the user stays in control of GPU VRAM). For tiny one-off tasks, just handle the task yourself instead of booting the engine.
