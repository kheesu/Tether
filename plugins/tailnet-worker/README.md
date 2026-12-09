# `tailnet-worker` Modular Plugin

A self-contained, zero-dependency Go MCP server & CLI that lets a frontier orchestrator (Claude Opus, Codex, Antigravity) offload high-volume, bounded work to a fast/cheap LLM—either **self-hosted on your tailnet** (Basalt, `vLLM`, `llama-server`, Ollama) or **hosted via API key** (OpenRouter, Groq, Cerebras, OpenAI, Anthropic, Gemini).

## 1. Build & Install as a Tether Plugin

```bash
cd plugins/tailnet-worker
go build -o tailnet-worker .

# Install into Tether's node plugin directory:
mkdir -p ~/.tether/node/plugins/tailnet-worker
cp tailnet-worker plugin.json SKILL.md ~/.tether/node/plugins/tailnet-worker/
```

Then open Tether **Settings → Plugins**, click **Refresh**, enable **Tailnet / External LLM Worker**, fill in your Endpoint URL (and optional API key / Model / Start command), and click **Save**.

*(For development without copying files, you can also run `tether-node` with `TETHER_PLUGIN_DIRS=/path/to/repo/plugins`.)*

## 2. Supported API Formats & Providers

| Provider | `api_format` | `base_url` | Notes |
|---|---|---|---|
| **Basalt / vLLM / llama-server / Ollama** | `openai` | `http://<host>:<port>/v1` | Basalt: start with `--allowed-host <tailnet-host>` or `--api-key <key>` |
| **OpenRouter** | `openai` | `https://openrouter.ai/api/v1` | Set `api_key`, `model` (e.g. `qwen/qwen3-32b`), `structured_mode: auto`, optional `extra_headers` (`HTTP-Referer: ...; X-Title: Tether`) |
| **Groq / Cerebras / DeepSeek / Together / OpenAI** | `openai` | Provider's `/v1` URL | `structured_mode: auto` tries `json_schema` and falls back to `json_object` / `prompt` automatically |
| **Anthropic Messages** | `anthropic` | `https://api.anthropic.com/v1` | Uses native forced `tool_use` structured output (`x-api-key`) |
| **Google Gemini** | `gemini` | `https://generativelanguage.googleapis.com/v1beta` | Uses native `responseJsonSchema` (`x-goog-api-key`) |

## 3. CLI Smoke Tests

```bash
# Self-hosted Basalt / vLLM
TAILNET_LLM_BASE_URL=http://<host>:9931/v1 ./tailnet-worker probe

# OpenRouter
TAILNET_LLM_BASE_URL=https://openrouter.ai/api/v1 \
TAILNET_LLM_API_KEY=sk-or-... \
TAILNET_LLM_MODEL=qwen/qwen3-32b \
./tailnet-worker scan --cwd . --glob "**/*.go" --question "Where is auth validated?"
```

## 4. Tools Exposed

| Tool | Pattern | Guardrails |
|---|---|---|
| `local_models` | Discovery | Queries `/models` for the configured API format |
| `local_scan` | MinionS / RLM map-reduce | Reads files from disk, parallel chunked structured extraction, drops `relevant=false` |
| `local_implement` | Bounded Generate-Verify-Repair / Best-of-N | Strict `allowed_files` fence (JSON Schema enum + runtime check), `verify_cmd` oracle, local `stderr` repair loop, auto-rollback on failure |
| `local_map_edit` | Few-shot bulk mechanical fan-out | Golden before/after example, parallel per-file (`{file}`) or global `verify_cmd`, auto-rollback on failure |
| `local_engine_start` *(optional)* | Fleet lifecycle | Only exposed when `start_cmd` is configured; idempotent + readiness poll + fail-fast on 401/403 |
| `local_engine_stop` *(optional)* | Fleet lifecycle | Only exposed when `stop_cmd` is configured |
