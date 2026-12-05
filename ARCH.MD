# ARCH.MD
# Tether.AI – End-to-End Architecture (Hardened)

**Version:** 0.2  
**Status:** Binding design baseline.  
**Rule:** Implementation must stay faithful to this document. Interface or semantic changes require coordinated updates to SPECS.MD and AGENTS_Tether.MD.

---

## 1. Design Attack Summary (why this version exists)

Original design had these latent failure modes:

| Failure mode                              | Impact                                      | Mitigation in 0.2                          |
|-------------------------------------------|---------------------------------------------|--------------------------------------------|
| Non-namespaced model IDs                  | Collisions across providers                 | `{provider}/{raw-id}` mandatory            |
| Unbounded discovery probes                | Slow startup / hung requests                | Per-provider timeout + concurrent fan-out  |
| Global mutable provider list              | Race conditions                             | Immutable after init; skills use atomic swap |
| No schema versioning                      | Future migrations become ad-hoc             | `PRAGMA user_version` + migration funcs    |
| Frontend could see internal endpoints     | Accidental direct calls / leakage           | Endpoint field never serialised to JSON    |
| Streaming without cancellation            | Orphaned upstream requests                  | Context derived from HTTP request          |
| Skill loader crash on bad YAML            | One bad file kills the process              | Skip + log; never panic                    |
| Tool calling assumed always available     | Broken requests to models without tools     | Capability flag + graceful omission        |
| Path logic scattered                      | Portability bugs hard to find               | Single `config.ResolvePaths()`             |
| Config missing → hard failure             | Bad first-run experience                    | Fail-safe write of defaults                |
| No provider status in model list          | UI cannot explain empty lists               | `provider_status` array alongside models   |
| SSE untyped                               | Fragile frontend parsing                    | Explicit event types: token/tool_call/error/done |

The architecture below is deliberately narrow and defensive so that remaining errors stay local and small.

---

## 2. High-Level System Context

```
┌─────────────────────────────────────────────────────────────────────┐
│                           User Machine                              │
│                                                                     │
│  ┌──────────────┐            HTTP + SSE           ┌──────────────┐  │
│  │   Browser    │◄───────────────────────────────►│ Tether.AI    │  │
│  │  (Svelte 5)  │                                 │   Binary     │  │
│  └──────────────┘                                 │              │  │
│                                                   │  Server      │  │
│                                                   │  Discovery   │  │
│                                                   │  Runtime     │  │
│                                                   │  Skills      │  │
│                                                   │  Store       │  │
│                                                   └──────┬───────┘  │
│                                                          │          │
│                          ┌───────────────────────────────┼──────┐   │
│                          ▼                               ▼      ▼   │
│                   Ollama / LM Studio / llama.cpp / LocalAI / custom │
└─────────────────────────────────────────────────────────────────────┘
```

Tether.AI never owns model weights or implements inference. It is a discovery + session + streaming proxy + skill layer. The user-requested managed desktop launch can own an installed Ollama daemon's process lifetime, while inference and cache policy remain Ollama's responsibility.

---

## 3. Package Layout (final)

```
tether.ai/
├── cmd/tether/
│   └── main.go                    # flags, ResolvePaths, bootstrap, serve
├── internal/
│   ├── config/
│   │   ├── config.go              # struct + load + defaults
│   │   └── paths.go               # **only** place path resolution lives
│   ├── discovery/
│   │   ├── provider.go            # interface + Model type + Register
│   │   ├── registry.go            # concurrent DiscoverAll with timeouts
│   │   ├── ollama.go
│   │   ├── lmstudio.go
│   │   ├── llamacpp.go
│   │   ├── localai.go
│   │   ├── generic.go             # config-driven OpenAI-compatible
│   │   └── status.go              # ProviderStatus type
│   ├── runtime/
│   │   ├── client.go              # single OpenAI-compatible streaming client
│   │   └── types.go               # ChatRequest, Chunk, Message, Tool
│   ├── skills/
│   │   ├── types.go
│   │   ├── loader.go              # strict YAML, skip-on-error
│   │   ├── registry.go            # atomic snapshot
│   │   └── slash.go               # MatchSlash helper
│   ├── conversation/
│   │   ├── types.go
│   │   ├── store.go               # interface
│   │   ├── sqlite.go              # modernc.org/sqlite implementation
│   │   └── migrate.go             # versioned migrations
│   ├── server/
│   │   ├── server.go              # chi router assembly
│   │   ├── handlers_models.go
│   │   ├── handlers_conversations.go
│   │   ├── handlers_chat.go       # SSE
│   │   ├── handlers_skills.go
│   │   ├── handlers_debug.go      # gated by dev mode
│   │   └── static.go              # embed vs live
│   └── devmode/
│       └── watcher.go             # fsnotify → skills.Reload
├── web/                           # Svelte 5
│   ├── src/
│   ├── package.json
│   └── ...
├── skills/                        # example skills (copied on first run if empty)
├── configs/
│   └── config.example.yaml
├── AGENTS_Tether.MD
├── SPECS.MD
├── ARCH.MD
├── go.mod
└── Makefile
```

---

## 4. Core Types & Interfaces (stable contract)

### 4.1 discovery

```go
type Provider interface {
    Name() string
    Discover(ctx context.Context) ([]Model, error)
}

type Model struct {
    ID         string            `json:"id"`          // "ollama/llama3.2:latest"
    Name       string            `json:"name"`
    Provider   string            `json:"provider"`
    SizeBytes  int64             `json:"size_bytes,omitempty"`
    Family     string            `json:"family,omitempty"`
    Quant      string            `json:"quant,omitempty"`
    ContextLen int               `json:"context_length,omitempty"`
    Metadata   map[string]string `json:"metadata,omitempty"`
    // Endpoint is deliberately **not** exported to JSON
    endpoint   string
}

type ProviderStatus struct {
    Name    string `json:"name"`
    OK      bool   `json:"ok"`
    Error   string `json:"error,omitempty"`
    Latency int64  `json:"latency_ms,omitempty"`
}

// DiscoverAll runs all registered providers concurrently with per-call timeout.
func DiscoverAll(ctx context.Context, timeout time.Duration) ([]Model, []ProviderStatus)
```

Registration:
```go
func init() { discovery.Register(&OllamaProvider{}) }
```

Phase 2 retains `Provider`, `Model`, `ProviderStatus` and `DiscoverAll` unchanged. The package-level `Register`, `ConfigureEndpoint`, `Freeze` and `DiscoverAll` functions delegate to a default registry. `NewRegistry()` creates an independent registry with `Register(Provider) error`, `ConfigureEndpoint(name, baseURL string) error`, `Freeze()`, and `Discover(context.Context, time.Duration) ([]Model, []ProviderStatus)` methods. Its `Discover` method satisfies the server-owned `Discoverer` interface; handlers never select concrete providers.

Built-in files register Ollama and LM Studio automatically with defaults defined inside discovery. Startup configuration uses an optional interface, without provider-name switches in the registry:

```go
type EndpointProvider interface {
    Provider
    WithEndpoint(baseURL string) Provider // fresh copy, same Name
}
```

`ConfigureEndpoint` replaces a provider at startup; an empty URL removes that optional provider. Configuration and registration fail after explicit freeze or the first discovery call. Registered provider objects belong to the registry and callers must not mutate them. `ConfigureOllama` remains a compatibility wrapper. Main only supplies configured built-in endpoints and registers custom providers. A new provider file with init registration and its own default needs no changes to registry/server/runtime call sites.

Each registry owns a semaphore limiting total in-flight probes to eight across requests. A call creates one deadline context (1500 ms by default) covering queue wait and provider HTTP calls. Buffered result delivery lets the collector return on the deadline even if a provider ignores context; such a provider holds its slot until it actually returns, bounding stranded probe goroutines. Pending providers report timeout/cancellation; completed results survive. Results and statuses retain registration order. Panics and invalid namespaced model results become per-provider errors. Calls never cache or mutate a shared model slice.

Phase 9 adds independent init registrations in llamacpp.go, localai.go, textgen.go,
koboldcpp.go and tabbyapi.go. Each has a fixed Name and WithEndpoint returning a
fresh adapter; Discover delegates to GenericProvider. Config.Providers adds the
corresponding URL strings (llamacpp/localai/textgen/koboldcpp/tabbyapi). Main passes
these through ConfigureEndpoint before freeze, with no changes to handlers or
runtime. Defaults stay in discovery and match SPECS.MD. Empty strings disable
probes; overlapping default ports require disabling unused entries or assigning
distinct URLs. No server identification or non-OpenAI fallback is attempted.
Unknown tool support remains unknown. Provider/Store/Client/Registry signatures,
path resolution, skill data and schema 2 are unchanged.

Ollama decodes `/api/tags` metadata including size, family, quantization and context length when supplied. LM Studio delegates model listing to the generic `/v1/models` implementation. Generic URLs preserve a path prefix and avoid appending `/v1` twice. Shared HTTP decoding respects context, refuses redirects and non-HTTP(S)/credential/query/fragment URLs, limits responses to 4 MiB, and requires the expected model array. Empty arrays are valid; blank IDs and malformed responses are errors. Duplicate raw IDs are collapsed. No inference or streaming behavior is introduced by Phase 2.

### 4.2 runtime

```go
type Client interface {
    ChatCompletion(ctx context.Context, req ChatRequest) (<-chan Chunk, error)
}

type ChatRequest struct {
    Endpoint    string
    Model       string          // raw model name expected by the provider
    Messages    []Message
    Tools       []Tool          // may be empty
    Temperature *float64
    // ...
}

type Chunk struct {
    Content   string
    ToolCalls []ToolCall
    Err       error
    Done      bool
}
```

One concrete client handles all providers. The `endpoint` + raw model name come from the stored conversation + discovery metadata.

Phase 7 extends the reserved tool data surface without changing Store/Client/Registry method signatures. `internal/types` holds data-only ToolCall/ToolFunction contracts; runtime.ToolCall aliases that type, and conversation.Message gains optional ToolCalls and ToolCallID fields. Migration 2 adds tool_calls JSON text and tool_call_id text columns with empty defaults, preserving v1 records and the immutable model guard. Only conversation imports/opens SQLite.

The server builds slash context, system fragments and tool definitions from one Registry snapshot. Exact token matching uses Unicode whitespace boundaries. Matching adds a skill-selection system note and changes only the current inference user text to the arguments; the original command is saved. No built-in skill switch or executable runner is introduced. Nonmatched and disabled triggers are ordinary text. Enabled tool definitions are deduplicated by name in library order.

`Model.SupportsTools()` reads discovery metadata; Ollama maps an explicit capabilities array to supports_tools. Generic/LM Studio remain unknown unless configured. `Config.ToolSupport` (`tool_support` YAML map) is keyed by namespaced model ID, is copied into server Options at startup, and overrides discovery in either direction. Missing/false support sends no tools field, including for slash commands. Runtime has no provider/model-specific capability branches.

Runtime serializes tools as `{type:"function", function:{name,description,parameters}}`, matching the OpenAI Chat Completions function-tool wire format. Indexed deltas accumulate ID, name and JSON argument fragments, emitting cumulative ToolCall snapshots. At most 32 calls, 256-byte IDs and 1 MiB of aggregate tool name/argument data are accepted. Completed calls require unique nonempty IDs, offered function names and JSON object arguments. Unsolicited/malformed calls become stream errors; cancellation closes the same upstream request.

Server emits tool_call snapshots, persists the assistant's final calls, appends explicit runner_unavailable tool messages, emits tool_result events and then done. No runner or automatic follow-up inference executes. Tool errors are returned as data. Partial/disconnected calls retain their partial flag and available metadata. Replay forwards structured calls only with their contiguous result group; incomplete groups or disabled support become text. This also tolerates an interrupted/failed result write without forwarding dangling tool protocol messages.

The browser upserts tool-call snapshots by ID, displays name/arguments as escaped text with a native details disclosure, displays tool results, and refreshes from persisted history after completion. `tool_result` is an additive typed SSE event: `{tool_call_id,name,content,is_error}`; older frontends can ignore it. The unchanged generic POST /api/chat/stream request remains `{conversation_id,message}`.

Phase 4 implements OpenAIClient with a context-bound POST to `{Endpoint}/chat/completions` and incremental SSE decoding. Comments, CRLF, multiline data, `[DONE]`, finish_reason, provider errors and premature EOF are handled. Cancellation closes the upstream response and output channel; Phase 7 adds the tool-calling surface described above.

Backend-only `Model.Endpoint()`/`RawID()` methods preserve the existing JSON fields. `Registry.Resolve(ctx, modelID, timeout)` and package-level `ResolveModel` probe only the owning provider and return a current model or ErrModelUnavailable. Server Options receive Store, Client and a server-owned ModelResolver interface with that Resolve signature, alongside the existing Discoverer. Main wires these interfaces without provider switches.

Conversation POST checks current availability and returns 201 metadata. List returns `{conversations:[]}` and detail returns `{conversation, messages:[]}`. Invalid JSON/unknown keys return 400, missing records 404, unavailable creation models 422, and concurrent submissions to the same conversation 409. Chat saves the user before inference, persists completion before done, and saves interrupted output with Partial=true under a detached three-second context. Inference keeps the request context. Main cancels request contexts on shutdown and drains HTTP before closing storage. Skills system injection is Phase 6; slash/tools are Phase 7.

### 4.3 skills

```go
type Skill struct {
    Name        string
    Description string
    Trigger     string
    System      string
    Tools       []Tool
    Enabled     bool
    // runner fields reserved
}

type Registry interface {
    Snapshot() []Skill                    // consistent view
    Get(name string) (Skill, bool)
    MatchSlash(line string) (Skill, string, bool)
    Reload() error                        // atomic replace
}
```

Phase 6 uses the existing Registry interface without adding skill fields or changing YAML format. The loader validates each single-document YAML file, required fields, reserved runner values and JSON-compatible nested data; invalid entries are skipped with a warning. Missing libraries produce an empty snapshot. FileRegistry serializes Reload calls, publishes whole immutable snapshots with atomic.Value, and deep-copies nested schemas for callers without a JSON round trip. Filesystem library order is deterministic.

Chat obtains one Snapshot per request and matches the slash command against that same snapshot. Enabled triggerless skills prepend nonempty System fragments before history and the current user message. Triggered skills contribute System only when selected by the exact command match on this turn; the invocation note and argument stripping use that same match. This fixes global leakage of command prompts such as example-echo into ordinary chat. No provider/skill-name switch, heuristic or new YAML field is used. Fragments are never stored as history and do not multiply across turns. Enabled tool definitions retain existing offering/capability rules independently of prompt activation. The existing GET /api/skills returns all loaded skills including enabled state. Registry/Client/Store interfaces and schema are unchanged.

### 4.4 conversation

```go
type Store interface {
    Create(ctx context.Context, modelID, title string) (Conversation, error)
    List(ctx context.Context) ([]Conversation, error)
    Get(ctx context.Context, id string) (Conversation, []Message, error)
    Append(ctx context.Context, id string, msg Message) error
    // model_id is immutable from creation; model switches create another record
}

type Conversation struct {
    ID        string
    ModelID   string    // namespaced, immutable from creation
    Title     string
    CreatedAt time.Time
    UpdatedAt time.Time
}
```

SQLite schema is versioned. Migrations live in `migrate.go` and are applied on open.

Phase 3 preserves the Store method signatures. `Open(ctx, path) (*SQLiteStore, error)` accepts the absolute `Paths.DBPath` supplied by config and creates its parent directory if needed. It selects no user-home paths. `SQLiteStore.Close() error` releases the connection; main opens after config loading and defers Close. Only conversation owns `database/sql` connections and the blank import of `modernc.org/sqlite` (pinned at v1.29.10, retaining the Go 1.22 module baseline).

Schema version 1 contains:

| Table | Columns and constraints |
|-------|-------------------------|
| conversations | text primary key id, nonempty namespaced model_id, title, created_at, updated_at |
| messages | integer autoincrement sequence, unique nonempty text id, conversation_id foreign key, role, content, partial boolean, created_at |

Timestamps are UTC Unix nanoseconds stored as SQLite integers. Role and boolean checks are enforced in SQL, and a foreign key prevents orphan messages. An index on `(conversation_id, sequence)` supports ordered history; an index on `(updated_at DESC, id)` supports newest-first listing. A trigger rejects every actual change to model_id, including before the first message. This is deliberately stronger than the required post-first-message guard: Store exposes no model mutation, and model switches always create a new conversation.

Get reads metadata and history in one transaction. Append starts with a conversation recency update, then inserts the message in the same transaction; errors roll back both writes. Recency advances monotonically even if the wall clock moves backwards. Message order follows the database sequence rather than caller timestamps. Random 128-bit IDs are generated with crypto/rand when absent. The existing Message type stores partial responses without implementing any streaming behavior.

Automatic naming uses the existing title column and unchanged Store interface.
Create normalizes empty/New chat/model-ID/raw-model defaults to New chat. When
Append saves the first user message, it replaces only such default titles with a
whitespace-normalized excerpt (60 Unicode characters maximum, word boundary and
ellipsis for long messages) in that same transaction. Later turns and custom
titles stay unchanged. Failed inserts roll the title back with recency/history.
After schema migration, Open runs an idempotent data repair for legacy default
titles, using the first stored user message or New chat if absent. Repair changes
only title, preserving timestamps, model identity and messages; schema stays 2.
The frontend no longer supplies model names as titles and continues to render
model_id underneath the content title. No additional inference is requested.

The store uses one pooled connection, with foreign keys enabled, a 1500 ms busy timeout and FULL synchronous writes configured on every connection. Database paths are encoded as SQLite file URIs so spaces, Unicode, percent and fragment characters do not change the target filename or inject URI parameters. The default rollback journal is retained; copying a database should occur with the store closed.

Migrations are pure-Go functions executed in a transaction together with their user_version updates. A failure rolls back schema and version; reopening the current version is a no-op. Newer schema versions return ErrSchemaTooNew without downgrading. Other exported sentinel errors are ErrNotFound, ErrInvalidModelID and ErrInvalidMessage. All SQL operations use their supplied context. Phase 3 introduces no archive/delete API and does not wire conversation HTTP or streaming handlers.

---

## 5. Critical Flows (implementation must match)

### Attachment foundation — Phase M1

Startup opens the existing conversation store and applies migration 3, which adds
an attachments table and conversation index without rewriting messages/models.
`attachment.New(ctx, paths.DataDir, store, maxFileBytes)` receives the resolved
data directory. Only conversation opens SQLite; it implements the attachment-owned
Repository interface in attachments.go and keeps migration 3 in migrate_attachments.go.
The proposed attachment/store.go/migrate.go locations in the feature sketch are
thus implemented under the existing SQL owner, preserving the parent contract.

Attachment metadata includes ID, conversation ID, sanitized filename, canonical
MIME, byte size, relative path, pending/processing/ready/error state, error text,
extracted parts and creation time. Relative paths follow
`attachments/{conversation_id}/{attachment_id}_{sanitized_filename}` under DataDir
and are omitted from HTTP JSON. SQL constraints reject absolute/traversing paths;
filesystem access additionally checks canonical IDs/paths and rejects symlinks.

The service validates the declared extension/MIME and up to 512 signature bytes
before creating a file. It streams to a private temporary file, writes at most
`attachments.max_file_bytes` (default 83886080), and reads an overflow sentinel
only into memory. Known oversize service uploads are rejected before reading.
The HTTP envelope has a separate 64 KiB multipart overhead allowance; Content-Length
is not trusted as the file size. Exactly one file field is accepted. Rejected,
interrupted and canceled uploads remove temporary files and uncommitted metadata.

Successful uploads persist pending then conditionally transition to processing.
In this foundation phase, processing means staged for the future extractor phase;
no worker is active and extracted is empty. Conditional SQL transitions allow
pending to processing/error and processing to ready/error, with terminal states.
No attachment is assembled into inference in M1; existing chat payloads stay
unchanged, including the tool and slash-command paths.

The server receives an AttachmentService interface, exposes upload/list/metadata/
delete endpoints, and denies attachment resources unless both socket addresses
are 127.0.0.1. It uses streaming MultipartReader rather than ParseMultipartForm,
so multipart parsing does not spill files into a separate system temporary home.
A 30-second body read deadline bounds slow uploads. No raw download endpoint is
enabled in M1. Audio/video remain disabled, and no document/image decoding occurs.

The service serializes attachment mutations with a context-aware gate. Existing
Delete chat/Clear all first cancel and await matching streams, then use the service
to stage file renames and perform the existing metadata deletion transaction.
Failure restores staged files; success unlinks them. Cleanup errors are explicit.
On startup, .upload-* files and unreferenced owned files are removed; .deleting
files are restored or removed according to committed metadata. This is recovery
across process interruption, not a cross-filesystem atomic transaction. No new
background lifetime or desktop shutdown dependency is introduced.

Extraction, aggregate quotas and extraction concurrency/timeout policy remain
reserved for M2–M5. The configured M1 limit controls individual uploaded bytes only.

### Text and PDF extraction — Phase M2

After constructing the attachment service, main calls EnableExtraction with the
configured limits and Text/PDF implementations. This freezes a private registry
and starts exactly two workers; no worker/goroutine is created per upload. Workers
claim up to three candidate metadata rows under the mutation gate and job mutex,
then release the gate while parsing. The registered MIME set is supplied to the
repository as bound query parameters; conversation does not dispatch extractors.
The existing schema-3 extracted/error/status columns store atomic completion.
Idle workers wait on a bounded notification channel rather than polling SQLite.
Uploads and job/removal completion wake the pool; errors use a bounded retry delay.
Removal flags and job ownership have their own mutex, so a canceled deletion can
clear its flag without waiting for an unrelated upload to release the file gate.

Jobs have a 20-second context, and cancellation/error persistence gets a separate
bounded three-second context. Removal marks affected resources unavailable, cancels
matching jobs, releases the mutation gate while awaiting completion, then uses
the M1 file/metadata deletion transaction. Workers cannot claim marked resources.
Main closes the service after HTTP drain and before store.Close, canceling/joining
all workers. Queued M1 text/PDF processing records are picked up after restart.
Unsupported staged images/Office records are not selected by this registry.

Text reads only the UTF-8 prefix needed by its configured budget. PDF extraction
uses a pure-Go ReaderAt parser that resolves only the capped page tree and selected
text resources. Classic cross-reference tables, cross-reference/object streams,
Flate/ASCII85/ASCIIHex filters, PNG stream predictors, ToUnicode bfchar/bfrange,
simple font text operators and Form XObject text are supported. Images are skipped
without decoding. Encrypted/hybrid-xref PDFs, inline-image content and unsupported
filters/fonts fail explicitly; there is no OCR or network/binary fallback. Layout
reconstruction is best-effort text-layer order, not a rendering engine.

PDF guards include 2 MiB per encoded/decoded stream, 8 MiB cumulative decoded and
content bytes, 16 MiB of syntax work, 250,000 total syntax tokens, 100,000 objects,
64 structural/reference depth, 16 Form depth, 4,096 page-tree nodes, 256 fonts per
page, bounded Unicode maps/targets and at most 32 incremental revisions. No entire
document byte slice or whole-document text API is used. The default cap is 50
pages; cap/byte truncation emits explicit notices within the file text budget.

Each loop/I/O boundary checks context; the service also verifies extractor output
is valid UTF-8 text-only data within the output budget before publication. Malformed
data/panics become attachment error status instead of crashing the app. Resource
limits are fail-closed; a large but otherwise valid PDF may require a simpler export.

Chat reloads a current attachment snapshot for loopback requests and builds marked
user-source blocks after replayed history and before the current user question.
Only ready text parts are included. Filename/page provenance and closing markers
are counted in a combined prompt budget; any further truncation is explicit.
The original user command/message is still what SQLite stores. Attachment blocks
are transient and never replayed from message history, preventing multiplication
across turns. Runtime Client, provider protocol and tool capability logic are unchanged.

Config defaults: max_pages=50, max_text_bytes=131072, max_prompt_bytes=131072.
Pages may be configured 1–1000; text/prompt byte budgets 256–1048576. The existing
upload cap, home policy and relative storage format are unchanged. These are
extraction/prompt limits, not aggregate storage quotas (M5).

The Svelte shell retains attachment arrays, upload controllers and polling versions
per conversation. Attach-before-first-send creates a conversation and preserves its
draft. Picker/drop submits FormData without a JSON Content-Type header; no client
extractor is present. Polling updates processing chips, while version checks prevent
stale responses from restoring removed files. Escaped native details/pre previews
show extracted text. Ready/failed files persist in the same conversation; model
changes start with a separate attachment set. Send waits on active text/PDF work,
and teardown/deletion abort pending uploads. Theme and narrow-layout tokens are reused.

### 5.1 Startup
1. Parse flags / env.  
2. `config.ResolvePaths()` → single source of truth.  
3. Load config (missing → write defaults).  
4. Open SQLite + run migrations.  
5. Bootstrap skills dir (copy examples only if empty).  
6. Load skills (skip bad ones).  
7. Start optional fsnotify (dev only).  
8. Assemble chi router.  
9. Listen on configured address (default `127.0.0.1:8080`).

### 5.2 GET /api/models
```
DiscoverAll(ctx, 1500ms) → ([]Model, []ProviderStatus)
Return:
{
  "models": [ ... ],
  "provider_status": [ ... ]
}
```
Models never contain internal endpoint URLs.

### 5.3 POST /api/conversations
```json
{ "model_id": "ollama/llama3.2:latest", "title": "optional" }
```
- Validates that `model_id` is currently known (or still allows creation with a warning).  
- Stores the namespaced ID.  
- Returns the new conversation object.

### 5.4 POST /api/chat/stream
Request body:
```json
{
  "conversation_id": "...",
  "message": "user text or /slash command"
}
```

Processing steps (order is mandatory):
1. Load conversation + messages.  
2. Resolve endpoint + raw model name from `model_id`.  
3. Slash-command intercept → if matched, handle (inject system note or force tool) and possibly short-circuit.  
4. Assemble final message list = system fragments from skills + history + new user message.  
5. Attach tools only if the target is known to support them (capability heuristic or config).  
6. Create derived context from the HTTP request context.  
7. Call `runtime.Client.ChatCompletion`.  
8. Range over chunks, write SSE events, persist partial/final assistant message.  
9. On client disconnect the derived context cancels the upstream call.

### 5.5 Model Switch
UI calls `POST /api/conversations` with the new `model_id`.  
No mutation of existing conversations is allowed.

---

## 6. Streaming Contract (SSE)

```
HTTP/1.1 200 OK
Content-Type: text/event-stream
Cache-Control: no-cache
Connection: keep-alive

event: token
data: {"content":"Hello"}

event: token
data: {"content":" world"}

event: done
data: {}
```

Error case:
```
event: error
data: {"code":"provider_error","message":"connection refused"}
```

Frontend must treat unknown event types as ignorable (forward compatibility).

The Svelte 5 shell uses per-conversation reactive sessions: message buffers, drafts, AbortControllers, errors and pending tool state. Changing the visible chat does not cancel another session or change its callbacks' target. Completion refreshes only that session and the conversation list; deleted sessions are tombstoned locally to prevent late callbacks restoring them. Startup never reopens an old chat; localStorage stores only theme/model preferences and removes the legacy active-chat key. New chat resets the view without creating an empty database record; sending creates the record when needed. Model changes continue to POST a new conversation.

Assistant Markdown is lexed with marked; DOMPurify sanitizes generated HTML before rendering. Top-level code tokens render as Svelte CodeBlock components with highlighted, sanitized markup and exact raw-code Copy actions. Remote media/active HTML are forbidden. Whole-response copy preserves original Markdown. User messages remain escaped plain text. Theme variables style the custom keyboard-navigable model listbox, scroll surfaces and code panels.

The additive conversation.Deleter interface contains Delete(ctx,id) and Clear(ctx). SQLiteStore implements both in transactions, deleting messages before metadata to respect foreign keys; secure_delete is enabled and schema stays 2. DELETE /api/conversations/{id} and DELETE /api/conversations return {deleted:true}. Server activity entries hold cancel/done pairs. A deletion gate blocks matching new streams, cancels and awaits existing streams including partial saves, then deletes. Clear increments a generation counter so creation requests already awaiting discovery cannot create a late record after deletion commits; new creation is also blocked during Clear. Failed/timeout cancellations return errors instead of claiming deletion. UI confirmation precedes irreversible API calls and removal from local sessions/drafts. Subsequent Get/Append on a deleted ID returns ErrNotFound; deleted context cannot be replayed.

---

## 7. Developer Mode

| Concern            | Production                  | Developer mode (`--dev`)              |
|--------------------|-----------------------------|---------------------------------------|
| Frontend root      | embedded `web/dist`         | live `web/` (or Vite proxy)           |
| Skills             | load once at startup        | fsnotify → atomic Reload              |
| Debug routes       | disabled                    | `/api/debug/*` enabled                |
| Config / paths     | identical                   | identical                             |
| Conversation rules | identical                   | identical                             |

Phase 8 implements `devmode.NewSkillWatcher(resolvedSkillsDir, Reloader)`;
`Reloader` exposes only `Reload() error`. Construction arms fsnotify directory
watches synchronously; `Watch(context.Context)` debounces changes for 100 ms,
rescans the root and immediate skill folders, and reloads the existing atomic
registry. A parent watch observes root creation/replacement. Directory watches
handle atomic editor saves; Windows may prevent renaming a nonempty watched
root until child watches are released. Startup/reload/watch errors are logged
without stopping chat. Main cancels and joins the watcher before closing storage;
production never constructs it. No path policy lives in the watcher.

`server.DevelopmentStatic()` defaults to Vite at `http://127.0.0.1:5173`.
`DevelopmentStaticAt(string) (http.Handler, error)` validates an optional YAML
`dev_frontend` HTTP(S) target and proxies live HTTP/WebSocket traffic. Production
ignores this setting and embeds dist. Vite's optional `TETHER_DEV_API` controls
only its API proxy target when the backend uses another port.
`GET /api/health` includes `dev: bool`; Svelte uses it for a Dev mode badge.
`GET /api/debug/status` exists only in dev mode; unknown APIs remain 404.
Discovery, runtime, conversation rules, registry snapshots and schema are shared
between modes. There is no Go code watcher or skill editor in Phase 8.

---

## 8. Configuration & Paths

Single function owns all path logic:

```go
func ResolvePaths(tetherHomeOverride string) (Paths, error)
```

`Paths` contains:
- ConfigFile
- DataDir
- DBPath
- SkillsDir
- LogDir

Config struct is loaded with env overrides. Unknown YAML keys are ignored.

Phase 2 adds `providers.lmstudio` alongside `providers.ollama`; both are URL strings with defaults from discovery. Empty strings disable built-in discovery. `providers.custom` remains a list of `{name, url}` entries. Provider configuration errors that affect a probe are reported in `provider_status`; invalid/duplicate registration names remain explicit startup errors.

Phase 1 path policy: explicit `ResolvePaths` argument > `TETHER_HOME` > platform location > executable directory fallback. Windows uses `APPDATA/tether`; macOS uses the user home's `Library/Application Support/tether`; Linux uses absolute `XDG_DATA_HOME/tether`, otherwise the user home's `.local/share/tether`. Relative platform location variables are ignored. Platform home lookup failure selects the executable directory. Errors creating directories at the selected location are returned, without silent relocation.

Portable mode uses an explicit home override or `TETHER_HOME` set to the executable directory. There is no portable YAML key or separate data-directory override. Relative explicit home/config paths resolve against the working directory. `ResolveConfigFile` normalizes the optional `--config` filename inside the config package and leaves the resolved data paths unchanged. `Paths.Ensure` creates the config parent, data, skills, and log directories.

Value precedence is explicit `--listen`/`--dev` flags > `TETHER_LISTEN`/`TETHER_DEV` > YAML > compiled defaults. `TETHER_HOME` is consumed before YAML loading. `TETHER_DEV` accepts Go boolean values, including `1`/`0` and `true`/`false`. Other environment overrides are not defined in Phase 1.

`Load` creates missing parent directories and writes defaults using exclusive file creation so an existing config is never truncated. Environment overrides are applied in memory only. Empty YAML uses defaults; unknown keys at all nesting levels are ignored. Malformed or multiple-document YAML, invalid effective listen addresses (numeric port 0–65535), and nonpositive discovery timeouts return errors. Permission and filesystem errors remain explicit. Runtime flags retain their existing final override in `main`.

Platform selection dependencies are passed to a private resolver per call, allowing deterministic tests of every OS branch without mutable globals. The public signature above is unchanged.

---

## 9. Error Handling Philosophy

- Return typed errors with codes that the frontend can switch on.  
- Discovery and skill loading never abort the process.  
- Streaming errors become SSE `error` events and are also stored as a system message when useful.  
- Logging is structured but never the primary error channel to the UI.

---

## 10. Extension Points (public contract)

1. **New built-in provider** – new file in `discovery/`, implement `Provider`, `init()` register.  
2. **Custom endpoint** – entry in `config.yaml` under `providers.custom`.  
3. **New skill** – folder + `skill.yaml` in the skills directory.  
4. **UI changes** – Svelte source; live in dev mode.

No other extension mechanisms exist in v0.x.

---

## 11. Build

The user-requested native Windows host lives in `internal/desktop`. The Windows
implementation uses pure-Go go-webview2 bindings and the installed Microsoft
WebView2 Runtime; the non-Windows implementation returns a clear unsupported
error for --desktop while normal server builds remain pure Go.
`desktop.Options` contains only URL and ProfileDir. Config's
`Paths.DesktopProfileDir()` derives DataDir/webview2 without changing existing
Paths fields. No home lookup is duplicated in the host.

Main binds the HTTP listener before creating the window (including port 0),
starts serving in a goroutine, and runs the native message loop on a locked OS
thread. Desktop origins must use a numeric loopback address. Closing the native
window or receiving cancellation stops inference and drains HTTP before closing
the watcher/store. Startup failure also stops the listener. The host exposes no
filesystem or process APIs to JavaScript; the sole binding closes its own window.
Chat/discovery/store code is shared unchanged with server mode.

Windows desktop startup first calls desktop.Supervise. It creates an unnamed
Job Object with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE, creates the same executable's
internal --desktop-worker suspended, assigns it to the job and resumes it. No
breakaway flags are allowed. This contains all renderer/model descendants before
they can spawn. The worker owns HTTP, SQLite, watcher and window lifetimes; after
it returns from graceful shutdown, the supervisor terminates any remaining job
members and polls accounting until ActiveProcesses is zero. Supervisor failure
also closes the job handle. Ordinary server-only mode does not create this job.
This uses pure-Go Win32 calls and never kills by global process names or ports.

Optional --managed-ollama requires desktop mode. The worker starts `ollama serve`
with a private ephemeral OLLAMA_HOST and hidden service console, logging to
Paths.OllamaLogPath() under the resolved LogDir. Discovery supplies readiness
probing and the private endpoint replaces only the in-memory Ollama config;
config.yaml is not rewritten. Installed Ollama and its normal cache/environment
provide model weights. The daemon is reaped after storage closes and remaining
model workers are removed by the job. External Ollama daemons stay untouched.

scripts/install-windows.ps1 builds a per-user executable with desktop and managed
mode defaults, writes a Tether.cmd command to a user PATH directory and selects
an optional existing DataHome via TETHER_HOME only when the caller has no override.
The source checkout is not needed to launch the installed executable. The command
never changes its working directory; home paths still go through ResolvePaths.

The header theme toggle sets data-theme on the document root and stores
tether.theme in localStorage, alongside the selected model preference.
An early index.html script chooses the saved theme or OS preference before paint.
CSS semantic tokens cover light/dark controls, messages, errors and tool cards.
The palette is neutral onyx/white/grays throughout, including focus/send/status
colors. The supplied local SVG lockup is bundled with the frontend unchanged;
CSS inversion/blending adapts its black background and white artwork for each
theme. A matching monochrome mark replaces the starter favicon.
The renderer profile preserves these preferences under the resolved home; a
stable listen port preserves the localStorage origin between desktop launches.

```makefile
# Production
make build          # embeds web/dist, CGO_ENABLED=0
make desktop        # Windows native window + backend (frontend already built)

# Cross
make build-all      # linux/darwin/windows × amd64/arm64
```

Frontend must be built before the Go embed step in CI/release.

Make targets build-linux, build-darwin, build-windows and build-all build the
frontend first, then call `go run ./scripts/build.go`. This stdlib-only helper
sets GOOS/GOARCH/CGO_ENABLED on child Go commands without shell-specific syntax,
emits six trimpath binaries in build/, and reads their build settings to verify
the target and CGO_ENABLED=0. It also accepts individual OS/architecture targets
and an optional -go executable. Direct use requires prebuilt frontend assets.

---

## M3 image pipeline and capability boundary

M3 extends M2's frozen extractor registry and two-worker lifecycle with image
normalization. SQLite remains owned by conversation, schema stays 3, and original
files retain DataDir-relative paths. Bounded normalized JPEG and thumbnail data
URLs live in existing extracted JSON; there are no derivative filesystem paths.
Reopen, removal, cancellation/join and chat deletion use the existing lifecycle.

Image admission applies the smaller of the file cap and an 8 MiB image cap, plus
eight images per conversation. Configuration may tighten the 16 MiPixel default;
an 8192-pixel side ceiling and pre-decode dimensions checks remain fixed. Output
is at most 1536 pixels/512 KiB, with thumbnails at most 256 pixels/64 KiB. GIF uses
its first frame, animated WebP is rejected, and alpha composites onto white.
WebP RIFF/frame checks precede the pure-Go decoder; its retained source, license
and update procedure are recorded in internal/attachment/imagecodec/PROVENANCE.md.

The server's immutable vision registry evaluates the conversation model:
vision_support config override, then explicit discovery metadata (false vetoes
heuristics), then conservative known families, otherwise false. Models API returns
copied metadata with the same effective capability for the UI. No provider routing
branch or mutable global capability state is added.

Each loopback turn reloads ready attachments. A capable model gets a transient
marked user-source content array containing text and bounded JPEG image_url parts;
a text-only model gets a string omission notice. The original question and stored
history remain strings. runtime.Message has additive ContentParts serialization
and validates a request-wide eight-image limit before HTTP; Client signatures and
SSE decoding are unchanged. No remote image URLs are accepted. Frontend thumbnails,
prepared-image previews and capability warnings use the existing attachment API.
Office/OCR/audio/video and aggregate quotas remain deferred to later phases.

## M4 Office extraction boundary

extractors.Office implements the existing Extractor interface using archive/zip
and encoding/xml. Startup adds it to M2/M3's immutable registry; the two workers,
20-second deadline, cancellation/join before removal/shutdown and ready-only
transient prompt assembly stay unchanged. Schema remains 3; no SQLite ownership,
runtime serialization, provider routing or storage path change is introduced.

Central-directory preflight bounds indexing before archive/zip constructs its
index: 4096 entries, 8 MiB directory metadata, 16 MiB expanded per entry and
64 MiB total declared expanded bytes. Actual entry reads also share a 64 MiB cap.
ZIP64/split/encrypted archives, unsupported compression, unsafe/duplicate paths,
bad consumed-entry checksums and malformed XML fail visibly. No entries are
extracted to filesystem paths. XML has 128-level/500000-token per-part bounds,
rejects directives/custom entities and checks context throughout traversal.

Content-type metadata and the root relationship must identify the expected main
document for the uploaded extension. DOCX traverses body/table text, PPTX resolves
slides in presentation order, and XLSX resolves sheets in workbook order with
bounded shared strings (8 MiB/100000 items), inline strings and cached values.
External relationships are never fetched; required external slides/sheets fail.
Only conventional OOXML part locations are supported, without formula execution,
layout rendering, OCR, embedded objects or linked-document access.

The existing max_pages limit counts DOCX explicit/rendered page-break units,
PPTX slides and XLSX worksheets. DOCX physical pagination is not inferred; files
without breaks remain bounded by text/archive caps. Text extraction reserves
128 bytes for explicit truncation notices inside max_text_bytes. Each part has
page/unit metadata, with sheet/cell labels for XLSX. The existing prompt builder
adds filename/source markers and applies the combined turn budget. Office types
use the same upload/poll/status/remove/escaped-preview UI and conversation isolation.
Audio/video and aggregate quotas remain deferred to M5.

## M5 quota admission and bounded cleanup

Every attachment.Service enables default Limits (500 MiB per conversation, 2 GiB
per resolved home, 20-second extraction deadline). ConfigureLimits can override
these only at startup before uploads/workers; configuration accepts byte quotas
1–1099511627776 and deadlines 1ms–20s. The existing mutation gate keeps admission,
streaming file writes, insertion and rollback serialized. It bounds active upload
IO to one, independently of the two extraction workers.

Before writing a temporary file, the service queries conversation-owned SQL usage
under that gate and reserves room for the incoming prepared result. Each charge is
original bytes + max(actual extracted JSON bytes, a per-record allowance). Text
allowance is 6*max_text_bytes + 128*(max_pages+2) + 4096, covering JSON escaping and
metadata; image allowance is base64 capacity for prepared JPEG/thumbnail caps plus
4096. Ready/error/empty records retain this charge until removed. Usage is derived
from persisted metadata, with no mutable quota cache or new schema. Prepared JSON
is checked against its reservation before completion. Existing larger results are
charged in full when limits change; existing files are preserved even over quota.

Unknown-length streams write only the minimum of available quota and existing
file/image caps, then read one overflow byte into memory. Typed conversation/total
quota errors map to HTTP 507 and explain removal/retry; rollback/deletion releases
charges through existing metadata operations. This is logical storage accounting,
not measurement of SQLite allocated pages, filesystem overhead, backups or free
disk space. It assumes the existing single owning application process for a home.

Repository adds AttachmentUsage (SQL aggregate, payloads stay out of Go) and
ListAttachmentFiles (metadata-only projection for image-count/deletion/clear).
This prevents collection cleanup from materializing every prepared image/document.
SQL stays in conversation; paths, staging recovery and cancellation/join stay in
attachment. Store/Client/Provider interfaces and schema 3 remain unchanged.

Extraction keeps two workers, bounded notifications and per-job context deadlines.
Timeout/cancellation messages are bounded and actionable; part-count, metadata
and serialized-result limits complement the existing text/image bounds. Existing
source markers/truncation notices and non-ready exclusion remain unchanged.
Audio/video remain unsupported; no external tools, providers or protocols are added.

## 12. Implementation Sequence (agents must follow)

1. `config` + paths + defaults  
2. `discovery` (interface + Ollama + generic)  
3. `runtime` streaming client  
4. `conversation` SQLite + migrations  
5. `skills` loader + registry  
6. `server` (health, models, conversations, SSE)  
7. Minimal Svelte shell that exercises the above  
8. Developer mode  
9. Remaining providers  
10. Slash-command + tool injection polish  

Each step must leave `go test ./...` (CGO_ENABLED=0) green and the binary able to start.

---

## 13. Residual Risks (accepted)

- Provider OpenAI-compatibility is imperfect across the ecosystem → mitigated by capability heuristics and clear errors.  
- Skill runners (when added) inherit process privileges → documented, disabled by default.  
- Very large conversation histories may pressure memory → future pagination / windowing, not in v0.1.  

These are known and do not require further architectural changes for the first implementation.

---

**End of hardened architecture.**  
Any agent implementing Tether.AI should treat the tables and interfaces in this document as the source of truth. Remaining work is mechanical translation into Go and Svelte, not further invention.
