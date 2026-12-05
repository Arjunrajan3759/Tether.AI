# Phases.MD
# Tether.AI – Implementation Phases

**Version:** 0.2  
**Rule:** Each phase is intentionally small, independently verifiable, and ordered so that later phases never require rewriting earlier ones.  
**Source of truth:** AGENTS_Tether.MD → SPECS.MD → ARCH.MD → this file → TESTS.MD

Codex (or any agent) must complete phases in order. Do not start phase N+1 until phase N passes its tests in TESTS.MD.

---

## Phase 0 – Scaffold (DONE)
**Goal:** Compilable skeleton with interfaces and portable path resolution.  
**Status:** Completed by Codex.

Already present:
- Go module + `internal/` packages with interfaces
- Portable `config` + `paths`
- Discovery registration mechanism + Ollama/generic stubs
- Chi server skeleton + `/api/health`
- Svelte 5 + Vite frontend skeleton
- Example skill, Makefile, `.gitignore`
- Foundation documents

**Exit criteria:** `CGO_ENABLED=0 go build ./cmd/tether` and `go test ./...` succeed.

---

## Phase 1 – Config & Portable Paths (hardening) (DONE)
**Status:** Completed on 2026-12-05. TESTS.MD tests 1.1–1.8 and the full Go regression suite passed with `CGO_ENABLED=0`; execution details are recorded in TESTS.MD.

**Goal:** Make path resolution and config loading bullet-proof and fully tested.  
**Scope (only this):**
- Finalize `internal/config` (ResolvePaths, defaults, env overrides, fail-safe write of config.yaml)
- Windows / Linux / macOS path behaviour
- `$TETHER_HOME` override
- Binary-adjacent portable mode
- Config example + validation of unknown keys (ignore)

**Out of scope:** Any discovery, DB, or UI work.

**Why this phase is separate:** Path bugs are the #1 portability killer. Fixing them later forces widespread changes.

---

## Phase 2 – Discovery Registry (real, concurrent, partial-result) (DONE)
**Status:** Completed on 2026-12-05 after Phase 1 prerequisites passed again. All TESTS.MD tests 2.1–2.8 passed, including live Ollama running/stopped checks and config-driven binary integration. Build and the full regression suite passed with `CGO_ENABLED=0`; results are recorded in TESTS.MD.

**Goal:** Working multi-provider discovery that never blocks or crashes.  
**Scope:**
- Complete `DiscoverAll` with per-provider timeout and concurrent fan-out
- Real Ollama provider (`/api/tags`)
- Real generic OpenAI-compatible provider (from config)
- LM Studio provider
- Namespaced model IDs (`provider/raw-id`)
- `ProviderStatus` reporting
- `GET /api/models` returns `{ models, provider_status }`

**Out of scope:** Chat, SQLite, skills execution, frontend polish.

---

## Phase 3 – Conversation Store (SQLite) (DONE)
**Status:** Completed on 2026-12-05 after Phase 1/2 prerequisites passed again. All TESTS.MD tests 3.1–3.7 passed, including distinct-process restart survival, database-level model immutability, and TETHER_HOME relocation. Build and the full regression suite passed with `CGO_ENABLED=0`; results are recorded in TESTS.MD.

**Goal:** Persistent, versioned conversation storage.  
**Scope:**
- SQLite schema + `user_version`
- Pure-Go migrations
- `Store` implementation (Create, List, Get, Append)
- Model ID immutability after first user message
- Basic in-process tests for restart survival

**Out of scope:** Streaming, skills, frontend.

---

## Phase 4 – Runtime Client + SSE Chat (DONE)
**Status:** Completed on 2026-12-05. Tests 4.1–4.7 passed with CGO_ENABLED=0, including real Ollama chat, curl against the built binary, disconnect cancellation and partial persistence. The full regression suite passed before Phase 5 began; evidence is in TESTS.MD.

**Goal:** End-to-end streaming chat against a real provider.  
**Scope:**
- Single OpenAI-compatible streaming client
- Context cancellation on client disconnect
- `POST /api/chat/stream` with typed SSE events (`token`, `error`, `done`)
- Persist user + assistant messages
- Wire discovery → conversation → runtime

**Out of scope:** Tool calling, slash commands, multi-skill injection, fancy UI.

---

## Phase 5 – Minimal Frontend (Model → Chat) (DONE)
**Status:** Completed on 2026-12-05 after the Phase 4 gate passed. Playwright tests 5.1–5.6 passed against the actual embedded Go binary and SQLite store with a controlled provider; frontend build/embed check 5.7 and the full Go regression passed. Evidence is recorded in TESTS.MD.

**Goal:** Usable web UI for the happy path.  
**Scope:**
- Model selector (consumes `/api/models` + provider_status)
- Create conversation
- Basic chat view with SSE streaming
- Conversation list sidebar
- Model switch = new conversation (hard rule)

**Out of scope:** Skill UI, developer mode panels, markdown polish, mobile layout.

---

## Phase 6 – Skills Loader & Registry (DONE)
**Status:** Completed on 2026-12-05 after Phase 5's browser/build/regression gate passed. Tests 6.1–6.7 passed, including real API system injection, atomic snapshots during reload and library relocation. Full Go regression (CGO_ENABLED=0) and the browser regression passed again; evidence is in TESTS.MD. The repeated Phase 6 request did not enable Phase 7 features.

**Goal:** Filesystem skills become visible and injectable.  
**Scope:**
- Robust YAML loader (skip malformed, never panic)
- Atomic registry snapshot
- `GET /api/skills`
- Inject skill system fragments into chat requests
- Example skill fully working (system prompt path)

**Out of scope:** Slash-command execution, tool calling, runners, skill editor UI.

---

## Phase 7 – Slash Commands + Basic Tool Surface (DONE)
**Status:** Completed on 2026-12-05 after the full Go/live and browser prerequisite suites passed. Required tests 7.1–7.5 passed, including exact slash interception, capability-gated wire definitions, graceful omission and persisted tool request/result UI. Full regression, all three Playwright tests, production frontend build, and Go builds with CGO_ENABLED=0 passed. Evidence is recorded in TESTS.MD; script runners and later phases remain deferred.

**Goal:** `/trigger` works and tools can be offered to the model.  
**Scope:**
- Slash matcher
- Intercept before model call
- Pass tool definitions when appropriate (graceful omission if unsupported)
- Display tool calls/results in the existing chat UI (minimal)

**Out of scope:** Arbitrary script runners, complex agent loops, skill marketplace.

---

## Phase 8 – Developer Mode (DONE)
**Status:** Completed on 2026-12-05 after the Phase 7 Go/live and browser prerequisite suites passed again. Required tests 8.1–8.6 passed against actual developer/production binaries, including live Svelte HMR without recompilation, automatic skill reload and production isolation. All eight Playwright tests, the full Go/live regression and both Go build commands passed with CGO_ENABLED=0. Execution evidence is recorded in TESTS.MD.

**Goal:** Live frontend + hot-reload skills + debug endpoints.  
**Scope:**
- `--dev` flag behaviour
- Serve live `web/` instead of embed
- fsnotify on skills directory → atomic Reload
- `/api/debug/*` endpoints
- Simple indicator in UI that dev mode is active

**Out of scope:** Full visual skill editor, hot-reload of Go code.

---

## Phase 9 – Additional Providers + Hardening (DONE)
**Status:** Completed on 2026-12-05 after the Phase 8 full Go/live and eight-test browser prerequisite suites passed again. Tests 9.1–9.6 passed: all remaining specified providers register/configure independently, config-only discovery/chat works, six CGO-free release targets build, and an actual Windows binary/home relocation preserves skills and history. The final Go/live and browser regressions, builds and go vet passed; evidence and native-runtime limits are recorded in TESTS.MD.

**Goal:** Broaden provider coverage and close remaining portability gaps.  
**Scope:**
- llama.cpp, LocalAI, and any remaining providers from SPECS
- Config-driven custom endpoints polish
- Final pass on error messages, timeouts, and Windows path edge cases
- Cross-compile targets in Makefile
- Documentation updates if any interface changed (should be none)

**Out of scope:** New features beyond the hardened architecture.

---

## Multimodal Phase M1 – Attachment Foundation (DONE)

Completed on 2026-12-05 after the existing Go baseline passed. Scope and
acceptance are defined in `AGENTS+SPECS+ARCH+PHASES+TEST_input.MD`; all six M1
tests passed, along with the final CGO-free Go/live regression, 18 browser/native
tests, go vet and the production binary build. Detailed evidence is recorded in
the feature specification and TESTS.MD.

Schema 3 adds metadata through the existing conversation-owned migration system.
The attachment service owns portable files, upload validation/status and API
operations, including cleanup with existing chat deletion. At M1 acceptance,
M2–M5 were deferred; M2's subsequent completion is recorded below.

## Multimodal Phase M2 – Text and PDF Extractors (DONE)

Completed on 2026-12-05 after M2.1–M2.4, all prior Go/live tests, all **20**
browser/native tests, go vet and six CGO-free release builds passed. The feature
specification records each required test and its evidence; logs are under
.tether/m2-*. Extraction uses a startup-frozen registry and two bounded workers;
ready text is included with source/page markers under explicit budgets.
Picker/drop controls, conversation-scoped chips/status and extracted-text previews
are available. Schema remains 3, with no provider/runtime wire-format change.

M1's deferral statements above describe its original acceptance scope. M2 enables
text/PDF only at its acceptance; M3's subsequent completion is recorded below. Unsupported/encrypted/scanned PDFs fail
visibly, with no OCR, binary fallback, image decoding or document network fetches.

## Multimodal Phase M3 – Images and Vision Gating (DONE)

Completed on 2026-12-05 after M3.1–M3.3, the full Go/live suite with no skips,
all **22** browser/native tests, go vet and six CGO-free release builds passed.
The feature specification records each required test and implementation limits;
logs are under .tether/m3-*. Image upload/normalization, thumbnails and prepared
previews are enabled. Capable models receive bounded JPEG parts; text-only models
receive an omission notice. Unknown vision capability defaults false.

Schema remains 3 and stored chat history remains text. Generic runtime serialization
adds optional content arrays while preserving the Client interface and streaming
decoder. Original paths, extraction cancellation and deletion ownership remain
unchanged. Tests used isolated homes; the installed application and real history
were untouched. At M3 acceptance M4/M5 were deferred; later completion is recorded below.

## Multimodal Phase M4 – Office Extractors (DONE)

Completed on 2026-12-06 after required M4.1–M4.2 assertions, the full Go/live
regression with no skips, all **24** browser/native tests, go vet and six verified
CGO-free release builds passed. Detailed per-test evidence and limits are in the
feature specification's M4 execution record; logs are under .tether/m4-*.

DOCX/PPTX/XLSX extraction uses bounded standard-library ZIP/XML parsing in the
existing worker registry. Picker/drop/status and escaped previews include Office;
ready text reaches inference with source/unit markers. Physical Word pagination,
Office layout/formatting and formula evaluation are not provided. Schema remains
3 with no new dependencies or interface/provider/runtime/path changes. Tests used
isolated homes; installed binaries and real chat history remain untouched. At M4
acceptance M5 was deferred; its subsequent completion is recorded below.

## Multimodal Phase M5 – Hardening and Quotas (DONE)

Completed on 2026-12-06 after M5.1–M5.3, the full Go/live suite with no skipped
tests, all **25** browser/native tests, go vet and six verified CGO-free release
builds passed. Per-ID evidence and accounting semantics are recorded in the feature
specification's M5 execution record; logs are under .tether/m5-*.

Conversation/total quotas include originals and prepared-content allowances, persist
through metadata across reopen, reject streamed overflows explicitly and release
on removal. Upload IO remains serialized; two extraction workers retain bounded
deadlines with actionable errors. Metadata-only cleanup bounds collection memory.
Existing truncation, path, cancellation, conversation and inference behavior passes
regression. Schema stays 3, no dependencies were added, and installed binaries and
real history remain untouched. All M1–M5 phases are complete; optional audio/video
and OCR remain unsupported.

## Phase Guidelines (for agents)

- One phase = one focused PR / commit series.
- Each phase must leave the binary buildable and previous tests still green.
- Prefer small, correct diffs over large incomplete ones.
- Never expand scope mid-phase. If something is missing, add a note for a later phase.
- After each phase, run the corresponding tests in TESTS.MD and record results.

This phasing deliberately keeps context windows small and prevents the “big rewrite” failure mode.
