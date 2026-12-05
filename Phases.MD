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

## Phase Guidelines (for agents)

- One phase = one focused PR / commit series.
- Each phase must leave the binary buildable and previous tests still green.
- Prefer small, correct diffs over large incomplete ones.
- Never expand scope mid-phase. If something is missing, add a note for a later phase.
- After each phase, run the corresponding tests in TESTS.MD and record results.

This phasing deliberately keeps context windows small and prevents the “big rewrite” failure mode.
