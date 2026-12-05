# SPECS.MD
# Tether.AI – Product & Technical Specification

**Version:** 0.2 (Hardened groundwork)  
**Codename:** Tether.AI  
**Last updated:** 2026-12-05  
**Status:** Binding for implementation. Changes require coordinated updates to ARCH.MD and AGENTS_Tether.MD.

---

## 1. Vision

Tether.AI is a local-first, low-latency web chat interface for any local LLM that speaks an OpenAI-compatible API. It discovers models automatically, presents a clean chat UI, treats mid-chat model changes as new conversations, and provides a filesystem-based skills system.

Design priorities (in order):

1. Portability (binary + data directory move freely across machines/OS)  
2. Predictable, small failure modes  
3. Low latency and simple mental model  
4. Extensibility via data (skills) and config (providers) rather than code  

---

## 2. Core User Features

### 2.1 Model Discovery & Selection
- On load the UI requests `GET /api/models`.  
- Response contains the list of models **and** per-provider status (reachable / error / timeout).  
- Models are identified by namespaced IDs: `{provider}/{raw-id}`.  
- User picks one model → `POST /api/conversations` → chat opens.  
- Model switcher always creates a **new** conversation. Existing conversations keep their original model forever.

### 2.2 Chat Interface
- Light/dark mode is available in the header. The first launch follows the OS color scheme, explicit selection persists locally, and keyboard activation is supported. Chat semantics and stored message formats are identical in both themes.
- Windows launches with `tether.exe --desktop` open a native WebView2 window and run the existing local backend in a supervised worker. Closing the window drains HTTP, cancels inference and closes storage; a Windows Job Object removes remaining owned descendants and is checked empty before the supervisor returns. The installed Microsoft WebView2 Runtime is required; no Node runtime or CGO is used. Browser-only mode remains available without the flag, including on Linux/macOS.
- The installed per-user `Tether` command launches from any directory with desktop and managed Ollama enabled by default. A private Ollama daemon uses an ephemeral loopback endpoint and the installed Ollama model cache; its daemon/model workers close with Tether. An independently started Ollama service is never taken over or stopped. `--managed-ollama=false` opts back into an external service. The installer can select an existing DataHome; caller TETHER_HOME overrides that selection. No model downloads or weight ownership are introduced.
- Phase 5 implements the minimal plain-text chat path, provider status, history, model-switch creation and stop control. Phase 7 adds tool request/result cards; markdown polish remains later work. The frontend contacts only its own origin; it stores the active conversation ID and theme preference locally and reloads messages from the API.
- Sidebar: conversation list + “New chat”.  
- Sidebar titles describe the first user message using a readable excerpt of at most 60 Unicode characters. New empty chats show New chat; the model used stays directly underneath. Names are persisted locally without another model call and remain stable across later turns/restarts. Existing default/model-named chats are updated on open; custom titles, original messages, model IDs and recency are preserved.
- Main pane: messages + streaming assistant response.  
- Input supports plain text and slash commands.  
- Markdown + code blocks rendered.  
- Basic tool-call / tool-result display when present.  
- All history is persisted in SQLite and survives restarts.

Phase 3 implements the Store layer and startup database creation; conversation HTTP handlers and chat streaming remain reserved for Phase 4. A conversation's namespaced model ID is fixed at creation, with no update method and a database trigger preventing reassignment. Model selection changes always create a different conversation, including before any messages exist.

Messages retain insertion order, IDs, roles (`system`, `user`, `assistant`, `tool`), content, UTC timestamps and partial flags. Missing message IDs/timestamps are generated on append; explicit values are preserved. Conversation lists sort by most recently updated, with a stable ID tie-breaker. Empty lists and empty histories return arrays. A failed append leaves both history and conversation recency unchanged.

The database is created under the resolved DataDir on startup. Pure-Go migrations track current schema version 2 (including the version-1 history upgrade) with `PRAGMA user_version`, update schema/version together in a transaction, and reject databases from newer versions. Relocating TETHER_HOME selects a separate database without modifying the previous home. Missing conversations, invalid model IDs and invalid message roles return explicit store errors. No delete operation is introduced in Phase 3.

### 2.3 Skills Library
- Skills without a slash trigger contribute enabled nonempty system fragments to every model request, in library order. Command skills contribute system instructions only when that exact trigger is invoked, so /echo never changes ordinary coding/chat requests. Disabled skills are omitted. These fragments are not saved as messages; the filesystem remains their source. Tool offerings retain the capability gates below; runners remain deferred and developer mode reloads skills.
- Skills live in a portable directory (default under data dir).  
- Each skill = folder with `skill.yaml` (+ optional assets/scripts).  
- Capabilities:
  - System-prompt fragments (injected when skill is relevant or always-on).  
  - Tool definitions (JSON-schema style) passed to the model when tool-calling is supported.  
  - Slash triggers (`/name`) intercepted by the backend.  
- Hot-reload in developer mode only.  
- Malformed skills are skipped; they never prevent startup.

Phase 7 behavior: an enabled `/trigger` matches only the first complete token, with case-sensitive matching and whitespace separating arguments. Before inference the backend injects a selected-skill system note and sends arguments as user text, while preserving the original slash command in history. Unmatched/disabled commands remain plain text. Skill instructions remain data; no command-specific Go handler is added.

Enabled skills' tool definitions are offered only to models with known support. Ollama's reported capabilities can establish support; the optional top-level `tool_support: {"provider/raw-id": true}` config map explicitly enables a model, and false disables it. An override wins over discovery; absent/unknown support omits tools entirely. No model-name heuristic is used. Duplicate tool definition names use the first enabled definition in library order; names must be 1-64 ASCII letters, digits, underscores or hyphens.

The basic surface streams and displays requested calls and arguments. Completed requests receive an explicit error result (`runner_unavailable`), because arbitrary runners remain out of scope and disabled. The backend does not invoke scripts or automatically request another model turn. Calls, results and partial flags persist across reloads; the message data adds optional tool_calls/tool_call_id fields under schema version 2. Upgrading a version-1 database preserves existing messages. Incomplete call/result groups or disabled tool support are replayed as plain text to avoid dangling protocol messages.

### 2.4 Developer Mode

Flag: `--dev` or `TETHER_DEV=1`.

Effects:
- Frontend served from live `web/` (or Vite dev server proxy).  
- `fsnotify` on skills directory → atomic registry replace.  
- `/api/debug/*` endpoints enabled.  
- UI may show extra panels (skill editor, provider status, raw config).  

Developer mode must not change data formats or conversation rules.

Phase 8 uses a Vite reverse proxy, including HMR. Optional YAML `dev_frontend`
selects its HTTP(S) URL (empty means `http://127.0.0.1:5173`); production ignores
it. For a different backend listen port, `TETHER_DEV_API` sets Vite's API proxy
target only. `GET /api/health` includes a `dev` boolean for a small UI badge;
`GET /api/debug/status` returns developer status only in dev mode. Unknown API
routes return 404 in both modes.

Directory watches cover the resolved SkillsDir and its immediate skill folders,
observing edits, atomic saves and folder additions/removals. Changes are debounced
before atomic registry reload; requests keep their complete snapshots. The watcher
closes on shutdown. Watch/reload failures are logged without stopping chat.
Production loads skills once and creates no watcher. A skill editor and Go code
hot reload remain outside Phase 8.

### 2.5 Multi-Provider Support
Built-in discovery targets (all optional, best-effort):

| Provider                | Default probe URL                  | Notes                          |
|-------------------------|------------------------------------|--------------------------------|
| Ollama                  | `http://127.0.0.1:11434`           | Highest priority               |
| LM Studio               | `http://127.0.0.1:1234`            |                                |
| llama.cpp server        | `http://127.0.0.1:8080`            |                                |
| LocalAI                 | `http://127.0.0.1:8080`            |                                |
| text-generation-webui   | `http://127.0.0.1:5000`            | OpenAI mode                    |
| KoboldCPP               | `http://127.0.0.1:5001`            |                                |
| TabbyAPI                | `http://127.0.0.1:5000`            |                                |
| Custom                  | user-defined in config             | Any OpenAI-compatible base URL |

All inference goes through one streaming OpenAI-compatible client.

Phase 2 enables Ollama and LM Studio discovery by default, using `providers.ollama` and `providers.lmstudio` URL strings. Phase 9 adds `providers.llamacpp`, `providers.localai`, `providers.textgen` (text-generation-webui), `providers.koboldcpp` and `providers.tabbyapi`, with defaults from the table above. All five use the same OpenAI-compatible listing and streaming paths; unsupported or protected API responses produce clear provider errors. Set any built-in URL to an empty string to disable it. Custom entries under `providers.custom` contain a unique `name` and a `url`. Provider names contain ASCII letters, digits, underscores or hyphens, beginning with a letter or digit; built-in names are reserved while enabled. A disabled built-in name can be replaced by a custom entry.

Default ports overlap: llama.cpp, LocalAI and Tether use 8080; text-generation-webui and TabbyAPI use 5000. Probes do not identify server software. Configure distinct endpoints or disable unused entries to avoid duplicate listings under different namespaces; change Tether's listen address if a model server owns its port. No fallback to non-OpenAI inference, API key support, automatic model loading or provider-specific capability guessing is added. Unknown tool support continues to require an explicit per-model override.

`make build-all` builds embedded release artifacts for linux/darwin/windows × amd64/arm64 with CGO disabled. The portable Go build helper also runs directly without Make; it verifies GOOS/GOARCH/CGO_ENABLED from each produced binary. Cross-compilation proves build compatibility; native runtime acceptance is recorded separately in TESTS.MD.

Ollama lists `/api/tags`; LM Studio and generic providers list `/v1/models`. Generic URLs may include `/v1` already, including a path prefix. Discovery accepts only absolute HTTP(S) URLs without embedded credentials, query strings or fragments, and does not follow redirects. Invalid endpoints, HTTP errors, malformed responses and responses larger than 4 MiB produce per-provider errors. Empty model arrays are valid; missing arrays and blank model IDs are errors. Duplicate raw IDs from a single provider are collapsed.

At most eight probes run per registry across simultaneous requests. Each discovery call has a shared deadline (default 1500 ms), including queue time, and preserves partial results in registration order. Unreachable, stalled, panicking or invalid providers never abort the other results. A provider that ignores cancellation retains its slot until it returns, but cannot hold up the HTTP response. `/api/models` always returns JSON arrays for `models` and `provider_status`, including when empty; endpoints remain internal.

---

## 3. Non-Functional Requirements

| Area                     | Requirement                                                                 |
|--------------------------|-----------------------------------------------------------------------------|
| Latency overhead         | < 100 ms added by Tether on top of provider time-to-first-token             |
| Portability              | linux/darwin/windows × amd64/arm64; pure Go; CGO_ENABLED=0                  |
| Binary                   | Single static executable with embedded frontend                             |
| Data                     | Fully relocatable via `$TETHER_HOME` or platform conventions                |
| Network                  | Default bind `127.0.0.1`; explicit config required for other interfaces     |
| Failure isolation        | One dead provider or one bad skill never blocks the rest of the system      |
| Context cancellation     | Browser disconnect cancels upstream provider request                        |
| Schema evolution         | SQLite `user_version` + pure-Go migrations                                  |

---

## 4. Data & Configuration

### 4.1 Path Resolution Order (single source of truth)
An explicit `ResolvePaths(tetherHomeOverride)` argument takes priority when supplied. Otherwise:

1. `$TETHER_HOME` (if set)  
2. Platform standard locations (XDG on Linux, Application Support on macOS, APPDATA on Windows)  
3. Directory containing the executable (portable / USB mode)

All other paths (config, DB, skills, logs) are derived from the resolved home.

Portable mode is selected by pointing `TETHER_HOME` (or the explicit function override) to the directory containing the executable. There is no portable-mode YAML key: paths must be resolved before config is read. Relative explicit overrides resolve against the working directory. `--config` changes only the config filename and leaves data paths unchanged.

Platform locations are `%APPDATA%/tether` on Windows, `~/Library/Application Support/tether` on macOS, and `$XDG_DATA_HOME/tether` (otherwise `~/.local/share/tether`) on Linux. Relative platform location variables are ignored. An unavailable platform location falls back to the executable directory. A filesystem error at a selected location is reported instead of silently selecting another location.

### 4.2 Directory Layout (after resolution)
```
$TETHER_HOME/
├── config.yaml
├── data/
│   └── tether.db
├── skills/
│   └── <skill-name>/
│       └── skill.yaml
└── logs/           # optional
```

### 4.3 Config Precedence
Environment variables > `config.yaml` > compiled defaults.

Missing config file → write defaults and continue (fail-safe).

Supported environment overrides are `TETHER_HOME` for all derived paths, `TETHER_LISTEN` for the listen address, and `TETHER_DEV` for developer mode. Explicit `--listen` and `--dev` flags override loaded values. Phase 1 has no independent data-directory setting or environment variable.

Loading a missing config creates its parent directory and writes compiled defaults without persisting environment overrides. Existing files are never truncated or replaced; malformed YAML, multiple YAML documents, invalid effective listen addresses, and nonpositive discovery timeouts return errors. Empty YAML uses defaults; unknown keys, including nested keys, are ignored. Listen addresses require a numeric port from 0 through 65535 (0 allows an ephemeral port).

### 4.4 Skills Format (v0 – stable)
```yaml
name: string                 # required, unique within library
description: string          # required, shown to model + UI
version: string              # semver recommended
trigger: string              # optional, e.g. "/search"
system: |                    # optional system prompt fragment
  ...
tools:                       # optional array of tool definitions
  - name: string
    description: string
    parameters:              # JSON Schema object
      type: object
      properties: ...
      required: [...]
runner: none                 # future: "shell" | "python" | ...
enabled: true                # optional, default true
```

---

## 5. API Contract (v0.2)

Phase 4 enables conversation creation/list/detail and end-to-end SSE chat. Creation returns 201 metadata, list returns `{conversations:[]}`, and detail returns `{conversation, messages:[]}`. Creating a conversation requires a currently available namespaced model. Model switching always creates a new record. Validation failures use typed JSON errors; inference failures use SSE error events. One active stream per conversation is permitted (409 otherwise). User messages are saved before inference; complete assistant messages are saved before done, and interrupted responses are saved with partial=true. Tool/slash execution remains deferred.

All error responses:
```json
{ "error": { "code": "string", "message": "string" } }
```

| Method | Path                         | Purpose                                      |
|--------|------------------------------|----------------------------------------------|
| GET    | `/api/health`                | Liveness + basic info                        |
| GET    | `/api/models`                | Models + per-provider status                 |
| GET    | `/api/conversations`         | List conversations (newest first)            |
| POST   | `/api/conversations`         | Create conversation `{ "model_id": "..." }`  |
| GET    | `/api/conversations/{id}`    | Conversation metadata + messages             |
| POST   | `/api/chat/stream`           | SSE stream (see event types below)           |
| GET    | `/api/skills`                | List loaded skills                           |
| GET    | `/api/debug/*`               | Only in developer mode                       |

### SSE event types
- `event: token`     data: `{"content":"..."}`  
- `event: tool_call` data: tool call payload  
- `event: tool_result` data: `{"tool_call_id":"...","name":"...","content":"...","is_error":true}`
- `event: error`     data: `{"code":"...","message":"..."}`  
- `event: done`      data: `{}` or final usage  

---

## 6. Success Criteria for v0.1 / v0.2

- `CGO_ENABLED=0 go build` produces a working binary.  
- Discovers models from Ollama + at least one other provider (or custom endpoint).  
- User can create a conversation, stream a reply, refresh the page, and see history.  
- Model switch creates a new conversation; old one remains intact.  
- Skills directory is bootstrapped; at least one example skill loads.  
- Malformed skill does not crash the process.  
- Dead provider does not prevent listing of other providers.  
- `--dev` serves live frontend and reloads skills on change.  
- Copying binary + `$TETHER_HOME` to another machine works (providers may need URL adjustment).

---

## 7. Explicitly Out of Scope (v0.x)

- Multi-user auth / multi-tenancy  
- Cloud provider first-class support (OpenAI, Anthropic, etc.)  
- Automatic model downloading or weight management  
- Complex multi-step agent loops beyond basic tool calling  
- Electron / heavy desktop wrappers (Tauri may be considered later)  
- The user-requested lightweight Windows WebView2 host is supported; native Linux/macOS shells and installers remain outside this change.
- Loading arbitrary Go plugins at runtime  
- Mobile clients  

---

## 8. Design Invariants (must not be broken)

1. Model ID is immutable on a conversation after the first message.  
2. Frontend never contacts model providers directly.  
3. Discovery failures are partial and reported, never fatal.  
4. Skills are data; core binary does not embed skill logic.  
5. All outbound calls respect context cancellation.  
6. Path resolution has exactly one implementation.  

These invariants exist so that future changes remain local and low-risk.
