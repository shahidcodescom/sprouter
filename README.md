# Sprouter

**Sprouter** is a self-hosted, resilient AI / LLM gateway and smart model router packaged as a single Go binary with an embedded React web dashboard, full-featured CLI, and SQLite storage. It unifies OpenAI, Google Gemini, Anthropic Claude, OpenRouter, Ollama, NVIDIA NIM, and custom OpenAI-compatible APIs behind one drop-in OpenAI-compatible endpoint (`/v1`) with automatic failover, circuit breaking, speed-based auto-routing, capability & language-aware routing, multimodal translation, and real-time observability.

---

## Table of Contents

- [Why Sprouter? (Key Benefits)](#why-sprouter-key-benefits)
- [Core Features](#core-features)
  - [1. Resilient Routing & Automatic Failover](#1-resilient-routing--automatic-failover)
  - [2. Smart Routing Modes](#2-smart-routing-modes)
  - [3. Capability & Multimodal Routing](#3-capability--multimodal-routing)
  - [4. Language-Aware & Multilingual Routing](#4-language-aware--multilingual-routing)
  - [5. Multi-Provider Adapters & Protocol Translation](#5-multi-provider-adapters--protocol-translation)
  - [6. Streaming (SSE), Reasoning & Tool Calling](#6-streaming-sse-reasoning--tool-calling)
  - [7. Background Health Recovery, Speed Benchmarking & Alerts](#7-background-health-recovery-speed-benchmarking--alerts)
  - [8. Security & Encryption](#8-security--encryption)
  - [9. Embedded Web Control Plane](#9-embedded-web-control-plane)
  - [10. In-Process Caching & Performance](#10-in-process-caching--performance)
  - [11. Full-Featured CLI](#11-full-featured-cli)
- [Architecture](#architecture)
- [Quick Start](#quick-start)
  - [Option 1: Docker Compose (Recommended)](#option-1-docker-compose-recommended)
  - [Option 2: Run from Source (Go + Node.js)](#option-2-run-from-source-go--nodejs)
  - [Option 3: Local Development Mode (Hot Reload)](#option-3-local-development-mode-hot-reload)
- [CLI Usage](#cli-usage)
- [OpenAI-Compatible API Usage](#openai-compatible-api-usage)
  - [Endpoints](#endpoints)
  - [Capability & Language Routing Parameters](#capability--language-routing-parameters)
  - [Response Caching Headers](#response-caching-headers)
  - [Response Headers](#response-headers)
  - [Code Examples (cURL, Python, Node.js)](#code-examples-curl-python-nodejs)
- [Configuration Reference](#configuration-reference)
  - [Environment Variables](#environment-variables)
  - [Runtime Dashboard Settings](#runtime-dashboard-settings)
- [Dashboard & Admin API Endpoints](#dashboard--admin-api-endpoints)
- [Tech Stack](#tech-stack)

---

## Why Sprouter? (Key Benefits)

- **Zero-Downtime AI Integrations**: Never let an upstream rate limit, outage, or slow model break your application. Sprouter automatically fails over across providers and models in milliseconds.
- **No Per-Request Retry Lag**: Known-failed routes are skipped automatically on the fast path while a background worker probes them for recovery—eliminating repeated timeout delays for end users.
- **One SDK, Every Provider**: Keep using standard OpenAI SDKs (`openai` for Python/Node.js, LangChain, cURL, etc.) while seamlessly routing across ChatGPT, Claude, Gemini, OpenRouter, NVIDIA NIM, and local Ollama models.
- **Route the Right Model to the Right Task**: Automatically send images, audio, PDFs, videos, or tool-calling requests only to models tagged with those capabilities, or let Sprouter detect the required capability and natural language from the prompt itself.
- **Always-Fastest Performance**: Enable **Auto-Routing** to continuously benchmark configured models and route traffic to the lowest-latency healthy model automatically.
- **Single-Binary Simplicity**: Compiles into one static executable with an embedded UI, pure-Go SQLite, and built-in in-process caching (no CGO, no external database, no Redis required).
- **High-Throughput Hot Path**: Serves route selection, API key auth, and dashboard sessions from lock-free/RWMutex-backed memory caches with batched SQLite log/counter writes and tuned HTTP/2 upstream connection pooling.
- **Production-Hardened Security**: Upstream provider keys are encrypted at rest with AES-256-GCM, router API keys are SHA-256 hashed, dashboard auth is rate-limited, and the Docker image runs as a non-root user on a read-only root filesystem.

---

## Core Features

### 1. Resilient Routing & Automatic Failover

Sprouter's routing engine (`internal/router/engine.go`) executes requests through a deterministic 3-tier candidate pipeline:

1. **Tier 1 — Healthy, Non-Ignored Routes**: Tried first in configured priority order (or speed-rank order when Auto-Routing is active). Known-failed routes are skipped immediately to avoid latency spikes.
2. **Tier 2 — Previously Failed, Non-Ignored Routes**: Tried as an emergency fallback if every Tier 1 route fails.
3. **Tier 3 — Ignored (Snoozed) Routes**: Tried only as a final last resort if all non-ignored routes fail.

An API request only returns an error if **every** enabled, matching route fails. Per-route or global fallback timeouts (`timeout_sec` / `request_timeout_sec`) ensure slow or hung upstream providers are cleanly aborted (including streaming first-chunk handshake timeouts) and handed off to the next candidate.

### 2. Smart Routing Modes

- **Strict Priority Fallback (`priority`)**: Routes strictly by your ordered priority queue (`#1`, `#2`, `#3`, ...) and automatically restores traffic to `#1` as soon as it recovers.
- **Auto-Routing — Fastest Model (`auto_routing_enabled`)**: A background `SpeedChecker` concurrently benchmarks all enabled, non-ignored routes (up to 8 concurrent probes), ranks healthy models by measured response latency (`speed_rank`, `speed_latency_ms`), and routes requests to the fastest model regardless of static priority.
- **Manual Model Pin (`pinned`)**: Pin any specific route from the dashboard as the primary target while keeping the rest of the queue ready as automatic fallback.

### 3. Capability & Multimodal Routing

Each model route can be tagged with built-in capability presets or custom tags:

| Tag | Label | Description |
| --- | --- | --- |
| `text` | Text | General text generation, chat, and Q&A |
| `vision` | Vision | Image understanding and multimodal visual input |
| `decision` | Decision | Complex decision making, planning, and evaluation |
| `tool_calling` | Tools Calling | Function calling, MCP tools, and agentic workflows |
| `audio` | Audio | Audio input/output, speech, and transcription |
| `pdf` | PDF / Docs | PDF documents, file attachments, and document extraction |
| `video` | Video | Video input understanding and temporal visual analysis |
| `code` | Code | Code generation, refactoring, and debugging |
| `reasoning` | Reasoning | Deep step-by-step reasoning and analysis |
| `structured_output` | Structured JSON | Reliable JSON schema and structured extraction |

- **Automatic Capability Inference (`auto` / `auto_detect`)**: Pass `capability: "auto"` to inspect `messages` and `tools`/`tool_choice` and automatically infer `vision`, `audio`, `pdf`, `video`, `tool_calling`, or `text`.
- **Flexible Aliases**: Common aliases like `tools`, `function_calling`, `image`, `speech`, `document`, `coding`, and `json_mode` are automatically normalized.

### 4. Language-Aware & Multilingual Routing

Routes can also be classified by natural language support:

- **22+ Built-in Language Tags**: `multilingual`, `english`, `spanish`, `french`, `german`, `chinese`, `japanese`, `korean`, `arabic`, `hindi`, `portuguese`, `russian`, `italian`, `dutch`, `turkish`, `vietnamese`, `thai`, `indonesian`, `urdu`, `bengali`, `polish`, `ukrainian`, `persian` (plus ISO-639 / BCP-47 alias normalization such as `en-US` → `english`, `zh-CN` → `chinese`, `fr-CA` → `french`).
- **`multilingual` Wildcard Matching**: Any route tagged `multilingual` automatically satisfies requests for any specific language, while requests explicitly asking for `multilingual` require a route explicitly tagged `multilingual`.
- **Automatic Language Detection (`language: "auto"` / `auto_detect`)**: Detects natural languages directly from user messages (prioritizing user messages over system prompts) across:
  - **Unicode Scripts**: Japanese (Kana), Chinese (Han), Korean (Hangul), Arabic / Urdu / Persian, Hindi (Devanagari), Bengali, Thai, Russian / Ukrainian (Cyrillic), Hebrew, Greek, Tamil, Telugu, Gujarati, and Punjabi (Gurmukhi).
  - **Latin-Script Profiles**: Vietnamese, Turkish, Polish, German, Spanish, French, Portuguese, Italian, Dutch, Indonesian, and English.
  - If 3 or more languages appear in the request, it automatically resolves to `multilingual`.

### 5. Multi-Provider Adapters & Protocol Translation

Built-in provider presets and protocol adapters (`internal/providers/`):

| Provider Type | Preset Label | Default Base URL | Auth / Protocol Notes |
| --- | --- | --- | --- |
| `openai` | OpenAI (ChatGPT) | `https://api.openai.com/v1` | Standard OpenAI Chat Completions & `/models` |
| `gemini` | Google Gemini | `https://generativelanguage.googleapis.com/v1beta` | Native Gemini `generateContent` & `streamGenerateContent?alt=sse` translation |
| `anthropic` | Anthropic Claude | `https://api.anthropic.com/v1` | Native Anthropic `/v1/messages` & `/v1/models` translation |
| `openrouter` | OpenRouter | `https://openrouter.ai/api/v1` | OpenAI-compatible; automatically injects `HTTP-Referer` and `X-Title` headers |
| `ollama` | Ollama (Local) | `http://localhost:11434/v1` | Key optional; falls back to native `/api/tags` for model discovery |
| `nvidia` | NVIDIA NIM | `https://integrate.api.nvidia.com/v1` | OpenAI-compatible NIM endpoint |
| `custom` | Custom OpenAI-Compatible | `https://api.example.com/v1` | Supports any OpenAI-compatible server + custom extra headers |

**Cross-Provider Multimodal Normalization** (`internal/providers/multimodal.go`):
- Converts OpenAI-style `image_url`, `input_audio`, `file` (PDFs), and `video_url` parts into Gemini `inlineData` / `fileData` and Anthropic `image` / `document` blocks.
- Cleanly rejects unsupported modalities on providers that do not accept them (e.g., audio/video on Anthropic Messages API), allowing the router to fail over to a capable provider.

### 6. Streaming (SSE), Reasoning & Tool Calling

- **True End-to-End SSE Streaming**: Streams OpenAI `chat.completion.chunk` events in real time with `X-Accel-Buffering: no` for reverse proxies.
- **Handshake Timeout Protection**: Enforces the fallback timeout only until the first chunk arrives; once streaming begins, active streams are never cut short by the handshake timer.
- **Reasoning Token Forwarding**: Preserves `reasoning_content` / `reasoning` stream deltas (including Gemini `thought` parts).
- **Upstream Streaming Override**: Can disable upstream streaming in Settings (`streaming_enabled = false`) while still delivering compliant SSE chunks to streaming clients.
- **Tool Calling & Structured Output**: Forwards `tools`, `tool_choice`, `response_format`, `stop`, `temperature`, `top_p`, `max_tokens`, `presence_penalty`, `frequency_penalty`, and `stream_options`.

### 7. Background Health Recovery, Speed Benchmarking & Alerts

- **Background Health Worker** (`internal/router/healthcheck.go`): Periodically probes failed (non-ignored) routes with a lightweight 1-token check and marks them `healthy` as soon as they recover, recording `health_events` along the way.
- **Outage Alert Threshold**: Routes that remain down longer than `alert_threshold_sec` trigger dashboard outage banners.
- **Snooze ("Ignore for...") & Alert Dismissal**: Pause health checks and alerts on a route for a custom duration (minutes, hours, or days) or dismiss active alerts.
- **Raw HTTP Error Inspection**: Captures sanitized HTTP status codes, headers, and response bodies (redacting query-string API keys like `?key=...`) for debugging failures in the UI.
- **Automatic Log & Session Cleanup** (`internal/router/logcleanup.go`): Background cron purges expired auth sessions and prunes `request_logs` and `health_events` older than `log_retention_sec` (or retains them indefinitely when set to `0`).

### 8. Security & Encryption

- **AES-256-GCM Encryption at Rest**: Upstream provider API keys stored in SQLite are encrypted with AES-256-GCM (`enc:v1:...`). If `API_KEY_ENCRYPTION_KEY` is not provided, Sprouter auto-generates a 256-bit key file (`<DB_PATH>.key`, mode `0600`) and automatically migrates any legacy plaintext keys on startup.
- **Hashed Router API Keys**: Client keys use the `sk-gr-` prefix; only the masked prefix and SHA-256 hash are stored in SQLite. Clients authenticate via `Authorization: Bearer <key>` or `x-api-key: <key>`.
- **Hardened Dashboard Auth**:
  - First-time signup creates the initial `admin` user; passwords require at least 8 characters and are hashed with `bcrypt` (cost 12).
  - HTTP-only, `SameSite=Lax` session cookies (`gr_session`) with configurable `SECURE_COOKIE` and `SESSION_TTL_HOURS`.
  - In-memory sliding-window rate limiter on `/api/auth/signup` and `/api/auth/login` (checking both IP-wide and IP+email buckets), emitting standard `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`, and `Retry-After` headers.
- **Configurable CORS & Proxy Trust**: Wildcard CORS on `/v1/*` for public API clients; allow-listed credentialed CORS (`CORS_ALLOWED_ORIGINS`) on `/api/*`; `TRUST_PROXY` control for `X-Forwarded-For` / `X-Real-IP`.

### 9. Embedded Web Control Plane

Built with React 19, TypeScript, and Vite, served directly from the Go binary (`//go:embed all:web/dist`):

1. **Overview (`Dashboard`)**: Live routing status banner (Priority Order / Failover Active / Pinned Model / Auto-Routing), outage alerts with View Raw / Ignore / Re-test / Dismiss actions, request & latency KPIs, interactive route queue (reorder priority, pin as primary, enable/disable, manual probe, run speed benchmark), and recent health events.
2. **Providers & Models**: One-click provider presets, custom headers JSON editor, live model discovery from provider APIs, route editor with per-route timeout override, capability & language tag picker, custom tag creation, and capability filtering.
3. **API Keys**: Create, toggle (revoke/re-enable), and delete `sk-gr-*` keys, plus an interactive code snippet generator for **cURL**, **Python**, and **Node.js** with toggles for streaming, capability, and language parameters.
4. **Playground**: Multi-turn chat testing UI with route override (`router-auto` or a specific route), capability & language filters, system prompt, temperature slider, streaming toggle, collapsible reasoning trace, markdown + GFM rendering, and drag/upload attachments for **images, audio, PDFs, and video**.
5. **Logs & Alerts**: Tabbed inspector for **Request Logs** (routed model, requested capabilities, status, attempts & multi-hop fallback chain visualization, latency, prompt/completion token counts, raw response modal) and **Health & Failover Events**, with auto-clear retention badge and manual **Clear Now** action.
6. **Settings**: Configure routing mode, pinned route, Auto-Routing toggle, duration inputs (`sec`/`min`/`hr`/`day`) for speed checks, health checks, outage alert threshold, and log retention, fallback timeout, SSE streaming toggle, auth rate limits, **Light / Dark theme**, and live **Server Environment** readout.

### 10. In-Process Caching & Performance

Sprouter includes a multi-layer, pure-Go caching and batching architecture (`internal/db/cache.go`, `internal/cache/lru.go`) with zero external dependencies:

- **Encrypted-Only Route & Metadata Cache**: Prewarms settings, route/provider metadata, hashed API keys, and active sessions into memory at startup (`PrewarmCaches`). Provider API keys are **never** cached in plaintext—only AES-256-GCM ciphertext (`ProviderAPIKeyEncrypted`) is cached, and only the selected candidate route is decrypted on demand right before calling the upstream provider (`DecryptRouteAPIKey`).
- **In-Place Healthy Route Stats**: Steady-state request completions update route latency and request counters in SQLite via a single `UPDATE` and update the cached route snapshot in place without forcing a full cache reload.
- **Batched Writes & WAL Tuning**:
  - `TouchAPIKey` accumulates per-key usage counts in memory and flushes them in a single transaction every `2s` (and immediately on `ListAPIKeys`, `GetAPIKeyByID`, and shutdown).
  - `InsertRequestLog` buffers log rows through an async channel (`2048` capacity, flushed every `250ms` or `64` rows, and flushed synchronously before `/api/logs`, `/api/dashboard`, cleanup, or shutdown).
  - SQLite runs in WAL mode with `synchronous=NORMAL`, a `16 MB` in-memory page cache, and `temp_store=MEMORY`.
- **Provider Models Discovery Cache (`ModelsCache`)**: Bounded LRU+TTL cache (`128` entries / `4 MiB`, `5m` TTL) for `GET /api/providers/{id}/models`, keyed by provider metadata and SHA-256 key fingerprint (supporting `?refresh=1` / `?refresh=true` bypass and automatic invalidation on provider updates).
- **LLM Response Cache (`ResponseCache`)**: Bounded LRU+TTL cache (`1,024` entries / `64 MiB`, default `300s` TTL) storing pre-serialized JSON responses for zero-marshal cache hits (`X-Router-Cache: HIT`, `X-Router-Attempts: 0`). Can be used per-request via `X-Router-Cache: true` or enabled globally for deterministic (`temperature` unset or `0`) non-streaming requests via `response_cache_enabled`. Automatically clears when providers, routes, or settings change.
- **Upstream Connection Pooling & Static Asset Caching**: Configures `MaxIdleConnsPerHost: 64`, `MaxIdleConns: 256`, HTTP/2, and `32 KiB` buffers on upstream provider transports (`internal/providers/registry.go`), and serves Vite hashed `/assets/*` files with `Cache-Control: public, max-age=31536000, immutable`.

### 11. Full-Featured CLI

Every Sprouter capability is also available directly from the `sprouter` binary (`internal/cli/`), supporting both offline/local database administration and live chat against a running server:

- **Server & Configuration**: `sprouter serve` (default when run with no subcommand) with flag overrides for all environment settings, plus `sprouter config show`, `sprouter status`, and `sprouter health`.
- **Full Resource Management**: `user`, `provider` (including `presets` and live `models` discovery), `route` (priority `reorder`, `pin`/`unpin`, `probe`, `probe-failed`, `ignore`/`unignore`, `dismiss-alert`, `speed-check`), `capabilities`, `key`, `settings`, and `logs` (`requests`, `health`, `speed`, `purge`, `clear`).
- **OpenAI-Compatible CLI Client**: `sprouter models` and `sprouter chat` with streaming (`--stream`), reasoning traces (`--show-reasoning`), multimodal attachments (`--image`, `--audio`, `--file`/`--pdf`, `--video`), tool calling (`--tools-json`), JSON mode, an interactive REPL (`--interactive`), and `--json` / `--quiet` output modes. See [CLI.md](CLI.md) for the complete reference.

---

## Architecture

```
                         ┌─────────────────────────────────────────┐
                         │        Client Apps / OpenAI SDKs        │
                         │   POST /v1/chat/completions  |  /models │
                         └────────────────────┬────────────────────┘
                                              │  Bearer sk-gr-...
                                              ▼
┌───────────────────┐    ┌─────────────────────────────────────────┐    ┌────────────────────────┐
│  Embedded React   │◄──►│         Go HTTP Server (net/http)       │◄──►│   In-Memory Caches     │
│  Web Dashboard    │    │   Auth / Admin APIs / OpenAI Endpoints  │    │  • Routes (enc keys)   │
└───────────────────┘    └────────────────────┬────────────────────┘    │  • API Keys & Sessions │
                                              │                         │  • LRU Models & Chat   │
                         ┌────────────────────▼────────────────────┐    └───────────▲────────────┘
                         │             Router Engine               │                │
                         │  • Capability & Language Resolution     │    ┌───────────▼────────────┐
                         │  • Priority / Pinned / Speed Ranking    │◄──►│   SQLite (WAL mode)    │
                         │  • 3-Tier Candidate Fallback & Timeout  │    │  AES-256-GCM + Batched │
                         │  • On-Demand Candidate Key Decryption   │    │  Logs & Key Counters   │
                         └────────────────────┬────────────────────┘    └───────────▲────────────┘
                                              │                                     │
            ┌─────────────────────────────────┼─────────────────────────────────┐   │
            ▼                                 ▼                                 ▼   │
┌───────────────────────┐       ┌──────────────────────────┐      ┌──────────────────────────┐
│    OpenAI Adapter     │       │    Anthropic Adapter     │      │      Gemini Adapter      │
│ OpenAI, OpenRouter,   │       │  Native /v1/messages &   │      │  Native v1beta & SSE     │
│ Ollama, NVIDIA, Custom│       │  PDF/Image translation   │      │  multimodal translation  │
└───────────────────────┘       └──────────────────────────┘      └──────────────────────────┘
                                                                                    │
                         ┌─────────────────────────────────────────┐                │
                         │           Background Workers            │────────────────┘
                         │  • HealthWorker (probe failed routes)   │
                         │  • SpeedChecker (concurrent benchmarks) │
                         │  • LogCleaner (retention & sessions)    │
                         └─────────────────────────────────────────┘
```

---

## Quick Start

### Option 1: Docker Compose (Recommended)

The repository includes a multi-stage `Dockerfile` (Node 24 + Go 1.26 + Alpine 3.23) and a hardened `docker-compose.yml` (non-root user `10001`, read-only root filesystem, `/data` persistent volume, `cap_drop: ALL`, and `/healthz` check).

1. Create an environment file from the template and set a strong encryption secret:

   ```bash
   cp .env.example .env
   # Generate a 32-byte hex secret for API_KEY_ENCRYPTION_KEY:
   openssl rand -hex 32
   ```

   Add the generated secret to `.env`:

   ```env
   API_KEY_ENCRYPTION_KEY=<your-generated-hex-key>
   ```

2. Build and start Sprouter (or pull the configured image):

   ```bash
   docker compose up -d --build
   ```

   > **Note**: `docker-compose.yml` references `image: ghcr.io/sprouter/sprouter:latest`. To build directly from your local checkout, pass `--build` or add `build: .` under the `sprouter` service.

3. Open the dashboard at `http://localhost:9091`, create your admin account, add your providers & routes, and generate an API key (`sk-gr-...`).

### Option 2: Run from Source (Go + Node.js)

**Prerequisites**: Go `1.26+` and Node.js `20+` (or `24+`).

```bash
# 1. Build the React frontend into web/dist (embedded into the Go binary)
cd web
npm ci
npm run build
cd ..

# 2. Configure environment (optional; defaults work out of the box)
cp .env.example .env

# 3. Build and run the single binary
go build -o sprouter .
./sprouter
```

Sprouter starts on `http://localhost:9091` by default (configurable via `SERVER_PORT` / `PORT`).

### Option 3: Local Development Mode (Hot Reload)

Run the Go backend and the Vite dev server in two terminals. Vite automatically proxies `/api`, `/v1`, and `/healthz` to the Go server (`web/vite.config.ts`).

```bash
# Terminal 1: Backend
go run .

# Terminal 2: Frontend dev server (http://localhost:5173)
cd web
npm install
npm run dev
```

---

## CLI Usage

Running `./sprouter` with no subcommand starts the HTTP server and embedded dashboard. Pass any subcommand to manage or query Sprouter from the terminal, with `--json` for machine-readable output and `--db` / `--env-file` / `--encryption-key` to target any database or environment file.

```bash
# Start server on a custom port & DB
./sprouter serve --port 8080 --db /data/sprouter.db

# Bootstrap admin user, provider, route, and API key
./sprouter user create --name "Admin" --email admin@example.com --password "strongpassword"
./sprouter provider add --name OpenAI --type openai --api-key-env OPENAI_API_KEY
./sprouter route add --provider OpenAI --model gpt-4o --capabilities text,vision,code --language multilingual
./sprouter key create --name "CLI Key" -q

# Inspect status, benchmark speeds, and update runtime settings
./sprouter status --events --speed-checks
./sprouter route speed-check
./sprouter settings set --auto-routing=true --response-cache=true --log-retention 7d

# Send a streaming or multimodal chat request (locally or via a running server)
./sprouter chat --stream --capability auto --language auto "Explain circuit breakers concisely."
./sprouter chat --url http://localhost:9091 --api-key sk-gr-YOUR_KEY --image chart.png "Summarize this chart."
./sprouter chat -i --stream
```

For the full list of commands, subcommands, flags, duration syntax, and examples, see the **[CLI Reference (CLI.md)](CLI.md)**.

---

## OpenAI-Compatible API Usage

### Endpoints

| Method | Path | Auth | Description |
| --- | --- | --- | --- |
| `GET` | `/v1/models` | Bearer / `x-api-key` | Lists `router-auto` and all enabled models (supports capability/language query/header filtering) |
| `POST` | `/v1/chat/completions` | Bearer / `x-api-key` | OpenAI-compatible chat completions (streaming & non-streaming, multimodal, tool calling) |
| `GET` | `/healthz` | None | Container/orchestrator health check (`{"status":"ok"}`) |

### Capability & Language Routing Parameters

You can specify required capabilities or natural languages via **JSON body fields**, **query parameters**, or **HTTP headers**:

- **Capabilities** (`capability`, `capabilities`, `use_case`):
  - JSON body: `"capability": "vision"`, `"capabilities": ["code", "reasoning"]`, or `"use_case": "tool_calling"`
  - Query params: `?capability=vision`, `?capabilities=code,reasoning`, `?use_case=pdf`
  - Headers: `X-Router-Capability`, `X-Router-Capabilities`, `X-Router-Use-Case`
  - Pass `"auto"` or `"auto_detect"` to infer capabilities from message attachments and tool definitions.
- **Languages** (`language`, `languages`, `lang`):
  - JSON body: `"language": "japanese"`, `"languages": ["english", "spanish"]`
  - Query params: `?language=ja`, `?languages=en,fr`, `?lang=auto`
  - Headers: `X-Router-Language`, `X-Router-Languages`
  - Pass `"auto"` or `"auto_detect"` to detect the request's natural language automatically.
- **Streaming override**: Pass `"stream": true` in the JSON body or `?stream=true|false` in the query string.

### Response Caching Headers

Control in-memory LLM response caching per request on non-streaming `POST /v1/chat/completions` calls:

- `X-Router-Cache: true` (or `1`): Enables response caching for the request regardless of the global `response_cache_enabled` setting.
- `X-Router-Cache: bypass` (or `no-cache`, `false`, `0`): Skips both reading and writing the cache even if global response caching is enabled.
- `X-Router-Cache-TTL: <seconds>`: Overrides the default cache TTL for that entry (clamped between `1` and `86400` seconds).

### Response Headers

Every `/v1/chat/completions` response includes routing telemetry headers:

- `X-Router-Provider`: Name of the provider that served the request
- `X-Router-Model`: Actual upstream model ID used
- `X-Router-Attempts`: Number of candidate routes attempted before succeeding (`0` on a response cache hit)
- `X-Router-Cache`: `HIT` or `MISS` when response caching applies (`GET /api/providers/{id}/models` also emits `X-Router-Cache: HIT|MISS`)
- `X-Router-Capabilities`: Normalized capability/language tags resolved for the request (when present)
- `X-Router-Languages`: Normalized language tags resolved for the request (when present)

### Code Examples (cURL, Python, Node.js)

**cURL:**

```bash
curl -X POST http://localhost:9091/v1/chat/completions \
  -H "Authorization: Bearer sk-gr-YOUR_ROUTER_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "router-auto",
    "capability": "auto",
    "language": "auto",
    "stream": true,
    "messages": [
      {"role": "user", "content": "Explain circuit breakers concisely."}
    ]
  }'
```

**Python (`openai` SDK):**

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://localhost:9091/v1",
    api_key="sk-gr-YOUR_ROUTER_API_KEY",
)

stream = client.chat.completions.create(
    model="router-auto",
    messages=[{"role": "user", "content": "Explain circuit breakers concisely."}],
    extra_body={"capability": "reasoning", "language": "auto"},
    stream=True,
)

for chunk in stream:
    delta = chunk.choices[0].delta.content
    if delta:
        print(delta, end="", flush=True)
```

**Node.js (`openai` SDK):**

```javascript
import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "http://localhost:9091/v1",
  apiKey: "sk-gr-YOUR_ROUTER_API_KEY",
});

const response = await client.chat.completions.create({
  model: "router-auto",
  messages: [{ role: "user", content: "Explain circuit breakers concisely." }],
  capability: "code",
  language: "english",
});

console.log(response.choices[0].message.content);
```

---

## Configuration Reference

### Environment Variables

Configuration is loaded with precedence: **Process Environment > `ENV_FILE` (or `.env.local` > `.env`) > Defaults** (`internal/config/config.go`).

| Variable | Aliases | Default | Description |
| --- | --- | --- | --- |
| `SERVER_HOST` | `HOST` | `""` (all interfaces) | Host/IP to bind the HTTP server |
| `SERVER_PORT` | `PORT` | `9091` | HTTP listen port |
| `SITE_BASE_URL` | `BASE_URL`, `PUBLIC_URL`, `APP_URL` | Auto-derived | Public base URL used in startup logs, API key code snippets, and OpenRouter `HTTP-Referer` |
| `DB_PATH` | — | `sprouter.db` | Path to the SQLite database file (use `/data/sprouter.db` in Docker) |
| `API_KEY_ENCRYPTION_KEY` | `ENCRYPTION_KEY` | Auto-generated `<DB_PATH>.key` | Secret used to derive the AES-256-GCM key for encrypting provider API keys at rest |
| `SECURE_COOKIE` | — | `false` | Sets `Secure` flag on the `gr_session` auth cookie (set `true` behind HTTPS) |
| `TRUST_PROXY` | — | `true` | Trusts `X-Forwarded-For` and `X-Real-IP` headers for rate-limiting client IPs |
| `CORS_ALLOWED_ORIGINS` | `CORS_ORIGINS` | `""` (disabled) | Comma-separated origin allowlist for credentialed `/api/*` requests |
| `AUTH_RATE_LIMIT_MAX` | — | `10` | Default max login/signup attempts per rate-limit window |
| `AUTH_RATE_LIMIT_WINDOW_SEC` | — | `60` | Default auth rate-limit sliding window in seconds |
| `SESSION_TTL_HOURS` | — | `168` (7 days) | Dashboard session lifetime in hours |
| `REQUEST_TIMEOUT_SEC` | — | `60` | Default fallback timeout per route attempt in seconds |
| `READ_HEADER_TIMEOUT_SEC` | — | `15` | HTTP server `ReadHeaderTimeout` in seconds |
| `SHUTDOWN_TIMEOUT_SEC` | — | `10` | Graceful shutdown wait duration in seconds |
| `HEALTH_TICK_FLOOR_SEC` | — | `5` | Minimum health check interval floor in seconds |
| `ENV_FILE` | — | `.env`, `.env.local` | Optional path to a custom `.env` file |
| `VITE_DEV_PORT` | — | `5173` | Vite dev server port (`web/vite.config.ts`) |
| `VITE_API_TARGET` | — | `http://localhost:9091` | Backend proxy target for Vite dev server |

### Runtime Dashboard Settings

Persisted in SQLite (`router_settings`) and editable live from the **Settings** page without restarting:

- **Routing Mode**: `priority` (Strict Priority Fallback) or `pinned` (Manual Model Pin)
- **Pinned Primary Model**: Specific route ID when `routing_mode = "pinned"`
- **Auto-Routing**: Toggle speed-based dynamic routing (`auto_routing_enabled`)
- **Speed Check Interval**: How frequently `SpeedChecker` benchmarks enabled routes (default `60s`, min `5s`)
- **Background Health Check Interval**: How frequently `HealthWorker` probes failed routes (default `30s`, min `5s`)
- **Outage Alert Threshold Period**: Downtime before surfacing a dashboard alert (default `60s`, min `5s`)
- **Failover & Log Auto-Clear Period**: Retention window for `request_logs` and `health_events` (default `86400s` / 24 hours; `0` disables auto-purge)
- **Fallback Response Timeout**: Global timeout per candidate attempt before failing over (default `60s`)
- **Streaming Mode (SSE)**: Enable or disable upstream streaming (`streaming_enabled`, default `true`)
- **Auth Rate Limit**: Dynamic override for max auth attempts and window duration
- **Response Cache**: Enable automatic caching of deterministic (`temperature` unset or `0`) non-streaming completions (`response_cache_enabled`, default `false`) and configure TTL (`response_cache_ttl_sec`, default `300s`)

---

## Dashboard & Admin API Endpoints

All `/api/*` routes (except `/api/auth/*`) require a valid `gr_session` cookie.

- **Auth**: `GET /api/auth/me`, `POST /api/auth/signup`, `POST /api/auth/login`, `POST /api/auth/logout`
- **Dashboard & Playground**: `GET /api/dashboard`, `POST /api/playground/chat`
- **Providers & Presets**: `GET /api/providers/presets`, `GET /api/capabilities`, `GET/POST /api/providers`, `PUT/DELETE /api/providers/{id}`, `GET /api/providers/{id}/models` (supports `?refresh=1` to bypass cache)
- **Routes & Health/Speed Actions**: `GET/POST /api/routes`, `PUT/DELETE /api/routes/{id}`, `POST /api/routes/reorder`, `POST /api/routes/{id}/probe`, `POST /api/routes/{id}/pin`, `POST /api/routes/{id}/dismiss-alert`, `POST /api/routes/{id}/ignore`, `POST /api/routes/probe-failed`, `POST /api/routes/speed-check`
- **Router API Keys**: `GET/POST /api/keys`, `PATCH/DELETE /api/keys/{id}`
- **Observability, Cache & Settings**: `GET /api/logs`, `POST /api/logs/clear`, `GET /api/health-events`, `GET /api/speed-checks`, `GET /api/cache/stats`, `POST /api/cache/clear`, `GET/PUT /api/settings`

---

## Tech Stack

- **Backend**: Go `1.26` (`net/http` standard library router, zero heavy web frameworks)
- **Caching**: Pure-Go in-process bounded LRU+TTL (`container/list`) and mutex/atomic metadata caches (`internal/cache`, `internal/db/cache.go`)
- **Database**: Pure-Go SQLite via [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite) (WAL mode, `synchronous=NORMAL`, `16 MB` page cache, foreign keys enabled, batched async logs & key counters)
- **Cryptography & Auth**: `golang.org/x/crypto/bcrypt`, AES-256-GCM (`crypto/aes`, `crypto/cipher`), SHA-256
- **Frontend**: React `19`, TypeScript `5.7`, Vite `6`, `react-markdown`, `remark-gfm`
- **Containerization**: Multi-stage Docker build (`node:24-alpine` → `golang:1.26-alpine` → `alpine:3.23`)
