# TESTS.MD
# Tether.AI – Phase Test Plan

## Onyx branding and theme verification — 2026-12-06

Installed-command follow-up: the per-user Tether.cmd still pointed to the old
installed executable after preview validation. The installed executable is now
rebuilt with the current embedded assets and the existing desktop/managed-Ollama
defaults. The launcher and its selected data home were preserved byte-for-byte.
Before replacement, the executable, launcher and complete selected home were
backed up under .tether/installed-onyx-backup-ac34466020ef46cfaf4dbcb5fee92624.
Running the bare `Tether` command from a separate temporary directory opened the
new SVG/neutral palette in both themes. The normal schema 2-to-3 upgrade preserved
all conversation/message row hashes (one chat, two messages); config was unchanged.
Verification and screenshots are in that backup directory's verification.json,
installed-light.png and installed-dark.png. The installed app was left open.

The supplied tether-logo-lockup-inverted.svg is bundled byte-for-byte unchanged
and replaces the sidebar text mark and empty-state mark. Its artwork adapts via
CSS inversion/blending, with a matching monochrome favicon. All semantic theme
colors are neutral onyx/white/grays, including send, focus, status and code areas.

`CGO_ENABLED=0 go test ./...` passed (.tether/onyx-go-tests.log). All **25**
browser/native tests passed with the managed Ollama gate enabled
(.tether/onyx-browser-tests.log), including both-theme contrast >=4.5 checks,
narrow drawer layout, saved preferences, attachments, HMR and native shutdown.
Two developer-mode assertions now target the accessible SVG image instead of the
removed .word span; live-edit verification still checks unchanged browser state
and binary hash. The final complete suite passed.

Light/dark desktop and narrow screenshots were inspected. The updated standalone
binary was reopened in the isolated PDF test home, and computed-color checks
confirmed every semantic palette color has equal RGB channels. The SVG loaded in
both modes; the saved dark preference and chat messages survived reload. Evidence:
.tether/pdf-live-TnXWez/onyx-appearance.json, onyx-light.png and onyx-dark.png.
No application interfaces, data paths, schemas or inference behavior changed.

## Multimodal M5 acceptance — 2026-12-06

M5 is DONE after required M5.1–M5.3 passed. The feature specification's M5 execution
record maps each required ID to named assertions. Tests verify per-conversation and
global quota failures, unknown/misreported stream caps and cleanup, rollback,
reopen persistence, larger legacy prepared-data charges, and removal/deletion/clear
recovery. Eighteen concurrent upload attempts admit only the two that fit, with
one active upload reader and at most two extractors; shutdown leaves no late files
or rows. Repeated extraction deadlines produce visible errors and release workers.

All final gates pass: full CGO_ENABLED=0 Go/live suite with no skips, **25**
browser/native tests with managed Ollama enabled, go vet, six verified CGO-free
release builds and git diff --check. Logs: .tether/m5-go-regression-final.log,
.tether/m5-browser-regression-final.log, .tether/m5-curl-acceptance.log,
.tether/m5-quota-tests.log, .tether/m5-lifecycle-final.log, .tether/m5-vet.log and
.tether/m5-cross-build.log. Curl/browser checks verify real typed quota failures,
draft/accepted-file preservation and retry after removal.

Quotas are logical original/prepared-content admission charges, not physical free
disk space. Homes have one active owning application process. Schema stays 3;
only attachment-owned repository methods are additive, with no Store/Client/
Provider or dependency changes. No installed app or real history was modified.
Native execution was Windows/amd64; other targets were cross-built. All defined
M1–M5 phases are complete; optional audio/video and OCR remain unsupported.

## Multimodal M4 acceptance — 2026-12-06

M4 is DONE after M4.1–M4.2 passed. The feature specification's M4 execution record
maps each required ID to named assertions. DOCX/PPTX/XLSX tests cover real ZIP/XML
text extraction, Unicode, slide/sheet order, text/page-unit limits, provenance,
malformed/oversized archives, XML/entity/depth guards and cancellation. API/browser
tests verify visible error status, process survival and subsequent successful
uploads/chat. Captured upstream HTTP verifies transient user-source text without
raw binary, image parts or extracted content persisted into chat history.

All final gates passed: CGO_ENABLED=0 full Go/live suite with no skips, **24**
browser/native tests with managed Ollama enabled, go vet, six verified CGO-free
release builds and git diff --check. Logs: .tether/m4-go-regression-final.log,
.tether/m4-browser-regression-final.log, .tether/m4-curl-acceptance.log,
.tether/m4-focused-final.log, .tether/m4-vet.log and .tether/m4-cross-build.log.
Dark/narrow Office screenshots were visually inspected. An intermediate native
fixture false positive from Windows PID reuse was corrected by checking process
creation order; renderer presence/shutdown assertions remain intact.

Office uses the existing worker lifecycle, schema 3 and interfaces; no dependencies
were added. Limits count explicit/rendered Word break units, slides or worksheets,
without physical Word layout pagination. No installed app or real conversation
home changed. Native execution was Windows/amd64; other targets were cross-built.
M5 remains deferred.

## Multimodal M3 acceptance — 2026-12-05

M3 is DONE only after all required M3.1–M3.3 assertions passed. Detailed per-ID
evidence and scope are in AGENTS+SPECS+ARCH+PHASES+TEST_input.MD's M3 execution
record. Actual upstream HTTP and compiled-executable curl checks verify capable
models receive image parts, text-only/disabled models receive none, and normalized
images remain bounded. Unit/service checks cover format decoding, dimensions,
byte/count caps, invalid input, cancellation, reopen and removal.

Final checks: full CGO_ENABLED=0 Go/live suite (no skips), all **22** browser/native
tests with managed Ollama enabled, go vet and all six verified CGO-free release
builds passed. Logs: .tether/m3-go-regression-final.log,
.tether/m3-browser-regression-final.log, .tether/m3-curl-acceptance.log,
.tether/m3-vet.log and .tether/m3-cross-build.log. Dark/narrow image screenshots
were inspected. An intermediate overflow test sampled a streaming node during
replacement; it now waits for completion and retries its unchanged assertion.

No installed binary or real conversation home changed. Native execution was
Windows/amd64; the other targets were cross-compiled. Schema stays 3, Go module
requirements are unchanged, and M4/M5 remain deferred.

**Version:** 0.2  
**Principle:** Every test must exercise modularity (interfaces, package boundaries) or portability (paths, CGO=0, relocation) or both.  
**Rule:** A phase is done only when all of its tests pass. Later phases must not break earlier tests.

All Go tests run with:
```bash
CGO_ENABLED=0 go test ./...
```

---

## Phase 0 – Scaffold (already passed)

| ID | Test | Pass criteria |
|----|------|---------------|
| 0.1 | `go build -o tether.exe ./cmd/tether` | Exit 0, binary produced |
| 0.2 | `CGO_ENABLED=0 go test ./...` | All packages pass (even if stubs) |
| 0.3 | `go list ./...` | All planned packages present under `internal/` |
| 0.4 | Frontend | `cd web && npm install && npm run build` succeeds |

---

## Phase 1 – Config & Portable Paths

**Focus:** Single source of truth for paths + fail-safe config.

| ID | Test | Pass criteria |
|----|------|---------------|
| 1.1 | Unit: `ResolvePaths("")` on Windows | Returns paths under `%APPDATA%\tether` or binary-adjacent when forced |
| 1.2 | Unit: `ResolvePaths` with `$TETHER_HOME` / `TETHER_HOME` | All derived paths are children of the override; no hard-coded user profile fragments |
| 1.3 | Unit: Binary-adjacent mode | When config requests portable mode (or override), config/db/skills live next to the executable |
| 1.4 | Unit: Missing config file | `Load` creates default `config.yaml` and continues without error |
| 1.5 | Unit: Unknown YAML keys | Ignored; no error |
| 1.6 | Unit: Env overrides | Env vars win over file values for listen address, data dir, etc. |
| 1.7 | Integration: Set `TETHER_HOME` to a temp dir, start binary, exit | Temp dir contains `config.yaml` and expected sub-dirs; no files written outside it |
| 1.8 | Portability: `CGO_ENABLED=0 go test ./internal/config/...` | Passes |

**Modularity check:** No other package calls `os.UserHomeDir` or hard-codes path separators. All path logic goes through `config.ResolvePaths`.

### Phase 1 execution record — 2026-12-05

**Result: PASS (1.1–1.8).** Native execution host: Windows/amd64. Linux and macOS resolution branches were exercised deterministically on the Windows host using injected platform dependencies and host-native temporary paths; this is not a claim of native execution on those operating systems.

| ID | Evidence | Result |
|----|----------|--------|
| 1.1 | `TestResolvePathsPlatformDefault`; Windows branches of `TestResolvePathsPlatformMatrix`, including missing/relative APPDATA fallback | PASS |
| 1.2 | `TestResolvePathsOverrides` checks every derived path, explicit override precedence, and absence of resolution-time writes | PASS |
| 1.3 | `TestResolvePathsBinaryAdjacentOverride`; executable fallback branches in `TestResolvePathsPlatformMatrix` | PASS |
| 1.4 | `TestLoadMissingConfig` creates nested parents, writes defaults, reloads them, and preserves existing bytes | PASS |
| 1.5 | `TestLoadUnknownKeys` checks top-level and nested unknown fields | PASS |
| 1.6 | `TestLoadEnvironmentPrecedence` checks file/env/default ordering and non-persistence of env values; `TestResolvePathsOverrides` checks TETHER_HOME relocates DataDir and all sibling paths | PASS |
| 1.7 | `TestStartupHomeIsolation` builds and starts the actual binary, requests `/api/health`, terminates and waits for it, checks config/data/skills/logs, and compares filesystem snapshots outside TETHER_HOME within an isolated tree containing its working directory, binary, and redirected platform-home locations | PASS |
| 1.8 | `CGO_ENABLED=0 go test -count=1 -v ./internal/config/...` | PASS |

Portable mode in 1.3 uses the existing home override pointed at the executable directory. In 1.6, data-directory override means TETHER_HOME, consistent with the shared-home contract; no separate data-directory setting was added.

Additional hardening tests passed for malformed/multiple-document YAML, empty config, invalid env values, invalid addresses/ports, nonpositive discovery timeout, unusable filesystem paths, config-file overrides, idempotent directory creation, and the example config matching compiled defaults. Home-location API usage was checked and remains confined to `internal/config`; application paths use `filepath` rather than platform-specific separators.

Regression commands also passed with `CGO_ENABLED=0`:

```
go build -o tether.exe ./cmd/tether
go test -count=1 ./...
```

No Phase 2 or later implementation was included in this change.

---

## Phase 2 – Discovery Registry

**Focus:** Concurrent, partial-result, namespaced, interface-based discovery.

| ID | Test | Pass criteria |
|----|------|---------------|
| 2.1 | Unit: Register + DiscoverAll with mock providers | Concurrent execution; one failing provider does not prevent others from returning models |
| 2.2 | Unit: Per-provider timeout | A deliberately slow mock is cut off; overall DiscoverAll returns within timeout + small epsilon |
| 2.3 | Unit: Namespaced IDs | Every returned `Model.ID` matches `{provider}/{raw}` |
| 2.4 | Unit: Endpoint never serialised | `json.Marshal` of Model does not contain the internal endpoint field |
| 2.5 | Integration: Ollama running | `GET /api/models` returns at least one model with provider `ollama` and correct status |
| 2.6 | Integration: Ollama stopped | `provider_status` shows Ollama error; other providers (if any) still appear |
| 2.7 | Integration: Custom generic endpoint in config | Models from that endpoint appear with the configured provider name |
| 2.8 | Portability / modularity | New provider can be added in its own file with only `init()` registration; no changes to `registry.go` call sites |

**Modularity check:** Server handlers call only the discovery registry interface, never concrete Ollama/LM Studio types.

### Phase 2 execution record — 2026-12-05

**Result: PASS (2.1–2.8), Windows/amd64, CGO_ENABLED=0.** Phase 1 and the pre-change full regression suite passed before implementation. The final full suite explicitly enabled the live acceptance tests below; neither was skipped.

| ID | Evidence | Result |
|----|----------|--------|
| 2.1 | `TestRegistryConcurrentPartialResults` uses a barrier to prove concurrent registered probes and verifies error results are discarded while successful models survive; `TestGlobalInitRegistration` verifies the package-level Register/DiscoverAll path | PASS |
| 2.2 | `TestRegistryHardDeadline` uses a provider that ignores context and remains blocked until released by test cleanup; discovery returns at its 80 ms deadline with the fast provider's results. `TestRegistryProbeBoundAcrossCalls` verifies the shared eight-probe cap across repeated calls | PASS |
| 2.3 | `TestProviders`, `TestGenericBaseURLsAndRawIDs`, and `TestConfiguredDiscoveryBinary` verify namespaced IDs, raw IDs containing slashes, and colliding raw IDs from different providers | PASS |
| 2.4 | `TestProviders` marshals discovered models and checks endpoint exclusion; `TestConfiguredDiscoveryBinary` also checks the HTTP envelope contains no fixture endpoint URL | PASS |
| 2.5 | `TestLiveOllamaModelsAPI` sends GET /api/models through the real chi handler and discovery registry to the existing running Ollama service; one actual model was returned with provider `ollama` and OK status | PASS |
| 2.6 | `TestStoppedOllamaModelsAPI` starts a separate actual Ollama daemon on an ephemeral port with isolated home/model storage, verifies it is running, terminates and waits for that owned process, then verifies GET /api/models reports Ollama failure while a generic provider's models still appear | PASS |
| 2.7 | `TestConfiguredDiscoveryBinary` builds and starts Tether with temporary config specifying custom and LM Studio endpoint URLs, then checks GET /api/models returns both provider namespaces and OK statuses | PASS |
| 2.8 | `extension_test.go` implements and registers a provider entirely in its own file via init; `TestGlobalInitRegistration` discovers it without registry or caller special cases. Main/server/runtime contain no provider-name switches; server uses its Discoverer interface | PASS |

Additional tests passed for startup-only registry mutation, invalid/duplicate names, request cancellation, panic isolation, malformed/oversized HTTP responses, invalid URLs, redirects, and empty model/status arrays. Default LM Studio discovery is covered with an OpenAI-compatible HTTP fixture; no native LM Studio installation was required by this phase's test plan. No models were downloaded, and the user's existing Ollama service was not stopped or reconfigured.

Final commands (all exited 0):

```powershell
$env:CGO_ENABLED = '0'
$env:TETHER_TEST_OLLAMA_URL = 'http://127.0.0.1:11434'
$env:TETHER_TEST_OLLAMA_BIN = (Get-Command ollama).Source
go build -o tether.exe ./cmd/tether
go test -count=1 -v ./...
```

Ordinary test runs skip 2.5 and 2.6 if their explicit test environment variables are absent. Such a run alone cannot satisfy this acceptance gate. No Phase 3 or later implementation was included.

---

## Phase 3 – Conversation Store

**Focus:** Versioned SQLite, immutability of model_id, restart survival.

| ID | Test | Pass criteria |
|----|------|---------------|
| 3.1 | Unit: Migrate from empty DB | `user_version` becomes expected value; schema matches |
| 3.2 | Unit: Create + List + Get | Round-trip succeeds; timestamps populated |
| 3.3 | Unit: Append messages | Order preserved; roles correct |
| 3.4 | Unit: Model ID immutability | After first non-system message, attempt to change model_id fails or is ignored (per design) |
| 3.5 | Integration: Process restart | Create conversation + messages → close DB → reopen → data still present |
| 3.6 | Portability: DB lives under resolved DataDir | When `TETHER_HOME` changes, new DB is created in the new location; old location untouched |
| 3.7 | `CGO_ENABLED=0` | All store tests pass with pure-Go driver |

**Modularity check:** Only `conversation` package imports the SQLite driver. No other package opens the DB directly.

### Phase 3 execution record — 2026-12-05

**Result: PASS (3.1–3.7), Windows/amd64, CGO_ENABLED=0.** The pre-change prerequisite regression passed with both Phase 2 live acceptance tests enabled. Only the Store layer, startup database lifecycle, related tests and documentation were implemented; conversation HTTP handlers and streaming remain deferred.

| ID | Evidence | Result |
|----|----------|--------|
| 3.1 | `TestMigrateEmptyAndReopen` verifies user_version 1, both tables and their columns, indexes, trigger and idempotent reopen. `TestMigrationRollbackAndFutureSchema` verifies failed migration rollback and rejection of a newer version without downgrade | PASS |
| 3.2 | `TestStoreCreateListGet` checks stable IDs, populated timestamps, empty list/history arrays, metadata round-trip and newest-first listing | PASS |
| 3.3 | `TestStoreAppendOrderAndRoles` verifies all supported roles, insertion order independent of supplied timestamps, explicit/generated message metadata and partial flags. `TestAppendTransactionRollbackAndForeignKeys` checks failed inserts roll back conversation recency and message data together | PASS |
| 3.4 | `TestModelIDImmutable` attempts direct SQL model updates on empty, system-only, user-message and assistant-message conversations; the database trigger rejects every change and the original model survives | PASS |
| 3.5 | `TestStoreProcessRestart` runs separate writer and reader OS processes using the real SQLiteStore: the writer creates a conversation and user/partial-assistant messages and closes; the new reader process opens the same DB and returns identical IDs, metadata, content and flags. `TestStoreCloseAndReopen` also covers in-process reopening | PASS |
| 3.6 | `TestStoreHomeRelocation` changes TETHER_HOME, opens the new resolved DBPath under DataDir, confirms separate history, checks the original database remains byte-for-byte unchanged and reopens its original history. `TestStartupHomeIsolation` now also checks actual Tether startup creates a nonempty database under its resolved home | PASS |
| 3.7 | `CGO_ENABLED=0 go test -count=1 -v ./internal/conversation/...` passed using modernc.org/sqlite v1.29.10. The full build's dependency list contained no compiled CgoFiles | PASS |

Modularity inspection confirmed that only `internal/conversation` imports `database/sql` / `modernc.org/sqlite` or calls `sql.Open`; main delegates to `conversation.Open` with config's DBPath. Application home resolution remains confined to `internal/config`. Store method signatures and existing data types were preserved. Model IDs are fixed at creation, which also enforces the required guard after the first non-system message; the foundation documents now state this explicitly.

Additional tests passed for concurrent appends, canceled contexts, unsupported roles, invalid model IDs, missing conversations, invalid/corrupt database paths and filenames containing spaces, Unicode, percent and fragment characters. No archive/delete or chat/UI functionality was introduced.

Commands executed successfully:

```powershell
$env:CGO_ENABLED = '0'
go mod tidy
go test -count=1 -v ./internal/conversation/...
$env:TETHER_TEST_OLLAMA_URL = 'http://127.0.0.1:11434'
$env:TETHER_TEST_OLLAMA_BIN = (Get-Command ollama).Source
go build -o tether.exe ./cmd/tether
go test -count=1 -v ./...
```

The full suite included Phase 1's startup isolation and Phase 2's live running/stopped Ollama tests without skips. Native execution on other operating systems and release cross-compilation remain outside this phase's acceptance tests.

---

## Phase 4 – Runtime Client + SSE Chat

**Focus:** Streaming, cancellation, persistence, interface boundary.

| ID | Test | Pass criteria |
|----|------|---------------|
| 4.1 | Unit: Client against httptest OpenAI-compatible server | Tokens are yielded; final `Done` chunk arrives |
| 4.2 | Unit: Context cancel | Cancelling the context aborts the upstream request (verified by httptest connection close or handler context) |
| 4.3 | Integration: `POST /api/chat/stream` | SSE stream contains `token` events followed by `done` |
| 4.4 | Integration: Client disconnect mid-stream | Server cancels upstream; no goroutine leak (smoke with short timeout) |
| 4.5 | Integration: Messages persisted | After stream completes, `GET /api/conversations/{id}` shows user + assistant messages |
| 4.6 | Error path | Provider 5xx or connection refused → SSE `error` event with code/message |
| 4.7 | Modularity | Runtime client does not import discovery or server packages |

### Phase 4 execution record — 2026-12-05

**4.1–4.7 PASS**, CGO_ENABLED=0. TestClientStreamsIncrementally verifies tokens arrive before the upstream completes (4.1); TestClientCancellationAbortsUpstream verifies context cancellation, closed upstream handler and output-channel exit (4.2). TestChatSSEAndPersistence verifies ordered token/done events and GET history (4.3/4.5). TestChatDisconnectCancelsAndPersistsPartial verifies upstream cancellation and partial persistence within a bounded wait; TestRepeatedDisconnectCleanup repeats eight disconnects and checks bounded goroutine cleanup (4.4). TestChatProviderErrorsAreSSE and TestChatConnectionRefusedIsSSE cover HTTP 500, truncated streams and refused connections (4.6). Import inspection confirms runtime imports neither discovery nor server (4.7). TestLiveChat streamed and persisted an actual Ollama response. TestConfiguredDiscoveryBinary exercised creation, SSE and history using curl against a freshly built binary before frontend implementation. The full `go test -count=1 -v ./...` suite passed with both Phase 2 live checks and live chat enabled; build passed. No required Phase 4 check was skipped.

---

## Phase 5 – Minimal Frontend

**Focus:** UI respects backend contracts and model-switch rule.

| ID | Test | Pass criteria |
|----|------|---------------|
| 5.1 | Manual / Playwright: Model list | UI shows models + provider status from `/api/models` |
| 5.2 | Manual: Select model → chat | Creates conversation via API; chat view loads |
| 5.3 | Manual: Send message | Tokens stream into the UI; final message appears |
| 5.4 | Manual: Model switch | New conversation is created; old conversation remains in sidebar with original model |
| 5.5 | Manual: Refresh | Conversation list and current messages survive page reload |
| 5.6 | Network: Frontend never calls provider ports directly | Browser network tab shows only Tether origin calls |
| 5.7 | Build | `npm run build` succeeds; production assets can be embedded |

**Portability / modularity:** UI contains zero hard-coded `localhost:11434` or similar. All model/chat traffic goes through the Go API.

### Phase 5 execution record — 2026-12-05

**5.1–5.7 PASS**. `npm --prefix web run test:e2e` built the Svelte frontend, compiled a production Go binary embedding those assets, and passed both headless Edge/Playwright tests. The first test checks models/status (5.1), real POST creation on selection (5.2), visible first token while still generating plus final text (5.3), distinct conversation IDs and original model/history on switch (5.4), persisted messages after reload (5.5), and browser network requests exclusively to the Tether origin (5.6). Build completed successfully and the browser loaded the embedded assets (5.7). The second test verifies provider failures and stopped/partial responses remain usable after refresh. UI was visually inspected from `.tether/phase5-chat.png`. APIs and database were real; only the local model provider was a deterministic fixture. Go build and `CGO_ENABLED=0 go test -count=1 ./...` passed with live Phase 2/4 checks enabled before Phase 6 started.

---

## Phase 6 – Skills Loader & Registry

**Focus:** Data-driven skills, atomic reload, failure isolation.

| ID | Test | Pass criteria |
|----|------|---------------|
| 6.1 | Unit: Load valid skill | Skill appears in Snapshot() with correct fields |
| 6.2 | Unit: Malformed YAML | Skill is skipped; loader returns no error; process stays alive |
| 6.3 | Unit: Missing skills dir | Created or handled gracefully; no panic |
| 6.4 | Integration: `GET /api/skills` | Returns the example skill |
| 6.5 | Integration: System fragment injection | Chat request to a provider includes the skill system text when configured to do so |
| 6.6 | Atomicity | Concurrent Snapshot() during Reload() never returns partial/torn data |
| 6.7 | Portability | Skills are loaded from the resolved SkillsDir; moving `TETHER_HOME` picks up the new location |

**Modularity check:** Server and runtime receive skills only through the Registry interface.

### Phase 6 execution record — 2026-12-05

**Result: PASS (6.1–6.7), Windows/amd64, CGO_ENABLED=0.** Phase 5's complete browser/build gate and the Go regression passed before this phase began.

| ID | Evidence | Result |
|----|----------|--------|
| 6.1 | TestLoaderValidationAndSnapshot and TestExampleBootstrapAndMissingLibrary load valid YAML/defaults and verify the example fields and nonempty system text | PASS |
| 6.2 | TestLoaderValidationAndSnapshot and TestSnapshotDeepCopyAndSkipInvalid skip malformed, missing-required-field, unknown-field and invalid nested-data skills without stopping the loader | PASS |
| 6.3 | TestExampleBootstrapAndMissingLibrary creates a registry for an absent library and gets an empty snapshot, then creates/bootstrap-loads it; existing edits are preserved | PASS |
| 6.4 | TestExampleSkillsAPIAndSystemInjection requests the real chi GET /api/skills and verifies example-echo; TestConfiguredDiscoveryBinary also verifies the startup-bootstrapped example through curl against the actual binary | PASS |
| 6.5 | TestExampleSkillsAPIAndSystemInjection captures actual upstream HTTP requests for two chat turns: the enabled example's system fragment appears exactly once before history, the disabled fragment is absent, tools remain omitted, and no fragments are persisted into history | PASS |
| 6.6 | TestConcurrentSnapshotsDuringReload runs eight readers while publishing thirty complete library generations; no partial or mixed generation is observed. TestSnapshotDeepCopyAndSkipInvalid verifies nested schema/list mutations cannot change the stored snapshot | PASS |
| 6.7 | TestSkillsHomeRelocation changes TETHER_HOME, resolves each SkillsDir and verifies only that home's skill is loaded | PASS |

Import inspection confirms runtime knows nothing about filesystem skills/discovery/server; server reads skills through Registry and forwards only system messages to Client. Store/Provider/Client/Registry method signatures are preserved. The stable skill YAML format is unchanged; existing enabled flags select always-on system fragments. Tool execution, slash interception, runners and automatic watching remain deferred.

Final regression commands passed:

```powershell
$env:CGO_ENABLED = '0'
$env:TETHER_TEST_OLLAMA_URL = 'http://127.0.0.1:11434'
$env:TETHER_TEST_OLLAMA_BIN = (Get-Command ollama).Source
go test -count=1 -v ./...
npm --prefix web run test:e2e
go build -o tether.exe ./cmd/tether
```

The Go regression included the live running/stopped Ollama discovery and real streamed chat checks, without skips. Both Playwright tests passed again after skill injection was enabled, using a production binary with embedded assets. A separate eight-disconnect cleanup smoke passed. No later phase was marked complete.

---

## Phase 7 – Slash Commands + Basic Tools

**Focus:** Intercept path + graceful tool support.

| ID | Test | Pass criteria |
|----|------|---------------|
| 7.1 | Unit: MatchSlash | Correct skill + remainder extracted; non-matching lines return false |
| 7.2 | Integration: `/echo hello` (or example trigger) | Backend intercepts; appropriate system/tool behaviour occurs before or instead of normal completion |
| 7.3 | Tool definitions | When tools are present and model supports them, they appear in the upstream request |
| 7.4 | Graceful omission | When tool support is disabled/unknown, request is still valid and completes |
| 7.5 | UI | Tool call / result (if any) is visible in the chat transcript at a basic level |

### Phase 7 execution record - 2026-12-05

**Result: PASS (7.1-7.5), Windows/amd64, CGO_ENABLED=0.** Readiness was established by rerunning the full Go regression with the live Ollama checks enabled and both existing browser tests before implementation. Phase 7 was not marked complete until the final regression passed.

| ID | Evidence | Result |
|----|----------|--------|
| 7.1 | TestMatchSlashExactToken covers exact/case-sensitive tokens, leading spaces, tabs, Unicode whitespace, newlines, empty arguments, prefix collisions and disabled/nonmatching skills | PASS |
| 7.2 | TestSlashInterceptAndGracefulToolOmission captures real upstream requests and verifies selected-skill system context and stripped arguments before inference, with the original command retained in SQLite. The browser test also checks /echo hello reaches inference as hello | PASS |
| 7.3 | TestToolsOfferedStreamedPersistedAndReplayed verifies known-support models receive skill definitions. TestClientFunctionToolsAndFragments verifies OpenAI type:function envelopes, schema data and indexed name/argument assembly. TestOllamaToolCapabilities and TestToolSupportOverrides verify support inputs | PASS |
| 7.4 | TestSlashInterceptAndGracefulToolOmission exercises both unknown and explicit false support, verifies the tools key is absent and the stream completes. The browser test independently verifies the unknown-capability model follows the plain-text path | PASS |
| 7.5 | The new Playwright test displays streamed function names/arguments and explicit runner_unavailable results, reloads and verifies the persisted transcript, and checks the browser remains on its own origin with no page errors | PASS |

Additional tests passed for version-1 to version-2 migration without loss of old history, tool metadata across close/reopen, interrupted tool calls and cancellation, partial-call text replay, validated tool names/IDs/JSON arguments and bounded call counts. Existing conversation/model immutability tests still pass. A curl test exercised tool_call/tool_result SSE from a newly compiled Tether binary before UI work. Screenshot .tether/phase7-tools.png was visually inspected.

Only the tool surface is enabled: model requests are displayed and receive explicit unavailable-execution results; no arbitrary runners or automatic follow-up inference loop execute. Store, Provider, Client and Registry method signatures remain unchanged. New data contracts, schema 2, capability overrides and the additive tool_result SSE event are documented consistently in AGENTS_Tether.MD, SPECS.MD and ARCH.MD. SQLite imports remain confined to conversation, runtime remains independent of providers/server/skills, and no provider-name switches were added to handlers or runtime.

Final commands (all exited 0):

```powershell
$env:CGO_ENABLED = '0'
# Go must be on PATH for the browser harness, or set GO to its executable.
npm --prefix web run test:e2e
$env:TETHER_TEST_OLLAMA_URL = 'http://127.0.0.1:11434'
$env:TETHER_TEST_OLLAMA_BIN = (Get-Command ollama).Source
go test -count=1 ./...
go build -o tether.exe ./cmd/tether
go build ./cmd/tether
```

All three Playwright tests passed against an actual production binary with embedded assets and SQLite; only the model provider was a controlled fixture. The Go regression included the existing real Ollama discovery/streamed-chat and isolated stopped-Ollama checks without skips. No Phase 8 or later implementation was included.

---

## Phase 8 – Developer Mode

**Focus:** Dev flag isolation + hot reload.

| ID | Test | Pass criteria |
|----|------|---------------|
| 8.1 | Flag | `--dev` or `TETHER_DEV=1` enables live static serving |
| 8.2 | Live frontend | Editing a Svelte file (in dev) is reflected without recompiling the Go binary |
| 8.3 | Skills hot-reload | Changing a `skill.yaml` results in updated `/api/skills` without restart |
| 8.4 | Debug routes | `/api/debug/*` exist only when dev mode is on |
| 8.5 | Isolation | Production mode (no flag) still embeds frontend and does not watch files |
| 8.6 | No semantic change | Conversation and model-switch rules remain identical in dev and prod |

### Phase 8 execution record - 2026-12-05

**Result: PASS (8.1–8.6), Windows/amd64, CGO_ENABLED=0.** Readiness was established by rerunning the full Go regression with live Ollama checks and the three existing browser tests before implementation. Phase 8 was marked complete only after the final gates below passed.

| ID | Evidence | Result |
|----|----------|--------|
| 8.1 | devmode.spec.js starts the same compiled Go binary in isolated homes with --dev and TETHER_DEV=1; curl verifies health.dev and HTTP verifies the live Vite client is served in both modes | PASS |
| 8.2 | Actual Edge browser opens the Go proxy; editing a copied App.svelte updates visible text through Vite/HMR. The document marker, binary SHA-256 and live Go process remain unchanged; no browser errors occur | PASS |
| 8.3 | Both developer processes expose changed skill descriptions through /api/skills without restart. TestSkillWatcherEditsAtomicSavesAndDirectoryChanges additionally verifies atomic file saves, new/renamed folders, removal, malformed YAML recovery and cancellation | PASS |
| 8.4 | The binary test and TestDevelopmentProxyAndProductionIsolation verify /api/debug/status returns 200 only in dev, 404 in production; unknown debug APIs remain 404 rather than reaching the frontend proxy | PASS |
| 8.5 | Production serves embedded assets without the Vite client, live-edit marker or Dev mode badge; changing its skill file leaves the API snapshot unchanged. Main constructs no watcher in production | PASS |
| 8.6 | Actual dev/production APIs create separate conversations for different models, retain the original model/history, stream identical responses and persist equivalent message fields. Captured inference payloads match exactly; existing model-switch browser and SQLite immutability tests also pass | PASS |

TestSkillWatcherMissingAndReplacedRoot also verifies a missing root can appear and an empty root can be replaced. On Windows, child watches are released before renaming the root, because Windows can reject renaming an ancestor of open directory watches. TestSkillWatcherValidationAndClose verifies clean close and rejects duplicate starts. Watcher errors are nonfatal and the existing registry remains responsible for atomic snapshots. All application paths still come from config; fsnotify imports are confined to devmode, SQL imports to conversation, and runtime remains independent of discovery/server/skills.

Final commands (all exited 0):

```powershell
$env:PATH = 'C:\Program Files\Go\bin;' + $env:PATH
$env:CGO_ENABLED = '0'
npm --prefix web run test:e2e
$env:TETHER_TEST_OLLAMA_URL = 'http://127.0.0.1:11434'
$env:TETHER_TEST_OLLAMA_BIN = (Get-Command ollama).Source
go test -count=1 -v ./...
go build -o tether.exe ./cmd/tether
go build ./cmd/tether
```

All eight Playwright tests passed (three existing regressions plus five developer-mode tests), using actual Go binaries and SQLite with a controlled model provider. The full Go suite passed with real running/stopped Ollama discovery and streamed chat enabled, without skipped tests. Go output is recorded locally in .tether/phase8-go-tests.log. The production frontend built successfully; .tether/phase8-dev-mode.png was visually inspected. No conversation/schema/skill format changes or Phase 9 features were introduced.

---

## Phase 9 – Additional Providers + Hardening

**Focus:** Breadth + final portability proof.

| ID | Test | Pass criteria |
|----|------|---------------|
| 9.1 | Each new provider | Discover returns namespaced models or clear status error |
| 9.2 | Custom endpoint | Config-only provider works without code change |
| 9.3 | Cross-compile | `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build` (and darwin/windows) succeeds |
| 9.4 | Relocation proof | Build binary → copy binary + fresh `TETHER_HOME` tree to another directory/machine → run → models and skills still work (provider URLs may need config tweak) |
| 9.5 | Full regression | All tests from Phases 1–8 still pass |
| 9.6 | No CGO | Final binary has CGO disabled; `go env CGO_ENABLED` is 0 during build |

### Phase 9 execution record - 2026-12-05

**Result: PASS (9.1–9.6).** Native execution: Windows/amd64. Before implementation,
the complete Go regression with live Ollama checks and all eight Phase 5–8
Playwright tests passed again. Phase 9 was marked complete only after the final
gates below passed.

| ID | Evidence | Result |
|----|----------|--------|
| 9.1 | TestAdditionalProvidersRegisteredAndConfigurable checks init registration, endpoint replacement, namespaced/raw model IDs, path prefixes, disabled probes, freeze protection and clear HTTP/invalid-URL statuses for llamacpp/localai/textgen/koboldcpp/tabbyapi. TestAdditionalProviderTimeouts verifies all five report deadlines; TestProviderHTTPFailures now exercises their malformed/oversized/missing-array/5xx responses too. The actual binary relocation test discovers and streams through all five adapters | PASS |
| 9.2 | TestConfiguredDiscoveryBinary still verifies config-only registration through curl. TestBinaryRelocationAndConfiguredProviders adds a configured-only provider with a prefixed /v1 URL and verifies listing, streaming, raw-ID routing and skill system injection through the actual binary | PASS |
| 9.3 | go run ./scripts/build.go produced linux/amd64, linux/arm64, darwin/amd64, darwin/arm64, windows/amd64 and windows/arm64 artifacts in build/. The helper reads each artifact's build information and verifies target GOOS/GOARCH plus CGO_ENABLED=0; log: .tether/phase9-cross-build.log | PASS |
| 9.4 | TestBinaryRelocationAndConfiguredProviders builds a native executable, creates a fresh home with config/skill data, streams and persists history, then copies the executable and complete home tree into another directory containing spaces, Unicode, percent and fragment characters. The original path is renamed away. Running the copy from another working directory with empty PATH verifies embedded assets, relocated skill edits, seven provider namespaces, streamed chat and unchanged existing history; the archived original bundle remains byte-for-byte unchanged | PASS |
| 9.5 | CGO_ENABLED=0 go test -count=1 -v ./... passed without skips, including real running/stopped Ollama discovery and streamed chat. npm --prefix web run test:e2e built the production frontend and passed all eight browser tests, including live HMR, skills reload, production isolation, model switching and tools | PASS |
| 9.6 | go env CGO_ENABLED returned 0. Both go build -o tether.exe ./cmd/tether and go build ./cmd/tether succeeded; go version -m tether.exe reports CGO_ENABLED=0. All six cross-builds and the relocation test independently inspect binary build settings. go list -deps reported no compiled CgoFiles | PASS |

Final commands (all exited 0):

```powershell
$env:PATH = 'C:\Program Files\Go\bin;' + $env:PATH
$env:CGO_ENABLED = '0'
npm --prefix web run test:e2e
go run ./scripts/build.go
go mod tidy
$env:TETHER_TEST_OLLAMA_URL = 'http://127.0.0.1:11434'
$env:TETHER_TEST_OLLAMA_BIN = (Get-Command ollama).Source
go test -count=1 -v ./...
go build -o tether.exe ./cmd/tether
go build ./cmd/tether
go env CGO_ENABLED
go version -m tether.exe
go list -deps -f '{{if .CgoFiles}}{{.ImportPath}}{{end}}' ./cmd/tether
go vet ./...
```

Go regression output is recorded in .tether/phase9-go-tests.log. Make is not
installed in this workspace, so the new Make cross-build targets were checked
by inspection and their shared Go helper was executed directly. The new provider
tests use controlled OpenAI-compatible HTTP fixtures; native installations of
those five servers were not required by 9.1/9.2 and were not claimed. Cross-built
Unix and arm64 binaries were compiled and inspected, not executed on target
machines. Relocation was exercised natively on Windows, satisfying the allowed
other-directory branch of 9.4.

Import inspection confirms path policy remains in config, SQLite in conversation,
and filesystem watching in devmode. No provider switches or provider URLs were
added to server/runtime/frontend. All inference still uses the single runtime
client; existing interfaces, skill/conversation formats and schema 2 are unchanged.
Config examples and the three foundation documents describe all built-in keys,
overlapping default ports, disable semantics, custom names and release targets.

---

## Multimodal M1 – Attachment Foundation — 2026-12-05

**PASS: M1.1–M1.6**, defined in `AGENTS+SPECS+ARCH+PHASES+TEST_input.MD`.
The feature document contains the per-ID evidence table and phase completion.

- Migration tests verify schema 2 → 3, preservation of history/model immutability,
  and rollback on migration failure.
- Attachment service and HTTP tests verify allowed upload/processing state,
  relative-only metadata, MIME rejection before file creation, known/unknown/
  lying/chunked size enforcement, and both file/row removal.
- A real closed-home copy, unavailable original path and changed TETHER_HOME
  verify relocation of bytes and unchanged existing chat history.
- Additional failure/cancellation/state/concurrent-upload tests and chat deletion/
  clear integration cover filesystem cleanup, rollback and startup reconciliation.
  API resources are verified inaccessible outside 127.0.0.1.
- TestConfiguredDiscoveryBinary exercises upload/list/delete with curl against
  the compiled executable while retaining the existing chat and tool checks.
- Final `CGO_ENABLED=0 go test -count=1 -v ./...` passed, including running/stopped
  Ollama and live chat without skips. Log: .tether/m1-go-regression-final.log.
- All **18** Playwright browser/native tests passed with the managed Ollama gate
  enabled. Frontend production build passed. Log: .tether/m1-browser-regression.log.
- CGO-free production build and go vet passed. Build information confirms
  CGO_ENABLED=0; the dependency query found no CgoFiles. Native execution was
  Windows/amd64, with no claim of native acceptance on other platforms.

The existing cancellation test now waits for its fake provider to start before
DELETE; this fixes a fixture race without relaxing the cancellation requirement.
M1 processing denotes staged input only. Extractors, prompt injection, vision,
frontend uploads and aggregate quotas remain in M2–M5. Tests used isolated homes;
the installed command/user's conversation home was not upgraded.

## Multimodal M2 – Text and PDF Extraction — 2026-12-05

**PASS: M2.1–M2.4.** The per-ID acceptance table, implementation boundaries and
PDF support limits are recorded in AGENTS+SPECS+ARCH+PHASES+TEST_input.MD.

- Exact UTF-8 content, newline preservation, text format selection, file/output
  byte limits, truncation notices and invalid text are verified against real files.
- A 1000-page PDF test extracts only the first 50 pages, does not parse broken
  later contents, and asserts bounded input reads. PDF tests also cover compressed
  streams/objects, modern xrefs, Unicode, Form text, image skipping and malformed/
  cyclic/decompression-bomb input. A 12-second bounded fuzz run passed.
- Actual upstream HTTP capture verifies marked ready-only text, page/filename
  provenance, combined prompt limits, omission of pending/error/image parts and
  no duplicate or persisted attachment blocks across turns. Compiled-binary curl
  acceptance verifies upload, ready polling, inference context and deletion.
- Cancellation tests verify parser exit, two-worker bounds, cancel/join before
  removal, no late file/row recreation, and deletion timeout cleanup during an
  unrelated upload. M1 staging records resume through the new workers.
- The final CGO-free Go suite passed with live Ollama gates enabled and no skips:
  .tether/m2-go-regression-final.log.
- All **20** Playwright browser/native tests passed with managed Ollama enabled:
  .tether/m2-browser-regression-final.log. The two new tests cover uploads, progress,
  draft/history persistence, previews, PDF provenance, drops/errors, model isolation,
  removal and narrow layout. Dark/narrow screenshots were visually inspected.
- go vet passed; all six release binaries cross-built and verified CGO_ENABLED=0:
  .tether/m2-vet.log and .tether/m2-cross-build.log. There are no new dependencies or
  compiled CgoFiles. Other-platform native execution is not claimed.

The native test fixture now awaits WebView2's first page after CDP connection;
this corrects an intermediate 19/20 run's initialization race. All original
application/URL/shutdown assertions remain, and the final complete run passed.
Schema remains 3. Only text/PDF extraction is enabled; M3–M5 are not complete.
User history/installed binaries were not migrated or replaced during verification.

## Continuous Rules for Every Phase

### Desktop window and theme acceptance - 2026-12-05

The user-requested Windows desktop host and light/dark toggle were validated
after Phases 1–9. This does not change the completed phase contracts.

- `npm --prefix web run test:e2e`: all **10 tests passed**. The theme test starts
  with an emulated dark OS preference, switches by keyboard, refreshes and verifies
  the explicit light preference persists. Existing chat/tools/developer-mode
  regressions remain green.
- `desktop.spec.js` launches the actual compiled binary with --desktop, connects
  to its native WebView2 renderer using a debugging port supplied only to the test
  child process, switches theme, sends a fixture chat and closes the native window.
  The process exits 0 and its backend becomes unavailable. Relaunching the same
  profile/origin restores both dark mode and the saved conversation, then closes
  cleanly again. No browser page errors occur.
- `TestDesktopOriginAndProfileValidation` rejects remote/wildcard desktop origins
  and unresolved profile paths. `TestServerCancellationDrainsAndReleasesPort`
  verifies bounded cancellation. `TestDesktopStartupFailureStopsServer` verifies
  failed window startup does not leave a backend running.
- `CGO_ENABLED=0 go test -count=1 -v ./...` passed with live Ollama discovery,
  stopped-service and streamed-chat checks enabled and no skipped tests; final
  output: .tether/desktop-go-tests-final.log. One earlier run during concurrent
  cross-builds exceeded the existing curl acceptance test's five-second stream
  deadline. No timeout was loosened; the complete rerun passed after those builds.
- `go run ./scripts/build.go` successfully built and inspected all six OS/arch
  release targets with CGO_ENABLED=0; log: .tether/desktop-cross-build.log. Linux
  and macOS retain server mode with an explicit unsupported error for --desktop.
  Native desktop execution was verified on Windows/amd64 only.
- `go build -o tether.exe ./cmd/tether` and `go vet ./...` passed with CGO disabled.
- A separate actual native-window trial used the installed
  LiquidAI/lfm2.5-1.2b-instruct:latest Ollama model and the existing trial home.
  It returned a complete reply, persisted user/assistant messages and exited 0
  when its window closed. The dark-mode preference was saved. Evidence:
  .tether/native-liquid-results.json and .tether/native-liquid-dark.png.

The light, dark and native-window screenshots were inspected. Runtime, discovery,
conversation formats and schema 2 remain shared with server mode. Renderer
preferences/cache derive from config's DataDir/webview2; changing origins changes
the renderer's localStorage selection, while SQLite history stays in the same DB.

1. `CGO_ENABLED=0 go test ./...` must stay green.  
2. No package outside `config` may compute user home or data paths.  
3. No package outside `discovery` may know concrete provider URLs.  
4. Frontend must never open connections to model provider ports.  
5. Model switch must always create a new conversation (asserted in Phase 5+ tests).  
6. Adding a new provider must not require editing server or runtime packages.

These tests deliberately punish architectural drift. If a test becomes hard to write, the design is being violated.

### Content-based conversation titles - 2026-12-05

The user-requested sidebar naming update passed the following checks:

- TestContentTitleAndStableCustomNames: new/model-named chats use the first user
  message; system/later messages do not rename them; explicit custom titles and
  original message text remain intact. Unicode and long excerpts stay valid and
  bounded at 60 characters.
- TestLegacyTitleRepairPreservesHistoryAndRecency: reopening repairs an old raw
  model-name title without changing model identity, timestamps or history; repair
  is idempotent. TestFailedFirstAppendRollsBackTitle verifies insertion failure
  rolls back title and metadata together.
- All 10 Playwright tests passed. The chat test verifies the initial New chat
  placeholder, content title above the model line, refresh persistence and model
  switching into a separate conversation. Native-window, theme, tools and
  developer-mode regressions remain green.
- The complete CGO_ENABLED=0 Go regression passed with real Ollama checks enabled;
  log: .tether/content-titles-go-tests.log. Frontend and native binary builds passed.
- Reopening the actual trial home updated four existing conversation titles.
  Before/after comparison verified all message data, conversation IDs, model IDs
  and timestamps remained unchanged. Evidence: .tether/content-titles-verification.json.

Store interfaces, API response shapes and SQLite schema 2 remain unchanged.
Titles are local first-message excerpts; no additional model requests are made.

### Slash-skill prompt isolation regression - 2026-12-05

Root cause: the shipped example-echo command's System fragment was injected on
every turn. With the installed LiquidAI/lfm2.5-1.2b-instruct:latest model, the
user's C++ request plus that instruction produced a reformulated user request;
the same request without it generated code. Evidence: .tether/echo-exact-prompt.json.

The fix matches commands once against the existing atomic snapshot. Triggerless
enabled prompts remain always-on; triggered prompts apply only to that command's
invoking turn. Disabled/unmatched commands do not inject instructions. Tool
offerings and capability gates remain unchanged; no skill names are special-cased.

- TestCommandPromptsAreScopedToTheirInvocation covers ordinary coding requests,
  exact /echo and /translate commands, disabled commands and prefix mismatches.
  Global instructions remain present; unrelated command prompts stay absent.
- TestExampleSkillsAPIAndSystemInjection captures actual upstream HTTP payloads
  for two ordinary turns with the bootstrapped echo example still enabled and a
  triggerless global skill: only the global fragment appears, without duplication
  or persisted system messages. Existing slash/tool integration tests still pass.
- All 10 browser/native tests passed. Browser assertions now verify ordinary
  inference and post-command turns do not carry echo system instructions, while
  explicit /echo still includes its invocation context.
- The full CGO_ENABLED=0 Go regression passed with live Ollama checks enabled;
  log: .tether/skill-scope-go-tests.log. The production frontend and updated native
  binary built successfully.
- An actual native-window trial using the existing trial home's enabled example
  skill and LiquidAI model generated separate C++ majority-element and Rust binary
  search code responses in a fresh conversation. Both completed and persisted;
  there were no page errors and the window closed with exit 0. Evidence:
  .tether/native-code-results.json and .tether/native-code-replies.png. This verifies
  response routing, not the correctness of model-generated programs.

Registry/Client/Store interfaces, skill YAML fields and SQLite schema remain
unchanged. Existing echoed history is retained; New chat avoids replaying those
earlier responses. The foundation documents describe the corrected activation rule.

### Global Tether command and complete owned-process shutdown - 2026-12-05

The user selected a Tether-owned Ollama daemon, with independently started Ollama
services left untouched. scripts/install-windows.ps1 installed the per-user
executable and Tether.cmd on the user PATH, preserving the explicitly selected
trial home. Get-Command Tether resolved outside the repository.

The installed command itself was launched as `Tether` from the Windows Temp
directory with no TETHER_HOME environment override. It opened the native app,
started its private Ollama daemon, listed LiquidAI/lfm2.5-1.2b-instruct:latest and
returned READY in an actual chat. Closing the native window returned exit 0.
All 14 tracked launcher/backend/renderer/Ollama/model/console processes were gone
and the backend port was closed. The independent shared Ollama service still
responded with its unchanged model list. Evidence:
.tether/installed-command-verification.json.

Windows desktop now starts its worker suspended inside a non-breakaway Job
Object. Graceful window close cancels inference, drains HTTP and closes SQLite
before the supervisor removes remaining job members and verifies ActiveProcesses
is zero. A supervisor crash closes its job handle and removes its descendants.
No executable-name-based or shared-port-based kill is used.

All **13 Playwright tests passed**, with TETHER_TEST_MANAGED_OLLAMA=1 enabled:

- Native theme/history survives relaunch, with all tracked descendants gone after
  each close.
- Killing the supervisor removes its worker/renderers while the unrelated HTTP
  provider stays available.
- A real private Ollama chat loads a model runner; closing removes its daemon,
  runner, backend and renderers while shared Ollama remains available.
- Closing during generation cancels the upstream request, saves a partial reply,
  removes the owned tree and recovers the partial history on relaunch.
- Existing chat, tools, themes, model-switch, live frontend and skill reload
  regressions passed. Process snapshots: .tether/owned-process-shutdown.json.

The complete CGO_ENABLED=0 Go regression passed with running/stopped Ollama and
live chat checks enabled, without skipped tests; output:
.tether/command-go-tests.log. All six release targets cross-built and verified
CGO_ENABLED=0; log: .tether/command-cross-build.log. Native execution and command
installation were verified on Windows/amd64. Other platforms retain server mode.
Existing model IDs, conversation data, Store/Client/Registry contracts, skill
format and schema 2 remain unchanged. Managed endpoints are session-only and do
not rewrite config.yaml. The selected existing trial history remains available.

### Chat navigation, formatted replies, fresh startup and deletion - 2026-12-05

All five user-requested UI changes passed their checks. The installed Tether
command was rebuilt after validation; all deletion tests used isolated test homes,
not the user's chat library.

- All **16 Playwright tests passed**, with the real managed Ollama gate enabled.
  Existing chat/tool/theme/native-shutdown/developer-mode tests remain green.
  Historical refresh/relaunch checks now explicitly reopen saved history from the
  sidebar, consistent with the requested fresh startup behavior.
- A delayed response continued in its original chat while a second chat generated
  another reply. Switching back showed the correct completion; unsent drafts stayed
  with their chat, without response mixing or cancellation on navigation.
- Markdown headings/lists/essays and language-labelled, highlighted code panels
  rendered correctly. Code and whole-response clipboard checks passed, accounting
  for Windows clipboard CRLF normalization. Malicious HTML was stripped and remote
  image requests did not occur. Model popover colors matched themed surfaces and
  scrollbars used explicit theme colors. Screenshot: .tether/formatted-chat-dark.png.
- New browser/native launches displayed an empty fresh view while saved history
  stayed in the sidebar. Legacy active-conversation storage was removed; theme and
  selected-model preferences remained available.
- Per-chat deletion removed API access while preserving another chat. Clear all
  supported cancellation at its confirmation dialog, then stopped active inference
  and removed history. The next inference request contained only the fresh user
  message, not old context; deleted chats stayed absent after refresh.
- TestPermanentDeleteAndClear verifies message-row removal, no late Append to a
  deleted ID, unrelated history preservation and empty storage after reopening.
  TestDeleteCancelsStreamAndRemovesContext exercises DELETE with curl while a
  response is active and checks inference cancellation/404 afterward.
  TestClearRejectsCreationThatStartedBeforeDeletion verifies that a delayed model
  lookup cannot create a late chat after Clear commits.
- The complete CGO_ENABLED=0 Go regression passed with real running/stopped Ollama
  and live chat enabled, without skips; log: .tether/ui-upgrade-go-tests.log.
  go vet passed. All six release targets built and verified CGO disabled; log:
  .tether/ui-upgrade-cross-build.log.
- A final installed-command smoke from another working directory showed the fresh
  interface, all nine existing chats still in the sidebar, and the themed model
  menu. No history changed and no page errors occurred; close returned exit 0.
  Evidence: .tether/ui-upgrade-installed-verification.json and
  .tether/ui-upgrade-installed-fresh.png.

Deletion is explicit permanent removal via the additive Deleter interface; Store,
Client and Registry signatures remain unchanged. SQLite secure_delete is enabled,
but schema stays 2. This clears Tether's stored/replayed conversation context;
external backups and model weights are outside the deletion operation. Foundation
documents and README describe the new behavior and DELETE routes.
