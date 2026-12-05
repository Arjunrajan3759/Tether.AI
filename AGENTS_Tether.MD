# AGENTS_Tether.MD
# Binding rules & implementation contract for any agent (Codex, Claude, Cursor, etc.)

**Project:** Tether.AI  
**Stack:** Go (backend) + Svelte 5 (frontend)  
**Invariant:** Local-first, portable, low-latency chat for any OpenAI-compatible local model provider + filesystem skills.

This file is the contract. Code that violates Absolute Rules is incorrect even if it “works” on the original machine.

---

## 1. Absolute Rules (never violate)

1. **Portability is non-negotiable**  
   - Zero hard-coded absolute paths, usernames, home directories, or machine-specific values.  
   - All application home paths resolve through the single `config.ResolvePaths()` function: explicit function override → `$TETHER_HOME` → platform location (including XDG on Linux) → binary-adjacent fallback.  
   - Binary + data directory must be copyable to another OS/arch and run without source changes.

2. **No CGO**  
   - `modernc.org/sqlite` only.  
   - CGO is forbidden. If a library requires it, find a pure-Go alternative or drop the feature.

3. **Interface-only modularity**  
   - Packages communicate only through interfaces defined in their own package or a thin `internal/types` if shared.  
   - New providers = new file that implements `discovery.Provider` + `init()` registration.  
   - Never add a `switch providerName` in server or runtime code.

4. **Single static binary**  
   - Production build embeds the Svelte `dist/` via `go:embed`.  
   - No external Node runtime required for end users.
   - The user-requested Windows desktop option (`--desktop`) hosts those assets in the installed Microsoft WebView2 Runtime using pure-Go bindings. The same process runs the loopback backend; closing the window cancels chat and drains HTTP before SQLite closes. Linux/macOS retain the portable server mode without a CGO desktop dependency.
   - Windows desktop launches now use a supervisor with a kill-on-close Job Object. Its suspended worker is contained before execution; after graceful backend/store shutdown, all remaining owned renderer/model descendants are terminated and the job is verified empty. No process-name/global-port killing is permitted. The installed Tether command defaults to desktop plus --managed-ollama, which starts a private Ollama daemon on an ephemeral loopback endpoint and stops it with the app. Independently started Ollama services remain untouched, as selected by the user. Model weights stay under Ollama's own cache policy; provider/runtime wire logic is unchanged.

5. **Developer mode is first-class and isolated**  
   - `--dev` / `TETHER_DEV=1` changes only:  
     - static file root (live `web/` vs embed)  
     - enables fsnotify on skills  
     - exposes `/api/debug/*`  
   - Dev mode must not alter conversation semantics, provider logic, or data formats.

6. **Mid-chat model switch = new conversation (hard rule)**  
   - Selecting a different model always calls `POST /api/conversations`.  
   - Never mutate an existing conversation’s model_id after messages exist.  
   - Never attempt KV-cache or context transplant.

7. **Skills are pure data**  
   - Skills live on disk as YAML (+ optional scripts).  
   - Core binary never requires recompilation to add/edit a skill.  
   - Skill execution (when runners exist) is best-effort and failures are returned as tool errors, never panics.

8. **OpenAI-compatible is the only wire protocol**  
   - Every provider is reached through the same `runtime.Client`.  
   - Provider-specific differences belong in discovery (model listing) or thin request adapters, never in the streaming core.

9. **Security defaults**  
   - Listen on `127.0.0.1` by default.  
   - No authentication in v0.1 (single-user local tool).  
   - Skill runners inherit process privileges; this must be documented, never hidden.

10. **Documents are source of truth**  
    - Any change to interfaces, path logic, conversation creation rules, or skill format requires simultaneous updates to `ARCH.MD`, `SPECS.MD`, and this file.

11. **Explicit context cancellation**  
    - Every outbound HTTP call, discovery probe, and stream must respect `context.Context`.  
    - Client disconnect must cancel the upstream provider request.

12. **No global mutable registries after startup** (except deliberate hot-reload)  
    - Provider list is fixed after `main` initialises.  
    - Skills registry may be replaced atomically on reload; readers must see a consistent snapshot.

---

## 2. Hardening Rules (added after design attack)

These exist because the original design had latent failure modes that would produce non-trivial debugging for agents.

### 2.1 Discovery
- Discovery is **concurrent, bounded, and partial-result**.  
- Each provider probe has a hard timeout (default 1500 ms).  
- A failed provider returns an empty list + error; it never aborts the whole discovery.  
- Model IDs are **namespaced**: `{provider}/{raw-id}` (e.g. `ollama/llama3.2:latest`).  
  This prevents collisions when two providers expose the same name.
- The frontend never sees internal `Endpoint` fields.
- Phase 2 uses a shared limit of eight in-flight probes per registry, across concurrent requests. The configured timeout (default 1500 ms) includes queue time and bounds the entire discovery call. Results are returned in registration order.
- A provider that ignores cancellation cannot delay the response; its probe retains its slot until it returns. Provider implementations must honor context cancellation. Provider panics and invalid namespaced results become per-provider errors.
- Ollama and LM Studio register in their own files via `init()`. Startup-only endpoint replacement uses the optional `discovery.EndpointProvider` interface; an empty built-in URL disables that provider. All registration/configuration is rejected after freeze.
- Phase 9 also registers llamacpp, localai, textgen (text-generation-webui), koboldcpp and tabbyapi in their own files. Each delegates OpenAI model listing to GenericProvider and supports the same startup endpoint replacement. Config keys under providers use those names; empty disables a probe. Shared default ports do not identify a server, so disable unused entries or set distinct URLs. No server/runtime provider dispatch or new inference protocol is introduced.
- Release cross-builds use scripts/build.go (CGO_ENABLED=0, linux/darwin/windows x amd64/arm64), verifying artifact build settings. All application paths, skill formats, Store/Client/Provider/Registry contracts and SQLite schema remain unchanged in Phase 9.

### 2.2 Runtime / Streaming
- One shared `runtime.Client` implementation for all OpenAI-compatible endpoints.  
- Streaming uses SSE as the primary transport.  
- Upstream response body is read with a bufio scanner or json decoder that yields on every token/chunk.  
- On client disconnect the context is cancelled and the upstream request is aborted.  
- Partial assistant messages are still persisted (with a flag or system note) so the UI does not lose data on network blips.
- Phase 4 wires CRUD and SSE through Store, ModelResolver and Client interfaces. Resolution probes only the owning provider. Model routing accessors stay backend-only and never become JSON fields. Concurrent streams for the same conversation return 409.
- User messages are saved before inference, complete assistants before done, and interrupted assistants with Partial=true. Partial persistence uses a separate bounded three-second context; inference still cancels immediately on disconnect. Phase 7 adds the tool surface and slash interception; script execution remains deferred.

### 2.3 Conversation Store
- Schema is versioned (`PRAGMA user_version`).  
- Migrations are pure-Go functions applied on open.  
- `model_id` is stored on the conversation and is immutable after the first message.  
- Message append is transactional.  
- Soft-delete or archive is preferred over hard delete in v0.1.
- Phase 3 fixes `model_id` at creation: Store has no model-update operation, and a SQLite trigger rejects changes even through direct SQL. This also protects empty and system-only conversations and satisfies the required immutability after the first non-system message.
- Append inserts a message and updates conversation recency in one transaction; failure rolls both back. Message order is insertion order, independent of supplied timestamps. Partial flags are persisted as data for the streaming lifecycle.
- Only `internal/conversation` imports the SQLite driver or opens SQL connections. Main passes the resolved DBPath into `conversation.Open`, then closes the store on exit. Newer schema versions are rejected without downgrade; migrations and user_version updates are transactional.
- Automatic conversation names use a whitespace-normalized excerpt of the first user message (at most 60 Unicode characters), committed with that append. New empty chats display New chat. Existing empty/default/model-name titles are repaired on open from their first user message, without changing model IDs, message history or timestamps. Explicit custom names are preserved. No additional inference call or schema/interface change is needed; the sidebar keeps the model on its second line.

### 2.4 Skills
- Loader is strictly validating: malformed YAML → skip + log, never crash.  
- Slash-command matching is exact prefix on the first token after leading `/`.  
- Tool definitions are passed to the model only if the chosen provider/model is known to support tools; otherwise they are omitted (graceful degradation).  
- Runners (future) are opt-in per skill and disabled by default in config.
- Enabled skills without a trigger provide always-on system fragments, in library order, from one atomic snapshot per request. A skill with a slash trigger contributes its system instructions only on the turn that invokes that exact trigger. This prevents example-echo or other command-specific prompts from overriding normal chat. Fragments are transient and never stored as history; disabled skills are omitted. Tool offerings retain their existing capability-gated behavior; runners remain inactive.
- Phase 7 matches the exact first slash token (including Unicode whitespace boundaries), injects a matched-skill system note before inference and sends the arguments as user text. The original command remains in stored history. No skill-specific Go dispatch or forced execution is introduced.
- Tool support comes from explicit discovery capabilities or `tool_support` overrides keyed by namespaced model ID; unknown and false omit the tools field. Runtime remains provider-agnostic and uses OpenAI function-tool envelopes and indexed streamed deltas.
- Tool calls and results are persisted through schema version 2. No scripts execute: completed calls receive an explicit runner_unavailable tool result, without an automatic follow-up model loop. Interrupted calls remain partial, and incomplete/unsupported tool history is flattened to text on replay.
- Loader rejects non-JSON-compatible YAML data before publication. Snapshot returns detached nested tool schemas; Reload serializes writers and atomically replaces the complete library. Production loads once; developer mode uses fsnotify directory watches and debounced Reload through a narrow Reloader interface. The watcher receives the resolved SkillsDir and closes on shutdown. Watch/reload failures are logged without stopping chat.
- Phase 8 serves Vite/HMR in developer mode, with optional YAML dev_frontend (default http://127.0.0.1:5173, ignored in production). GET /api/health adds a dev boolean for the small UI indicator; GET /api/debug/status remains developer-only. TETHER_DEV_API configures only Vite's API proxy target. No conversation, skill, or storage format changes occur.

### 2.5 Frontend / API contract
- All API responses use a consistent envelope or clear typed JSON.  
- Error responses always contain `{ "error": { "code": "...", "message": "..." } }`.  
- Model list endpoint returns both `models` and `provider_status` so the UI can show “Ollama unreachable”.  
- SSE events are typed: `token`, `tool_call`, `tool_result`, `error`, `done`. Tool-call events carry cumulative snapshots keyed by call ID; tool-result events carry tool_call_id, name, content and is_error.
- Phase 5 uses same-origin fetch for every model/conversation/chat request. A model change creates a new conversation; the selected conversation ID and theme preference are remembered locally, with history reloaded from Store through the API. Browser SSE parsing is incremental and ignores unknown event types. Message content is rendered as text, never unsanitized HTML.
- The light/dark toggle stores only a UI theme preference alongside the selected conversation ID in localStorage. Initial theme uses the saved preference or OS color scheme before paint. Semantic CSS variables cover the complete shell, errors and tool cards. Desktop renderer storage derives from Paths.DesktopProfileDir() under DataDir; the desktop host receives that resolved path and has no independent home policy. Its sole JavaScript binding closes its own window.

### 2.6 Configuration
- Config loading is fail-safe: missing file → write defaults and continue.  
- Unknown YAML keys are ignored (forward compatibility).  
- Environment variables override file values with clear precedence documented in ARCH.MD.
- Portable mode uses an explicit home override or `TETHER_HOME` pointing to the executable directory; there is no portable-mode YAML key. Paths are resolved before loading YAML.
- All data paths derive from that home; no independent data-directory YAML key or environment variable exists in Phase 1. `--config` changes only the config filename.
- Relative explicit home/config overrides resolve against the working directory. Relative platform location variables are ignored; unavailable platform locations fall back to the executable directory. Filesystem failures at the selected location return errors, without silently relocating data.

### 2.7 First-run & bootstrap
- First run must succeed with zero user configuration when at least one provider is reachable.  
- Skills example directory is copied only if the target skills dir is empty.  
- DB and config are created automatically.

---

## 3. Implementation Order (mandatory for agents)

Agents must follow this sequence to avoid circular dependencies and large rewrites:

1. `internal/config` + portable path resolution + defaults  
2. `internal/discovery` (interface + Ollama + generic OpenAI-compatible)  
3. `internal/runtime` (single streaming client)  
4. `internal/conversation` (SQLite schema + store)  
5. `internal/skills` (loader + registry, no runners yet)  
6. `internal/server` (chi, health, models, conversations, SSE chat)  
7. Minimal Svelte 5 shell (model selector → chat → streaming)  
8. Developer mode (live static + fsnotify)  
9. Additional providers  
10. Skill slash-command intercept + basic tool injection  

Never implement UI features before the corresponding backend endpoint exists and is tested with curl/httpie.

---

## 4. Testing expectations (minimum)

- Each provider has a unit test with `httptest`.  
- Store has tests for create / append / list / restart survival.  
- Skill loader has tests for valid, malformed, and missing files.  
- SSE handler has a test that consumes a fake upstream stream.  
- `go test ./...` must pass with CGO_ENABLED=0.

---

## 5. Forbidden patterns (instant rejection)

- `os.UserHomeDir()` scattered outside `config` package  
- Hard-coded `localhost:11434` inside any handler  
- Global `var models []Model` mutated from multiple goroutines without sync  
- Frontend calling `http://localhost:11434` directly  
- Changing a conversation’s model after messages exist  
- Panicking on malformed skill YAML  
- Using `database/sql` with a CGO driver  
- Embedding the entire `web/` source tree instead of `web/dist`  

---

## 6. When an agent is uncertain

1. Prefer the more portable, interface-based, pure-Go solution.  
2. Add the smallest possible surface that satisfies the Absolute Rules.  
3. Update ARCH.MD + SPECS.MD in the same change.  
4. Prefer explicit error returns over logging + continuing with undefined state.  

This contract exists so that implementation produces only small, local errors that an agent can fix without architectural rework.
