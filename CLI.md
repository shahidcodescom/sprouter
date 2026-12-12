# Sprouter CLI Reference

The `sprouter` binary includes a full-featured CLI for running the gateway server, managing providers, routes, router API keys, users, and runtime settings, inspecting logs and health, and sending OpenAI-compatible chat completions (including streaming, multimodal attachments, tool calling, and an interactive REPL).

---

## Table of Contents

- [Invocation & Global Flags](#invocation--global-flags)
- [Duration Syntax & Environment Variables](#duration-syntax--environment-variables)
- [Quick Bootstrap Example](#quick-bootstrap-example)
- [Commands](#commands)
  - [`serve` (Default)](#serve-default)
  - [`status`](#status)
  - [`config`](#config)
  - [`health` (`ping`, `healthz`)](#health-ping-healthz)
  - [`user` (`users`)](#user-users)
  - [`provider` (`providers`)](#provider-providers)
  - [`route` (`routes`)](#route-routes)
  - [`capabilities` (`caps`, `capability`)](#capabilities-caps-capability)
  - [`key` (`keys`)](#key-keys)
  - [`settings` (`setting`)](#settings-setting)
  - [`logs` (`log`)](#logs-log)
  - [`models`](#models)
  - [`chat`](#chat)
  - [`version` & `help`](#version--help)
- [Exit Codes](#exit-codes)

---

## Invocation & Global Flags

```bash
sprouter [global-flags] [command] [command-flags]
sprouter [serve-flags]                             # Starts the HTTP gateway & web UI (default)
```

Running `sprouter` with no command (or directly with `serve` flags such as `--port 8080`) starts the HTTP server, ensuring full backward compatibility with Docker and systemd setups.

### Global Flags

Global flags may be placed before or after the command/subcommand, and interspersed with positional arguments:

| Flag | Alias | Description |
| --- | --- | --- |
| `--env-file <path>` | — | Path to a custom `.env` file (overrides `ENV_FILE`) |
| `--db <path>` | `--db-path` | Path to SQLite database file (overrides `DB_PATH`, default `sprouter.db`) |
| `--encryption-key <secret>` | — | AES-256-GCM encryption secret (overrides `API_KEY_ENCRYPTION_KEY`) |
| `--json` | — | Output machine-readable JSON |
| `--quiet` | `-q` | Minimal output (e.g., IDs, raw secret key, model IDs) |
| `--help` | `-h` | Show help for root or any command/subcommand |
| `--version` | `-v` | Show version and build information (at root level) |

---

## Duration Syntax & Environment Variables

Flags accepting durations (for example `--timeout`, `--duration`, `--speed-check-interval`, `--log-retention`) accept:

- Plain integer seconds: `60`, `300`, `0`
- Go duration strings: `30s`, `5m`, `2h30m`
- Day suffix: `1d`, `7d` (`1d` = `86400s`)

In addition to the server environment variables documented in [README.md](README.md#environment-variables), the CLI recognizes:

| Variable | Used By | Description |
| --- | --- | --- |
| `SPROUTER_URL` | `chat`, `models`, `health` | Default base URL of a running Sprouter server (e.g., `http://localhost:9091`) |
| `SPROUTER_API_KEY` | `chat`, `models` | Default Sprouter router API key (`sk-gr-*`) |

---

## Quick Bootstrap Example

Set up Sprouter from scratch and run a completion entirely from the CLI:

```bash
# 1. Create the initial admin user
sprouter user create --name "Admin" --email admin@example.com --password "strongpassword"

# 2. Add upstream providers (base URLs auto-default from built-in presets when omitted)
sprouter provider add --name OpenAI --type openai --api-key-env OPENAI_API_KEY
sprouter provider add --name Anthropic --type anthropic --api-key-env ANTHROPIC_API_KEY

# 3. Add prioritized routes with capability and language tags
sprouter route add --provider OpenAI --model gpt-4o --capabilities text,vision,code --language multilingual
sprouter route add --provider Anthropic --model claude-sonnet-4-20250514 --capabilities text,vision,code,pdf --language multilingual

# 4. Generate a router API key (capture raw secret with -q)
export SPROUTER_API_KEY=$(sprouter key create --name "CLI App" -q)

# 5. Benchmark routes and enable speed-based auto-routing
sprouter route speed-check
sprouter settings set --auto-routing=true

# 6. Test a streaming completion locally or against a running server
sprouter chat --stream --capability auto --language auto "Explain circuit breakers concisely."
```

---

## Commands

### `serve` (Default)

Starts the HTTP gateway, background workers (`HealthWorker`, `SpeedChecker`, `LogCleaner`), and embedded React dashboard.

**Aliases:** `serve`, `server` (or invoked implicitly when no subcommand is provided)

```bash
sprouter serve [flags]
```

| Flag | Env Override | Description |
| --- | --- | --- |
| `--host <ip>` | `SERVER_HOST` / `HOST` | HTTP bind host/IP |
| `--port <port>` | `SERVER_PORT` / `PORT` | HTTP listen port (default `9091`) |
| `--site-base-url <url>` | `SITE_BASE_URL` | Public base URL for startup logs, snippets, and OpenRouter `HTTP-Referer` |
| `--secure-cookie` | `SECURE_COOKIE` | Set `Secure` flag on `gr_session` cookie |
| `--trust-proxy` | `TRUST_PROXY` | Trust `X-Forwarded-For` and `X-Real-IP` headers |
| `--cors-origins <csv>` | `CORS_ALLOWED_ORIGINS` | Comma-separated origin allowlist for credentialed `/api/*` requests |
| `--auth-rate-limit-max <n>` | `AUTH_RATE_LIMIT_MAX` | Max login/signup attempts per window |
| `--auth-rate-limit-window <dur>` | `AUTH_RATE_LIMIT_WINDOW_SEC` | Auth rate-limit sliding window |
| `--session-ttl-hours <n>` | `SESSION_TTL_HOURS` | Dashboard session lifetime in hours |
| `--request-timeout <dur>` | `REQUEST_TIMEOUT_SEC` | Default fallback timeout per route attempt |
| `--read-header-timeout <dur>` | `READ_HEADER_TIMEOUT_SEC` | HTTP server `ReadHeaderTimeout` |
| `--shutdown-timeout <dur>` | `SHUTDOWN_TIMEOUT_SEC` | Graceful shutdown wait duration |
| `--health-tick-floor <dur>` | `HEALTH_TICK_FLOOR_SEC` | Minimum health check interval floor |

**Examples:**

```bash
sprouter serve --port 8080 --db /data/sprouter.db
sprouter --host 127.0.0.1 --port 9091
```

---

### `status`

Displays routing mode, active target route, request/latency KPIs, active outage alerts, all configured routes, and optionally recent health events and speed checks.

**Aliases:** `status`, `dashboard`

```bash
sprouter status [--events] [--speed-checks]
```

| Flag | Description |
| --- | --- |
| `--events` | Include recent health/failover events |
| `--speed-checks` | Include recent speed check benchmark history |

---

### `config`

Inspects the resolved configuration (process environment > `ENV_FILE` / `.env.local` / `.env` > defaults + global flag overrides) without starting the server.

```bash
sprouter config [show] [--show-secrets]
```

| Flag | Description |
| --- | --- |
| `--show-secrets` | Print full `API_KEY_ENCRYPTION_KEY` instead of masked output |

---

### `health` (`ping`, `healthz`)

Checks either the local SQLite database and route health summary, or a remote server's `/healthz` endpoint when `--url` (or `SPROUTER_URL`) is provided.

```bash
sprouter health [--url <base-url>] [--strict] [--timeout <dur>]
```

| Flag | Description |
| --- | --- |
| `--url <base-url>` | Check remote `<url>/healthz` endpoint instead of local DB (defaults to `SPROUTER_URL`) |
| `--strict` | In local mode, exit non-zero if any enabled route is failing or no healthy routes exist |
| `--timeout <dur>` | HTTP timeout for remote `/healthz` check (default `5s`) |

---

### `user` (`users`)

Manages dashboard users and sessions.

```bash
sprouter user <subcommand> [flags]
```

| Subcommand | Aliases | Flags & Arguments | Description |
| --- | --- | --- | --- |
| `list` | `ls` | — | List all users |
| `create` | `add` | `--name` (req), `--email` (req), `--password`, `--password-stdin`, `--role admin\|member` | Create a user (first user defaults to `admin`; prompts if password flags omitted) |
| `passwd` | `password` | `--id` or `--email` (or positional), `--password`, `--password-stdin` | Update a user's password (min 8 chars) |
| `delete` | `rm` | `--id` or `--email` (or positional) | Delete a user |
| `purge-sessions` | — | — | Remove expired dashboard sessions |

**Examples:**

```bash
sprouter user create --name "Alice" --email alice@example.com --password-stdin < pw.txt
sprouter user passwd --email alice@example.com --password "new-secret-pw"
sprouter user list --json
```

---

### `provider` (`providers`)

Manages upstream AI providers, built-in presets, and live model discovery.

```bash
sprouter provider <subcommand> [flags]
```

| Subcommand | Aliases | Flags & Arguments | Description |
| --- | --- | --- | --- |
| `presets` | — | — | List built-in provider presets (`openai`, `gemini`, `anthropic`, `openrouter`, `ollama`, `nvidia`, `custom`) |
| `list` | `ls` | — | List configured providers |
| `get` | `show` | `--id <id>` or `<id-or-name>` | Show detailed provider configuration |
| `add` | `create` | `--name` (req), `--type` (req), `--base-url`, `--api-key`, `--api-key-env`, `--api-key-stdin`, `--header K=V` (repeatable), `--headers-json <json\|@file>`, `--enabled`, `--disabled` | Add a provider (`--base-url` defaults to the preset URL for `--type`) |
| `update` | `edit` | `--id <id>` or `<id-or-name>`, `--name`, `--type`, `--base-url`, `--api-key`, `--api-key-env`, `--api-key-stdin`, `--clear-api-key`, `--header K=V`, `--headers-json`, `--clear-headers`, `--enabled=true\|false` | Update only the specified fields of a provider |
| `enable` | — | `--id <id>` or `<id-or-name>` | Enable a provider |
| `disable` | — | `--id <id>` or `<id-or-name>` | Disable a provider |
| `delete` | `rm` | `--id <id>` or `<id-or-name>` | Delete a provider and its routes |
| `models` | — | `--id <id>` or `<id-or-name>`, `--filter <substr>`, `--timeout <dur>` | Query upstream provider API for available models |

**Examples:**

```bash
sprouter provider presets
sprouter provider add --name OpenRouter --type openrouter --api-key-env OPENROUTER_API_KEY --header "X-Title=Sprouter"
sprouter provider models OpenRouter --filter claude
sprouter provider update OpenRouter --enabled=false
```

---

### `route` (`routes`)

Manages model routes in the fallback queue, capabilities/language tags, priority order, pinning, health probing, snoozing, alert dismissal, and speed benchmarking.

```bash
sprouter route <subcommand> [flags]
```

| Subcommand | Aliases | Flags & Arguments | Description |
| --- | --- | --- | --- |
| `list` | `ls` | `--capability`/`--capabilities`, `--language`/`--languages`, `--status healthy\|failed`, `--enabled-only` | List routes with optional filters |
| `get` | `show` | `--id <id>` or `<id>` | Show detailed route info, including `last_error` and `last_raw_response` |
| `add` | `create` | `--provider <id-or-name>` / `--provider-id <id>`, `--model <name>` (req), `--display-name`, `--priority <n>`, `--timeout <dur>`, `--capability`/`--capabilities`, `--language`/`--languages`, `--enabled`, `--disabled` | Add a route (`--priority 0` or omitted appends at the end) |
| `update` | `edit` | `--id <id>` or `<id>`, `--provider`, `--provider-id`, `--model`, `--display-name`, `--priority`, `--timeout`, `--capability`/`--capabilities`, `--language`/`--languages`, `--add-capability`, `--remove-capability`, `--clear-capabilities`, `--enabled=true\|false` | Partially update a route; `--capability` replaces tags while `--add-capability`/`--remove-capability` modify existing tags |
| `enable` | — | `--id <id>` or `<id>` | Enable a route |
| `disable` | — | `--id <id>` or `<id>` | Disable a route |
| `delete` | `rm` | `--id <id>` or `<id>` | Delete a route |
| `reorder` | — | `--ids 1,2,3` or `<id1> <id2> ...` | Update route priorities in the given order |
| `pin` | — | `--id <id>` or `<id>` | Pin a route as primary (`routing_mode=pinned`) |
| `unpin` | — | — | Unpin primary route (`routing_mode=priority`) |
| `probe` | — | `--id <id>` or `<id>` | Run an immediate 1-token health probe on a route |
| `probe-failed` | — | — | Probe all failed, non-ignored routes now |
| `ignore` | `snooze` | `--id <id>` or `<id>`, `--duration <dur>` (req) | Snooze health checks and outage alerts for a duration (`0` clears) |
| `unignore` | `unsnooze` | `--id <id>` or `<id>` | Clear the ignore/snooze window on a route |
| `dismiss-alert` | — | `--id <id>` or `<id>` | Dismiss an active outage alert for a route |
| `speed-check` | — | — | Concurrently benchmark all enabled, non-ignored routes and persist `speed_rank` |

**Examples:**

```bash
sprouter route add --provider Gemini --model gemini-2.5-flash --capabilities text,vision,audio,pdf,video --language multilingual --timeout 20s
sprouter route list --capability vision --language japanese
sprouter route update 1 --add-capability reasoning --remove-capability audio
sprouter route reorder 3 1 2
sprouter route ignore 2 --duration 2h
sprouter route probe-failed
sprouter route speed-check
```

---

### `capabilities` (`caps`, `capability`)

Lists built-in task capability and natural language classification tags.

```bash
sprouter capabilities [list] [--category capability|language]
```

---

### `key` (`keys`)

Manages client router API keys (`sk-gr-*`).

```bash
sprouter key <subcommand> [flags]
```

| Subcommand | Aliases | Flags & Arguments | Description |
| --- | --- | --- | --- |
| `list` | `ls` | — | List all API keys (prefixes, usage counts, enabled state) |
| `create` | `add` | `--name <name>`, `--user-id <id>` or `--email <email>` | Generate a new `sk-gr-*` key (defaults owner to first admin/user; prints raw secret once) |
| `enable` | — | `--id <id>` or `<id>` | Re-enable an API key |
| `disable` | `revoke` | `--id <id>` or `<id>` | Disable/revoke an API key |
| `delete` | `rm` | `--id <id>` or `<id>` | Permanently delete an API key |

---

### `settings` (`setting`)

Views and updates runtime `router_settings` stored in SQLite.

```bash
sprouter settings show
sprouter settings set [flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `--routing-mode <mode>` | `priority` | `priority` or `pinned` |
| `--pinned-route-id <id>` | `none` | Route ID to pin (`0` clears and switches to `priority`) |
| `--auto-routing <bool>` | `false` | Enable speed-based dynamic routing |
| `--speed-check-interval <dur>` | `60s` | Speed benchmark interval (min `5s`) |
| `--health-check-interval <dur>` | `30s` | Failed-route recovery check interval (min `5s`) |
| `--alert-threshold <dur>` | `60s` | Outage alert threshold duration (min `5s`) |
| `--request-timeout <dur>` | `60s` | Global fallback timeout per attempt (min `1s`) |
| `--log-retention <dur>` | `24h` | Retention window for logs/events/speed checks (`0` disables auto-purge) |
| `--streaming <bool>` | `true` | Enable upstream SSE streaming |
| `--auth-rate-limit-max <n>` | `10` | Max auth attempts per window |
| `--auth-rate-limit-window <dur>` | `60s` | Auth rate-limit window (min `10s`) |
| `--response-cache <bool>` | `false` | Cache deterministic (`temperature` unset or `0`) non-streaming completions |
| `--response-cache-ttl <dur>` | `300s` | Response cache entry TTL |

**Example:**

```bash
sprouter settings set --auto-routing=true --speed-check-interval 2m --log-retention 7d --response-cache=true --response-cache-ttl 10m
```

---

### `logs` (`log`)

Inspects, purges, or clears request logs, health/failover events, and speed check history.

```bash
sprouter logs <subcommand> [flags]
```

| Subcommand | Aliases | Flags | Description |
| --- | --- | --- | --- |
| `requests` | `req` | `--limit <n>` (default `25`, max `500`), `--failed-only`, `--raw` | List request logs (default subcommand); `--raw` prints full fallback chains and raw errors |
| `health` | `events` | `--limit <n>` (default `50`, max `200`), `--raw` | List health & failover events |
| `speed` | `speed-checks` | `--limit <n>` (default `50`, max `200`) | List speed benchmark history |
| `purge` | — | `--older-than <dur>` | Purge logs/events older than `--older-than` (or configured `log_retention_sec`) |
| `clear` | — | `--yes` / `-y` | Delete all request logs, health events, and speed checks |

---

### `models`

Lists enabled models in OpenAI `/v1/models` format from either the local database or a running Sprouter server.

```bash
sprouter models [--capability <tag>] [--language <lang>] [--url <base-url>] [--api-key <key>]
```

| Flag | Alias | Description |
| --- | --- | --- |
| `--capability <tag>` | `--capabilities` | Filter by required capability (repeatable or comma-separated) |
| `--language <lang>` | `--languages` | Filter by supported language (repeatable or comma-separated) |
| `--url <base-url>` | — | Query remote Sprouter server `/v1/models` (defaults to `SPROUTER_URL`) |
| `--api-key <key>` | `--router-api-key` | Router API key (`sk-gr-*`, defaults to `SPROUTER_API_KEY`) |

---

### `chat`

Executes chat completions through Sprouter's routing engine locally or against a running Sprouter server (`POST /v1/chat/completions`), with full support for streaming, reasoning traces, multimodal file/URL attachments, tool calling, structured outputs, response cache controls, and an interactive multi-turn terminal REPL.

```bash
sprouter chat [flags] [prompt...]
```

Prompt text can be supplied via `--prompt` (`-p`), positional arguments, piped `stdin`, `--messages-json`, or `--interactive` (`-i`).

| Flag | Alias | Description |
| --- | --- | --- |
| `--prompt <text>` | `-p` | User prompt text |
| `--system <text>` | `-s` | System prompt |
| `--model <name>` | `-m` | Target model or `router-auto` (default `router-auto`) |
| `--route-id <id>` | — | Override/pin a specific route ID (local mode) |
| `--capability <tag>` | `--capabilities`, `--use-case` | Required capability or `auto` / `auto_detect` (repeatable/comma-separated) |
| `--language <lang>` | `--languages` | Required natural language or `auto` / `auto_detect` (repeatable/comma-separated) |
| `--stream` | — | Stream response tokens in real time |
| `--show-reasoning` | — | Print `reasoning_content` / `reasoning` tokens to stderr while streaming |
| `--temperature <float>` | — | Sampling temperature |
| `--top-p <float>` | — | Nucleus sampling `top_p` |
| `--max-tokens <int>` | — | Maximum completion tokens |
| `--stop <seq>` | — | Stop sequence (repeatable) |
| `--presence-penalty <float>` | — | Presence penalty |
| `--frequency-penalty <float>` | — | Frequency penalty |
| `--json-mode` | — | Request `{"type":"json_object"}` structured output |
| `--response-format-json <json\|@file>` | — | Custom `response_format` JSON schema or `@path/to/file.json` |
| `--tools-json <json\|@file>` | — | OpenAI `tools` JSON array or `@path/to/tools.json` |
| `--tool-choice <val>` | — | `auto`, `none`, `required`, or JSON object |
| `--image <path\|url>` | — | Attach image file (auto base64 data URI) or URL (repeatable) |
| `--audio <path\|url>` | — | Attach audio file (`input_audio`) or URL (repeatable) |
| `--file <path\|url>` | `--pdf` | Attach PDF/document file (repeatable) |
| `--video <path\|url>` | — | Attach video file or URL (repeatable) |
| `--messages-json <json\|@file>` | — | Full OpenAI `messages` array JSON or `@path` |
| `--user <id>` | — | OpenAI `user` field |
| `--interactive` | `-i` | Start interactive multi-turn chat REPL |
| `--verbose` | `-v` | Print routing telemetry (provider, model, attempts, latency, tokens/cache) to stderr |
| `--url <base-url>` | — | Send request to a running Sprouter server (defaults to `SPROUTER_URL`) |
| `--api-key <key>` | `--router-api-key` | Router API key `sk-gr-*` (validates & logs against key locally, or authenticates remotely; defaults to `SPROUTER_API_KEY`) |
| `--cache <true\|bypass>` | — | Set `X-Router-Cache` header in remote mode |
| `--cache-ttl <dur>` | — | Set `X-Router-Cache-TTL` header in remote mode |

#### Interactive REPL Commands (`--interactive` / `-i`)

| REPL Command | Description |
| --- | --- |
| `/exit`, `/quit` | Exit interactive session |
| `/clear` | Reset conversation history (preserving `--system` prompt) |
| `/model <name>` | Switch target model for subsequent turns |
| `/caps <tags\|none>` | Update capability filter (`none` or `-` clears) |
| `/lang <tags\|none>` | Update language filter (`none` or `-` clears) |

**Examples:**

```bash
# Piped prompt with capability + language auto-detection and streaming
echo "Summarize this error log" | sprouter chat --stream --capability auto --language auto -v

# Multimodal vision & PDF analysis
sprouter chat --image diagram.png --pdf spec.pdf --capability auto "Compare the diagram with the spec."

# JSON output mode via running server with response cache
sprouter chat --url http://localhost:9091 --api-key "$SPROUTER_API_KEY" \
  --json-mode --cache true --cache-ttl 10m --json \
  "Return a JSON object with fields name and summary for Go."

# Interactive REPL
sprouter chat -i --stream --system "You are a concise Go mentor."
```

---

### `version` & `help`

```bash
sprouter version          # Print version, commit, build date, Go version, OS/arch
sprouter help [command]   # Show top-level or command-specific help
```

---

## Exit Codes

| Code | Meaning |
| --- | --- |
| `0` | Success |
| `1` | Runtime error (DB, upstream failure, failed health/probe check, aborted confirmation) |
| `2` | Invalid CLI usage, unknown command, or invalid flags |
