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

### Attachment foundation (Phase M1)
- The multimodal extension is defined in `AGENTS+SPECS+ARCH+PHASES+TEST_input.MD`. Its M1 foundation adds schema 3 without changing Store/Client/Provider/Registry signatures or existing message formats.
- Parent SQLite ownership takes precedence over the proposed attachment/store.go layout: only conversation owns SQL connections, metadata operations and the versioned migration. attachment owns filesystem paths derived from the resolved DataDir and talks through its Repository interface.
- M1 upload APIs stage allowed documents/images as processing with empty extracted parts. No extractors, background extraction workers, image inference, prompt assembly or frontend upload UI are enabled. Audio/video remain rejected. Extraction, capability gates and aggregate quotas remain in their specified later phases.
- Files use generated IDs and sanitized names; metadata stores only slash-separated paths relative to DataDir. Upload admission checks extension, declared MIME and a bounded content prefix. The configured per-file cap defaults to 80 MiB and is enforced independently of declared length; temporary files are cleaned on rejection/cancellation. Unknown-length streams can write at most the cap, with one additional byte read only into memory to detect overflow.
- Upload/list/get/delete attachment APIs require both local and remote addresses to be 127.0.0.1. HTTP multipart parsing streams directly into attachment storage, accepts exactly one file field and has a 30-second read deadline.
- Production chat deletion/clear goes through attachment orchestration after existing active-stream cancellation. Files are staged by rename, metadata deletion remains transactional, failed transactions restore files, and startup reconciles interrupted operations against committed metadata. The SQLite Deleter alone manages metadata; the application routes through the service for filesystem cleanup.
- M1 attachment mutations are serialized with a context-aware service gate. It is an upload/deletion gate, not the later extraction concurrency limit. Runtime/provider logic, desktop process ownership and user-selected data homes are unchanged.

### Text/PDF extraction (Phase M2)
- M1's staging-only statements describe the historical foundation. M2 enables two fixed extraction workers through a startup-frozen Extractor registry; only registered text/PDF MIME types are queried. SQLite remains exclusively in conversation, with additive QueuedAttachments and CompleteAttachment repository operations; schema stays 3.
- Extraction runs outside the mutation gate, honors cancellation, and has a 20-second work deadline. Delete/remove/clear block matching new work, cancel and await active extraction including final persistence, then perform the existing file/metadata removal. Close cancels and joins workers before SQLite closes. Pending/processing M1 text/PDF files resume on startup.
- Default limits are 50 PDF pages, 128 KiB extracted text per file, and 128 KiB total attachment prompt content. Positive bounded configuration overrides use attachments.max_pages/max_text_bytes/max_prompt_bytes. Truncation is explicit and included in byte budgets.
- The pure-Go PDF reader uses bounded lazy ReaderAt access, classic/xref-stream metadata, per-stream and aggregate decoded-byte limits, lexical/object/depth limits and context checks. It never decodes image pixels, resolves external links or invokes external programs. Unsupported/encrypted PDFs become visible error attachments; OCR is absent. No dependency or Go baseline change is required.
- Each chat request reloads attachments and includes only ready text parts as marked user-source blocks before the current question. Stored user messages stay unchanged; extracted content is not persisted into chat history, is never a system instruction, and image_url parts are always excluded. Blocks are rebuilt once per turn under a combined UTF-8 byte budget. Non-loopback chat requests do not receive attachment context.
- Frontend picker/drop controls upload text/PDF bytes only. Per-conversation chips, extraction status, removal and escaped text previews survive reopening history. Send waits for local text/PDF uploads/processing; navigation and model switching retain conversation isolation. Images/Office/audio/video and aggregate quotas remain in M3–M5.

### Images and vision gating (Phase M3)
- M1/M2 exclusions describe their acceptance scope. M3 registers PNG/JPEG/GIF/WebP extraction in the existing two-worker lifecycle. Office, OCR, audio/video and aggregate quotas remain deferred.
- Image input defaults to 8 MiB and 16 MiPixels, with an 8192-pixel side ceiling. attachments.max_image_bytes/max_image_pixels may tighten these limits. At most eight image attachments are admitted per conversation; every turn considers that conversation's ready images.
- Decode configuration is checked before pixels. Normalized JPEGs are bounded to 1536 pixels on the longest edge and 512 KiB; JPEG thumbnails to 256 pixels and 64 KiB. GIF uses its first frame; animated WebP is rejected. Alpha composites onto white; metadata is stripped. Normalized data URLs and thumbnails persist in existing extracted JSON, with no schema/path change or derivative files.
- The startup-frozen vision registry gives explicit vision_support configuration highest priority. Explicit supports_vision=false discovery metadata vetoes heuristics; true metadata or conservative known model families may enable vision. Unknown models default false. Models API metadata exposes the computed decision without changing provider-owned maps.
- Only a capable conversation model receives validated image parts. Text-only models receive a marked omission notice. runtime.Message adds optional ContentParts; legacy Content still serializes as a string, the Client interface and streaming decoder stay unchanged, and runtime validates bounded local JPEG data URLs without provider/model branching.
- WebP decoding uses locally retained BSD-licensed pure-Go x/image decoder packages with provenance in internal/attachment/imagecodec/PROVENANCE.md. No external module requirement, CGO dependency or Go baseline change is introduced. Original relative files and cancellation/deletion ownership remain unchanged.

### Office extraction (Phase M4)
- M4 registers a pure standard-library Office extractor in the existing two-worker registry for DOCX/PPTX/XLSX. No schema, Repository, Store, runtime, provider or path contract changes are needed. Earlier Office exclusions describe their phase's acceptance scope; audio/video and aggregate quotas remain deferred.
- ZIP central-directory preflight bounds indexing before archive/zip allocation: at most 4096 entries and 8 MiB directory metadata, at most 16 MiB expanded per entry and 64 MiB total declared/actually read data per extraction. Unsafe/duplicate names, encrypted/split/ZIP64 packages and unsupported compression fail visibly. Entries are never written to disk.
- XML reads enforce 128 nesting levels and 500000 tokens per part, reject directives/custom entities, and check cancellation on reads/traversal. Required main content type and root relationships must match the extension. External relationships are never fetched; external required slide/sheet targets fail. Only conventional OOXML main/slide/worksheet locations are supported.
- attachments.max_pages applies to DOCX explicit/rendered page breaks, PPTX presentation-order slides and XLSX workbook-order worksheets. DOCX physical pagination is unavailable without layout rendering; max_text_bytes and archive limits still bound documents with no breaks. Text and truncation notices share the existing per-file byte budget; filename/page markers and total prompt budget remain enforced by attachment.Prompt.
- DOCX includes body/table text; PPTX includes slide text; XLSX includes shared/inline strings and cached cell values, with sheet/cell labels. Formatting, headers/footers/notes, OCR and formula evaluation are absent. No external programs, document network resolution or new dependencies are introduced. Existing picker/drop/status/previews and Send waiting now include the three Office MIME types.

### Attachment quotas and hardening (Phase M5)
- New always enables logical attachment quotas: 500 MiB per conversation and 2 GiB across the resolved data home. Optional startup-only ConfigureLimits and YAML attachments.max_conversation_bytes/max_total_bytes accept positive values up to 1 TiB. Lowering quotas preserves existing content and rejects further uploads until room is available; quota failures are typed HTTP 507 errors with removal guidance.
- Charges include original bytes plus a conservative prepared-JSON/metadata allowance per record: text allowance is 6*max_text_bytes + 128*(max_pages+2) + 4096; image allowance is base64 capacity for the 512 KiB prepared JPEG and 64 KiB thumbnail plus 4096. Larger existing extracted JSON is charged in full. Reservations persist logically through metadata, including empty/error files, and release on successful removal. This bounds prepared-data growth and record accumulation without a new schema or quota cache. It is logical admission accounting, not a filesystem free-space measurement; SQLite allocated pages, backups and unrelated files are outside it.
- conversation implements additive AttachmentUsage and ListAttachmentFiles repository methods. Usage aggregates original/prepared byte charges without returning payloads to Go. Image-count admission and chat deletion/clear request metadata only. All SQL remains in conversation and all storage paths remain in attachment/config; Store/Client/Provider signatures and schema 3 are unchanged.
- The service mutation gate serializes usage checks, temporary writes, metadata commit and rollback. Unknown/misreported-size streams stop at the smallest file/image/quota cap; the one-byte overflow sentinel is memory-only. Failed uploads do not retain charges/files. Existing deletion recovery and cancel/join ordering remain intact. Data homes have one active owning application process; cross-process concurrent writers are unsupported.
- Two extraction workers remain fixed. attachments.extraction_timeout defaults to 20s and may tighten to 1ms; timeout/cancellation become actionable bounded error messages. Part counts, metadata and serialized prepared output are capped before persistence so extraction cannot outgrow its allowance. Existing per-file/page/text/prompt/image bounds and visible truncation notices remain in force. Audio/video stay rejected; no external extractor feature is enabled.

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
- The user-requested Delete chat/Clear all actions permanently delete conversations and messages atomically. The separate conversation.Deleter interface exposes Delete and Clear without expanding Store. Matching active streams are cancelled and awaited before removal; new matching work is blocked until commit. SQLite secure_delete is enabled. Fresh launches never delete history automatically.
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
- Branding uses the supplied local SVG lockup and a matching monochrome favicon. Light/dark semantic colors are strictly neutral onyx/white/grays, including focus, send, status and code surfaces; do not reintroduce green or warm-tinted tokens. The SVG remains intact and adapts via CSS inversion/blending.
- All API responses use a consistent envelope or clear typed JSON.  
- Error responses always contain `{ "error": { "code": "...", "message": "..." } }`.  
- Model list endpoint returns both `models` and `provider_status` so the UI can show “Ollama unreachable”.  
- SSE events are typed: `token`, `tool_call`, `tool_result`, `error`, `done`. Tool-call events carry cumulative snapshots keyed by call ID; tool-result events carry tool_call_id, name, content and is_error.
- The UI uses same-origin fetch for models/conversations/chat. Model selection creates a new conversation. Each launch opens a fresh view; only model/theme preferences persist locally, not an active conversation ID. History stays in the sidebar until explicitly deleted. Streams, drafts, errors and tool updates are scoped by conversation so navigation never redirects a reply. Leaving a chat does not cancel its stream; stopping, deleting, page teardown or shutdown does.
- Assistant Markdown is parsed with marked and sanitized with DOMPurify before HTML rendering. Remote media and active HTML are blocked; user messages remain plain text. Fenced code blocks show language labels, syntax highlighting and exact-text Copy buttons; whole replies are also copyable. Model listbox and scrollbars use theme tokens and keyboard navigation.
- The light/dark toggle stores only a UI theme preference alongside the selected model ID in localStorage. Initial theme uses the saved preference or OS color scheme before paint. Semantic CSS variables cover the complete shell, errors and tool cards. Desktop renderer storage derives from Paths.DesktopProfileDir() under DataDir; the desktop host receives that resolved path and has no independent home policy. Its sole JavaScript binding closes its own window.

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
