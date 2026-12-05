# AGENTS+SPECS+ARCH+PHASES+TEST_input.MD
# Tether.AI – Multi-Modal Input (V1 Feature)
# Hardened design after design attack

**Version:** 1.0  
**Status:** Binding for implementation of multi-modal attachments  
**Parent documents:** AGENTS_Tether.MD, SPECS.MD, ARCH.MD, Phases.MD, TESTS.MD  
**Rule:** This file extends (does not replace) the parent documents. All Absolute Rules in AGENTS_Tether.MD still apply.

---

# 0. Design Attack Summary

The original multi-modal proposal was attacked for the following failure modes. Each has a concrete mitigation in the design below.

| # | Weakness | Risk during implementation or use | Mitigation |
|---|----------|------------------------------------|------------|
| 1 | In-process extraction of large PDFs/PPTX | Memory spikes, OOM, blocked event loop | Hard page/byte limits + streaming extractors + context cancellation |
| 2 | Assuming vision capability | 400/422 errors from text-only models | Explicit capability registry; never send image parts unless allowed |
| 3 | Storing absolute paths | Breaks portability when `$TETHER_HOME` moves | Only relative paths stored in DB |
| 4 | Attachments survive model switch incorrectly | Confused context or orphaned files | Attachments belong to a conversation; model switch creates new conversation (existing hard rule) |
| 5 | No virus / zip-bomb protection | DoS via malicious PDF/Office files | Size limits, page limits, decompression bomb guards, allow-list only |
| 6 | Frontend doing extraction | Inconsistent results, security surface | Frontend only uploads; all extraction is server-side |
| 7 | Blocking upload handler | Poor UX, timeouts | Process asynchronously where possible; return “processing” state |
| 8 | Unbounded attachment accumulation | Disk fill | Per-conversation and global quotas + explicit delete API |
| 9 | Mixing extracted text into system prompt carelessly | Prompt injection / context dilution | Clear demarcation (`[Attachment: name]`), size truncation, user-visible |
| 10 | CGO creep (poppler, libreoffice, etc.) | Breaks pure-Go / cross-compile promise | Pure-Go extractors only for V1; external binaries are opt-in feature-detected |
| 11 | Video/audio treated as first-class | Scope explosion, missing deps | Explicitly secondary; key-frame + transcript only, feature-flagged |
| 12 | No migration for new DB tables | Future pain | Versioned migration in conversation/attachment store |
| 13 | Race between upload and chat send | Missing content in first message | Chat assembly always re-reads current attachments; upload returns ready state |
| 14 | Large base64 images in JSON | Memory + token blow-up | Prefer provider file references or controlled downscaling; size caps |

The design that follows eliminates or contains every item above.

---

# 1. SPECS – Multi-Modal Input

## 1.1 Goal
Allow users to attach files (documents, images, and limited audio/video) to a conversation so that local models can use their content. Extraction and normalisation happen on the server. The model only ever receives text or OpenAI-compatible multi-modal content parts.

## 1.2 Supported modalities (V1)

| Category | Extensions / MIME | Behaviour |
|----------|-------------------|-----------|
| Text | .txt .md .csv .json .log | Direct text |
| PDF | .pdf | Text extraction (page-capped). Optional page images only for vision models |
| Office | .docx .pptx .xlsx | Text extraction (pure-Go) |
| Images | .png .jpg .jpeg .webp .gif | Stored + passed as image parts **only** if model is vision-capable |
| Audio | .mp3 .wav .m4a .ogg | Optional transcription (feature-flagged, external or future pure-Go) |
| Video | .mp4 .webm | Optional key-frame extraction + optional transcription (feature-flagged) |

Anything not in the allow-list is rejected at upload.

## 1.3 User-visible behaviour
- Drag-and-drop or file picker on the chat input.
- Attachments appear as chips (filename, size, type, processing state).
- User can remove an attachment before it is consumed.
- Attachments stay with the conversation across reloads.
- Model switch creates a **new** conversation; attachments do not move.
- Extracted text is visible to the user on demand (transparency).

## 1.4 Limits (defaults – configurable)
- Max file size: 80 MB
- Max pages (PDF/Office): 50
- Max extracted text per file: 128 kB (truncated with notice)
- Max images per conversation turn: 8
- Max total attachment storage per conversation: 500 MB
- Global logical attachment quota: 2 GiB (M5 default; configurable)
- M5 quota charges include original bytes plus a bounded prepared-content/metadata allowance, as detailed in its execution record. They are not filesystem free-space measurements.
- Concurrent extractions per process: 2

## 1.5 Non-goals (V1)
- Full OCR of scanned PDFs
- Native video understanding
- In-browser extraction
- Automatic summarisation of long documents (can be a skill later)
- Cloud storage backends

---

# 2. ARCH – Multi-Modal Input

## 2.1 Package placement

```
internal/attachment/
├── types.go              # Attachment, ContentPart, ExtractOptions
├── registry.go           # Extractor registry (same pattern as discovery)
├── service.go            # Orchestration, quotas, state machine
├── store.go              # Metadata in SQLite + filesystem
├── migrate.go            # DB migration for attachment tables
├── vision.go             # Model vision capability check
└── extractors/
    ├── text.go
    ├── pdf.go
    ├── office.go
    ├── image.go
    ├── audio.go          # stub / feature-flagged
    └── video.go          # stub / feature-flagged
```

## 2.2 Core types

```go
type ContentPart struct {
    Type     string            // "text" | "image_url"
    Text     string
    ImageURL string            // data: URL or controlled local reference
    Meta     map[string]string // page, width, height, etc.
}

type Attachment struct {
    ID             string
    ConversationID string
    Filename       string
    Mime           string
    SizeBytes      int64
    RelativePath   string      // NEVER absolute
    Status         string      // "pending" | "processing" | "ready" | "error"
    Error          string
    Extracted      []ContentPart
    CreatedAt      time.Time
}

type Extractor interface {
    Name() string
    CanHandle(mime, filename string) bool
    Extract(ctx context.Context, fullPath string, opts ExtractOptions) ([]ContentPart, error)
}
```

## 2.3 Storage layout (portable)

```
$TETHER_HOME/data/
├── tether.db
└── attachments/
    └── {conversation_id}/
        └── {attachment_id}_{sanitised_filename}
```

- DB stores only `RelativePath`.
- On `$TETHER_HOME` move, everything remains valid.
- Sanitisation: UUID prefix + limited character set; no user-controlled path segments.

## 2.4 State machine

```
upload → pending → processing → ready
                           ↘ error
```

- Chat assembly **only** uses attachments in `ready` state.
- Frontend polls or receives status via existing conversation fetch / SSE side-channel.

## 2.5 Message assembly rules (critical)

When building the prompt for `runtime.Client`:

1. Load all `ready` attachments for the conversation (or the current turn policy).
2. For each text part: inject as a clearly demarcated user or system block:
   ```
   [Attachment: report.pdf — page 1–12]
   ...extracted text...
   ```
3. For each image part: include **only if** `vision.Capable(modelID)`.
4. Enforce total extracted-text budget; truncate with an explicit notice.
5. Never put raw base64 of very large images into the JSON without downscaling or size checks.

## 2.6 Vision capability

```go
func Capable(modelID string, meta discovery.Model) bool
```

Sources (in order):
- Explicit config allow-list
- Model family heuristics (llava, qwen-vl, internvl, moondream, …)
- Discovery metadata if the provider exposes it

Default = false (safe).

## 2.7 API surface

| Method | Path | Notes |
|--------|------|-------|
| POST | `/api/conversations/{id}/attachments` | multipart; returns Attachment with status |
| GET | `/api/conversations/{id}/attachments` | list |
| GET | `/api/attachments/{id}` | metadata |
| DELETE | `/api/attachments/{id}` | removes DB row + file |
| GET | `/api/attachments/{id}/content` | optional raw download (localhost only) |

Error responses use the standard `{ "error": { "code", "message" } }` envelope.

## 2.8 Security controls

- Allow-list of MIME + extension pairs only.
- Max size enforced before writing to disk.
- PDF/Office extractors must apply page and decompression limits.
- No extractor may follow external network links inside documents.
- Context cancellation must abort extraction.
- Attachments are never served outside 127.0.0.1 in V1.

## 2.9 Interaction with existing architecture

- Conversation Store gains an attachment table (versioned migration).
- Runtime Client is unchanged; it only receives already-normalised messages.
- Discovery is used only for vision capability.
- Skills can later request attachment content through the same `ContentPart` abstraction (future).
- Developer mode may expose raw extracted text for debugging.

---

# 3. PHASES – Multi-Modal Implementation

These phases are additive to the main V1 phases and must be executed only after the core conversation + SSE chat path is stable.

### Phase M1 – Foundation (DONE)
**Status:** Completed on 2026-12-05 after M1.1–M1.6 and the core regression gates passed with CGO_ENABLED=0. Execution evidence and scope limits are recorded below. Later phase completion is tracked in its own status and execution record.
- DB migration for attachments table
- Filesystem store with relative paths
- Attachment service skeleton + status state machine
- Upload + list + delete API
- Basic size/MIME validation

### Phase M2 – Text & PDF extractors (DONE)
**Status:** Completed on 2026-12-05 only after M2.1–M2.4, M1 regressions, the full Go/live suite, all 20 browser/native tests, go vet and six CGO-free release builds passed. Per-test evidence and PDF support limits are recorded below. Later phase completion is tracked separately.
- Plain text / markdown / csv extractor
- Pure-Go PDF text extractor with page and byte limits
- Integration into message assembly (text only)
- Frontend upload chips + status

### Phase M3 – Images + Vision gating (DONE)
**Status:** Completed on 2026-12-05 only after M3.1–M3.3, the full Go/live regression with no skips, all 22 browser/native tests, go vet and six CGO-free release builds passed. Evidence and limits are recorded below. Later phase completion is tracked separately.
- Image storage + validation
- `vision.Capable` implementation
- Conditional image part injection
- Frontend thumbnails

### Phase M4 – Office extractors (DONE)
**Status:** Completed on 2026-12-06 only after M4.1–M4.2, the full Go/live regression with no skips, all 24 browser/native tests, go vet and six verified CGO-free release builds passed. Evidence and Office support limits are recorded below. Later phase completion is tracked separately.
- DOCX / PPTX / XLSX text extraction (pure-Go)
- Same limits and demarcation as PDF

### Phase M5 – Hardening & quotas (DONE)
**Status:** Completed on 2026-12-06 only after M5.1–M5.3 passed, including the full Go/live regression with no skipped tests, all 25 browser/native tests, go vet and six verified CGO-free release builds. Per-test evidence and accounting limits are recorded below. Optional audio/video remain unsupported.
- Global and per-conversation quotas
- Truncation notices
- Processing timeout + cancellation tests
- Error surface polish
- Optional audio/video stubs (feature-flagged, off by default)

Each phase must leave the binary buildable and all previous tests green.

---

# 4. TESTS – Multi-Modal

All tests run with `CGO_ENABLED=0`.  
Pass = green + explicit assertions. Fail = any panic, absolute path stored, image sent to non-vision model, or quota bypass.

### M1 Tests
| ID | Test | Pass criteria | Fail criteria |
|----|------|---------------|---------------|
| M1.1 | Migration | `user_version` increases; table exists | Migration error or CGO |
| M1.2 | Upload allowed file | Status becomes ready or processing; relative path stored | Absolute path in DB |
| M1.3 | Upload disallowed MIME | 4xx with clear code | File written to disk |
| M1.4 | Oversize file | Rejected before full write | Partial file left behind without error |
| M1.5 | Delete | DB row + file gone | Orphan file |
| M1.6 | Portability | Change `TETHER_HOME`, old attachments still resolvable via relative path | Broken links |

### M1 execution record — 2026-12-05

**Result: PASS (M1.1–M1.6), Windows/amd64, CGO_ENABLED=0.** The existing full
Go regression passed before implementation. Existing uncommitted UI/chat changes
were preserved; no installed application or user data home was migrated for these
tests. All new upload/deletion/relocation trials used isolated temporary homes.

| ID | Evidence | Result |
|----|----------|--------|
| M1.1 | `TestM1MigrationFromV2PreservesHistory` verifies schema 2 → 3, attachment table creation, identical existing metadata/messages and the immutable-model trigger. `TestM1MigrationFailureRollsBackV2` verifies a conflicting migration leaves version 2/history intact. Existing fresh-schema/future-version/migration tests also pass. | PASS |
| M1.2 | `TestM1UploadAndDelete` and `TestM1AttachmentHTTPAPI` upload through the real service/HTTP API backed by SQLite; status is processing, bytes match, and the stored path is relative. API JSON omits the internal path. | PASS |
| M1.3 | `TestM1RejectedUploadsLeaveNoFiles` and `TestM1AttachmentHTTPRejections` reject disallowed extensions, mismatched MIME/signatures, binary text and disabled audio. HTTP errors are typed 415; no file/metadata remains. | PASS |
| M1.4 | The same rejection tests cover declared oversize, unknown/lying lengths and chunked multipart uploads. The stream stops after cap + one read-only sentinel byte, temporary files/rows are absent, and HTTP returns typed 413. `TestFileLimitBoundaryAndSanitizedPaths` accepts exactly the cap and checks the 80 MiB default. | PASS |
| M1.5 | `TestM1UploadAndDelete` and `TestM1AttachmentHTTPAPI` verify both the DB row and actual file disappear. `TestDeleteAndClearHTTPIncludeAttachmentFiles` and `TestConcurrentUploadsAndConversationCleanup` verify per-chat/clear cleanup and unrelated-chat preservation. Failed deletion restores files; startup recovery is also covered. | PASS |
| M1.6 | `TestM1HomeRelocation` closes SQLite, copies the complete home to a path with spaces/percent/hash, makes the original path unavailable, changes TETHER_HOME, resolves/reopens, verifies the same attachment bytes/IDs and unchanged conversation history, then deletes from the relocated home. | PASS |

Additional tests exercise canceled/broken upload readers, database insertion/state
transition failures, state/path constraints, simultaneous uploads and IPv4-loopback
restrictions. `TestConfiguredDiscoveryBinary` uses curl to upload/list/delete
against the actual compiled binary and checks that staged M1 input never reaches
ordinary string-message/tool inference.

Final verification:

- `CGO_ENABLED=0 go test -count=1 -v ./...`: PASS, including live running/stopped
  Ollama discovery and live chat, with no skipped tests. Log:
  `.tether/m1-go-regression-final.log`.
- `CGO_ENABLED=0 go test ./internal/attachment/...`: covered by the full suite
  and the focused verbose attachment/conversation run; all assertions passed.
- `npm --prefix web run test:e2e`: production frontend build and all **18**
  browser/native tests PASS with `TETHER_TEST_MANAGED_OLLAMA=1`, including native
  shutdown, background responses, deletion, themes, developer mode and managed
  Ollama ownership. Log: `.tether/m1-browser-regression.log`.
- `CGO_ENABLED=0 go vet ./...` and `go build -o .tether/m1-tether.exe ./cmd/tether`:
  PASS. Build information reports CGO_ENABLED=0; the dependency check reports no
  compiled CgoFiles. No new dependencies were added. Native acceptance here is
  Windows/amd64; native execution on other platforms was not claimed.

An intermediate core cancellation regression exposed an existing test race:
SSE headers can arrive before the fake provider begins inference. Its fixture now
waits for inference to start before DELETE, retaining the original cancellation
assertion and timeout. The final complete regression passed.

Implementation clarification: the parent contract keeps all SQLite access in
conversation, so attachment metadata/migration live there behind attachment's
Repository interface. Filesystem path/lifecycle logic stays in attachment and
receives config's resolved DataDir. Processing means staged for later extraction;
M1 does not run extractors, assemble prompts, enable vision, add upload UI or
implement aggregate quotas. Individual upload limits are active; the broader
quota/extraction gates remain assigned to M2–M5. No later phase is marked complete.

### M2 Tests
| ID | Test | Pass criteria | Fail criteria |
|----|------|---------------|---------------|
| M2.1 | Text extractor | Correct content returned | Panic or empty on valid file |
| M2.2 | PDF page limit | Stops at configured max pages | Loads 1000-page PDF fully into memory |
| M2.3 | Message assembly | Extracted text appears demarcated in upstream request | Silent omission or injection into system prompt without marker |
| M2.4 | Cancellation | Context cancel aborts extraction | Goroutine continues |

### M2 execution record — 2026-12-05

**Result: PASS (M2.1–M2.4), CGO_ENABLED=0.** Readiness was established by the
existing Go regression before implementation (.tether/m2-baseline.log). M1's
schema, portable file service and API were extended; existing workspace changes
were preserved. All upload/deletion/relocation trials used isolated test homes;
the installed application and user's conversation home were not upgraded.

| ID | Evidence | Result |
|----|----------|--------|
| M2.1 | `TestM2TextFormatsAndLimits` reads actual UTF-8 files, verifies exact Unicode/newline content for supported text MIME types, bounded truncation, invalid-text errors and file limits. `TestM2WorkersResumeM1AndPersistReadyText` verifies queued M1 input transitions to ready with extracted text persisted in SQLite. | PASS |
| M2.2 | `TestM2PDFPageLimitIsLazy` supplies a real 1000-page PDF, verifies only the first 50 pages plus a truncation notice, leaves deliberately broken later-page content unparsed, and asserts less than 1 MiB of input reads (and less than half the document), rather than loading the full file. `TestPDFByteAndDecompressionLimits` verifies output/stream byte bounds, decompression-bomb rejection and cyclic-page errors. | PASS |
| M2.3 | `TestM2ReadyAttachmentsReachUpstreamWithProvenance` captures real upstream HTTP requests on two turns: exactly one marked ready-text block as user content, original question preserved, no multiplication/persistence into message history, and no move to another conversation. `TestM2PromptReadyOnlyAndBudget` checks filename/page markers, combined byte truncation and omission of processing/error/image parts. `TestConfiguredDiscoveryBinary` uploads/polls/deletes through curl against the compiled executable and checks source markers in its inference requests. | PASS |
| M2.4 | `TestM2ExtractionCancellation` cancels during PDF ReaderAt access, verifies synchronous context.Canceled return and no continued reads, and checks canceled text extraction. `TestM2DeletingProcessingFilesCancelsAndJoins` verifies exactly two active extractors, cancellation/join before deletion/clear and no late files/rows or active extractor leak. `TestCanceledDeletionReleasesFlagsDuringUnrelatedUpload` verifies a timed-out deletion cannot leave a conversation blocked behind another chat's upload. | PASS |

Additional PDF tests cover classic/xref-stream files, compressed objects, PNG
predictors, Flate decoding, ToUnicode Unicode mappings, Form text, skipped
image data, malformed input and dangerous Unicode ranges. FuzzBoundedPDF completed
its 12-second two-worker run without failures; log: .tether/m2-pdf-fuzz.log. This is
a bounded fuzz smoke, not a claim that all possible PDFs have been verified.

Frontend verification adds two browser tests for picker uploads, waiting states,
draft preservation, escaped text previews, drag-and-drop, PDF page provenance,
visible extraction/admission errors, reload/history persistence, model-switch
isolation, removal and a narrow layout. Dark and narrow screenshots were inspected:
.tether/m2-attachments-dark.png and .tether/m2-attachments-narrow.png.

Final gates (all PASS):

- `CGO_ENABLED=0 go test -count=1 -v ./...`, with live running/stopped Ollama
  discovery and live chat enabled and no skipped tests:
  .tether/m2-go-regression-final.log.
- `npm --prefix web run test:e2e`, with TETHER_TEST_MANAGED_OLLAMA=1: production
  frontend build and all **20** browser/native tests passed, including every prior
  chat, tool, theme, background-response, deletion, developer-mode and owned-process
  shutdown test. Log: .tether/m2-browser-regression-final.log.
- `CGO_ENABLED=0 go vet ./...`: PASS; .tether/m2-vet.log.
- `go run ./scripts/build.go -out .tether/m2-build`: all six linux/darwin/windows
  amd64/arm64 binaries built and their target/CGO settings verified. Log:
  .tether/m2-cross-build.log. The dependency query found no compiled CgoFiles.
  Native execution remains Windows/amd64; other targets were compiled, not run.

One intermediate browser run passed 19/20 tests: the native fixture connected to
CDP before WebView2 created a page. It now waits for that page before the existing
URL assertions, without relaxing application behavior checks. The complete final
20-test run passed. Workers also now sleep on bounded notifications when idle;
they do not poll SQLite continuously.

Scope and limits: extraction is server-side, uses no new dependency, CGO, external
binary, network link resolution or image decoding. PDF support is bounded text-layer
extraction, not a complete renderer: encrypted/hybrid-xref PDFs, inline images and
unsupported filters/fonts fail visibly; no OCR is attempted. File/page/text/prompt
limits and explicit notices apply. Schema stays 3, existing Store/Client/Provider/
Registry signatures and string-message wire format stay unchanged. New repository
methods remain implemented by conversation; file paths stay in attachment/config.

Only ready text is injected from a fresh snapshot on each loopback chat request,
as transient marked user-source content before the current question. Pending/error/
image parts never reach inference. Images/vision, Office extraction, audio/video and
aggregate quotas remained in M3–M5 at M2 acceptance; subsequent completion is recorded separately.

### M3 Tests
| ID | Test | Pass criteria | Fail criteria |
|----|------|---------------|---------------|
| M3.1 | Vision true | Image part present in request to LLaVA-style model | Missing |
| M3.2 | Vision false | No image part; text fallback or skip | Image part sent to text-only model |
| M3.3 | Image size cap | Oversized image rejected or downscaled per policy | Unbounded base64 |

### M3 execution record — 2026-12-05

**Result: PASS (M3.1–M3.3), CGO_ENABLED=0.** The existing M2 Go baseline passed
before implementation (.tether/m3-baseline.log). Existing workspace changes were
preserved. Upload, persistence and deletion trials used isolated homes; the
installed application and user's conversation home were not upgraded.

| ID | Evidence | Result |
|----|----------|--------|
| M3.1 | `TestM3VisionGatedImagePartsOnActualUpstreamHTTP` captures actual generic OpenAI HTTP requests on two turns for a LLaVA-style model, a configured override and advertised vision metadata; bounded JPEG image parts and source markers are present, the current question survives and history contains no binary data. `TestConfiguredDiscoveryBinary` verifies enabled image requests through curl against the compiled executable. The M3 browser test verifies thumbnail upload through to captured upstream parts. | PASS |
| M3.2 | The same HTTP test covers text-only models and explicit false overrides, asserting zero image parts plus an omission notice; UI capability metadata matches the server decision. Vision registry tests cover unknown/misleading names, immutable overrides and negative metadata vetoes. Browser/curl tests verify a text-only request carries no image data and switching models creates an isolated conversation. | PASS |
| M3.3 | `TestM3ImageDownscalingAndByteBounds` normalizes an actual large PNG and asserts prepared/thumbnail dimensions and byte caps. `TestM3ImagePixelCapsAndMalformedInputs` rejects oversized dimensions before decoding. `TestM3ImageAdmissionCapsLeaveNoOrphans` verifies streamed encoded-byte rejection and cleanup; `TestM3EightImageLimit` rejects the ninth image. Runtime tests reject oversized, invalid-signature and external image URLs before provider HTTP. | PASS |

Additional tests decode PNG/JPEG/GIF/WebP into bounded JPEGs, composite alpha,
support a partial first GIF frame, respect cancellation, and preserve prepared
images across service reopen/removal. A retained upstream WebP regression fixture
verifies unused Huffman groups are rejected without excessive allocation. The
local decoder's version, license and update procedure are in
internal/attachment/imagecodec/PROVENANCE.md; go.mod/go.sum remain unchanged.

Final gates (all PASS):

- `CGO_ENABLED=0 go test -count=1 -v ./...`, with real running/stopped Ollama
  discovery and live chat enabled, no skipped tests:
  .tether/m3-go-regression-final.log.
- Compiled executable/curl image acceptance:
  .tether/m3-curl-acceptance.log; focused extractor/runtime/vision and HTTP/service
  evidence: .tether/m3-unit-tests.log, .tether/m3-integration-tests.log and
  .tether/m3-focused-final.log.
- `npm --prefix web run test:e2e`, TETHER_TEST_MANAGED_OLLAMA=1: production
  frontend build and all **22** browser/native tests, including prior chat/tools,
  themes, deletion, developer-mode and owned-process shutdown checks:
  .tether/m3-browser-regression-final.log.
- `CGO_ENABLED=0 go vet ./...`: .tether/m3-vet.log.
- `go run ./scripts/build.go -out .tether/m3-build`: all six linux/darwin/windows
  amd64/arm64 binaries built with verified target and CGO settings:
  .tether/m3-cross-build.log. Dependency query found no compiled CgoFiles:
  .tether/m3-cgo-dependencies.log. Native execution is Windows/amd64; other targets
  were compiled, not run.

Dark and narrow screenshots were visually inspected:
.tether/m3-vision-thumbnail-dark.png and .tether/m3-vision-thumbnail-narrow.png.
An intermediate browser run passed 21/22: the existing narrow code-overflow test
read a DOM node being replaced during streaming. It now waits for completion and
retries the same overflow assertion. The final complete 22-test run passed.

Implementation details: encoded image input defaults to 8 MiB, 16 MiPixels and
an 8192-pixel side ceiling; configuration may tighten byte/pixel limits. Normalized
JPEGs are at most 1536 pixels/512 KiB, thumbnails 256 pixels/64 KiB. Eight image
attachments are admitted per conversation, since every turn uses its ready images.
GIF uses the first frame; animated WebP is rejected. No OCR or EXIF orientation
correction is performed. Alpha composites on white; metadata is stripped.

Prepared JPEG/thumbnail data URLs live in existing extracted JSON, so schema stays
3 and original relative filesystem paths/deletion recovery are unchanged. Source
markers and image parts are transient user content; stored questions/history stay
strings. runtime.Message gains optional ContentParts serialization, retaining the
legacy string shape, Client interface and streaming decoder. Provider routing has
no new branches. vision_support overrides take priority; explicit false discovery
metadata safely vetoes name heuristics, then true metadata/known families may
enable vision; unknown defaults false. Frontend and chat share this decision.

Only M3 is newly marked complete. Office, audio/video and aggregate quotas remain
in M4/M5; the current per-file/image caps do not claim aggregate quota coverage.

### M4 Tests
| ID | Test | Pass criteria | Fail criteria |
|----|------|---------------|---------------|
| M4.1 | DOCX/PPTX | Text extracted under limits | Crash or CGO dependency |
| M4.2 | Malformed Office | Error status, process lives | Panic |

### M4 execution record — 2026-12-06

**Result: PASS (M4.1–M4.2), CGO_ENABLED=0.** The current M3 baseline passed before
implementation (.tether/m4-baseline.log). M3's worker registry, portable storage
and ready-only prompt path were ready for this addition. Existing workspace
changes were preserved; tests used isolated homes and did not replace the installed
application or open the user's conversation home.

| ID | Evidence | Result |
|----|----------|--------|
| M4.1 | `TestM4OfficeFormatsAndProvenance` extracts real ZIP/XML DOCX/PPTX/XLSX fixtures, verifies Unicode, Word table text, presentation-order slides, sheet/shared/inline strings, cached values and filename/page markers. `TestM4OfficeTextAndPageLimits` verifies UTF-8 output plus notices stays within a 256-byte configured cap for all formats, and unit caps stop before later Word text, a deliberately malformed later slide or an unresolved later worksheet. `TestM4OfficeAPIErrorRecoveryAndInference` captures actual upstream HTTP on two turns per format, verifying exactly one marked transient text block, current question preserved, no binary/image content and no extracted text in saved chat messages. Compiled-executable curl acceptance verifies upload, processing and marked Office inference. | PASS |
| M4.2 | `TestM4MalformedOfficeAndArchiveGuards` rejects broken ZIP/XML, mismatched/missing required parts, unsafe archive paths, required external slide targets, entity directives, deep XML, invalid shared-string indexes, empty documents, oversized declarations, a compressed expansion bomb and corrupt consumed-entry CRCs. It also verifies cancellation before archive traversal and during XML token processing. `TestM4OfficeAPIErrorRecoveryAndInference` uploads malformed documents through HTTP for all three formats, observes persisted error status with no extracted parts, then uploads valid files and completes chat in the same process. The corresponding browser test repeats error/recovery checks against the actual compiled executable. | PASS |

Final gates (all PASS):

- `CGO_ENABLED=0 go test -count=1 -v ./...`, with real running/stopped Ollama
  discovery and live chat enabled, no skipped tests:
  .tether/m4-go-regression-final.log.
- Focused extraction/API tests: .tether/m4-extractor-tests.log,
  .tether/m4-integration-tests.log and .tether/m4-focused-final.log.
- Compiled-executable curl acceptance: .tether/m4-curl-acceptance.log.
- `npm --prefix web run test:e2e`, TETHER_TEST_MANAGED_OLLAMA=1: production
  frontend build and all **24** browser/native tests, including every prior core,
  text/PDF/image, theme, deletion, background-chat, developer-mode and owned-process
  shutdown check: .tether/m4-browser-regression-final.log.
- `CGO_ENABLED=0 go vet ./...`: .tether/m4-vet.log.
- `go run ./scripts/build.go -out .tether/m4-build`: six linux/darwin/windows
  amd64/arm64 binaries built and target/CGO settings verified:
  .tether/m4-cross-build.log. No compiled CgoFiles were found:
  .tether/m4-cgo-dependencies.log. go.mod/go.sum are unchanged. Native execution
  remains Windows/amd64; other targets were compiled, not run.
- `git diff --check`: PASS. Desktop and narrow screenshots were inspected:
  .tether/m4-office-dark.png and .tether/m4-office-narrow.png.

An intermediate browser run passed 23/24. Its native process-tree fixture included
a pre-existing OneNote process through a reused Windows parent PID. The fixture
now requires descendants to be created at or after their alleged parent, retaining
renderer presence and shutdown assertions. No unrelated process was terminated;
application process ownership code is unchanged. The final complete run passed.

Scope: a standard-library Office extractor is added to the existing frozen registry
and two-worker/20-second lifecycle. The UI enables Office MIME types in its existing
picker/drop/poll/preview flow. No schema, storage path, SQL ownership, interface,
provider or runtime changes are introduced. Office data reaches models only as
bounded source-marked text, with no raw ZIP fallback or network link resolution.

ZIP limits are 4096 entries, 8 MiB directory metadata, 16 MiB expanded per entry
and 64 MiB total declared expansion/actual reads. No entries are written to disk.
XML limits are 128 levels and 500000 tokens per part; shared strings have an
8 MiB/100000-item cap. Unsupported encryption, ZIP64/split archives, compression,
paths or required parts fail visibly. Existing file/text/prompt limits remain active;
128 output bytes are reserved for an explicit truncation notice inside the file cap.

Office max_pages counts DOCX explicit/rendered page breaks, PPTX slides and XLSX
worksheets, default 50. DOCX physical pagination is unavailable without a layout
renderer, so no-break files remain bounded by text/archive limits. Body/table,
slide and worksheet text is supported at conventional OOXML part locations;
formatting, headers/footers/notes, embedded objects, OCR and formula execution are
absent. XLSX numeric/date values are cached raw text, not formatted display values.

Only M4 is newly marked complete. M5 aggregate quotas, audio/video and broader
hardening remain deferred; parser-specific bounds do not claim quota coverage.

### M5 Tests
| ID | Test | Pass criteria | Fail criteria |
|----|------|---------------|---------------|
| M5.1 | Quota | Further uploads rejected with clear error | Silent accept |
| M5.2 | Concurrent uploads | Limited parallelism; no deadlock | OOM or race |
| M5.3 | Full regression | All M1–M4 + core V1 tests still pass | Any prior test broken |

### M5 execution record — 2026-12-06

**Result: PASS (M5.1–M5.3), CGO_ENABLED=0.** The existing M4 baseline passed
before implementation (.tether/m5-baseline.log). M1–M4 storage/extraction and
ready-only inference were ready for aggregate admission limits. Existing workspace
changes were preserved. Trials used isolated homes; neither the installed binary
nor the user's conversation home was upgraded or used for destructive tests.

| ID | Evidence | Result |
|----|----------|--------|
| M5.1 | `TestM5ConversationGlobalQuotasAndReopen` verifies conversation and total limits (including empty files), rejection after reopening, and quota release through removal, deletion and clear. `TestM5StreamedQuotaAndFailedAdmissionLeaveNoCharge` verifies unknown/misreported lengths stop early without files/rows, known-size rejection and metadata-insert rollback leave room for retry. `TestM5LegacyPreparedBytesAreChargedAndCleanupOmitsContent` verifies larger existing prepared content is counted and cleanup projections omit payloads. `TestM5HTTPQuotaCodesAndRemovalRecovery` verifies typed HTTP 507 codes for both limits. Compiled-executable curl and the browser quota recovery test verify the real application rejects further uploads with actionable errors while preserving drafts/accepted files. | PASS |
| M5.2 | `TestM5ConcurrentQuotaAdmissionsAndWorkerBound` runs 18 simultaneous admissions across three chats against tight limits: exactly two fit, all remaining errors are typed quota failures, active upload reads peak at one, active extractors peak at two, and clear/close cancel and join workers with no late rows/files or deadlock. `TestM5ExtractionDeadlineIsVisibleAndReleasesWorkers` verifies repeated deadlines produce visible errors and leave no active work. Existing M2 cancellation/removal/join and M1 concurrent upload/deletion assertions also pass. | PASS |
| M5.3 | The complete CGO-free Go/live suite passes with no skips, covering all M1–M4 assertions and core config/discovery/runtime/history/tools/SSE/path/deletion cases. All 25 production-browser/native tests pass, including previous text/PDF/image/Office, chat/background responses, themes, developer mode and owned-process shutdown checks. go vet and six verified release builds also pass. | PASS |

Final gates (all PASS):

- `CGO_ENABLED=0 go test -count=1 -v ./...`, real running/stopped Ollama discovery
  and live chat enabled, no skipped tests: .tether/m5-go-regression-final.log.
- Focused quota/concurrency/deadline checks: .tether/m5-quota-tests.log,
  .tether/m5-focused-final.log and .tether/m5-lifecycle-final.log.
- Compiled-executable curl acceptance, including typed 507 quota failure:
  .tether/m5-curl-acceptance.log.
- `npm --prefix web run test:e2e`, TETHER_TEST_MANAGED_OLLAMA=1: production frontend
  build and all **25** browser/native tests: .tether/m5-browser-regression-final.log.
  The isolated quota UI test also passed its focused run:
  .tether/m5-browser-focused.log.
- `CGO_ENABLED=0 go vet ./...`: .tether/m5-vet.log.
- `go run ./scripts/build.go -out .tether/m5-build`: six linux/darwin/windows
  amd64/arm64 binaries built and target/CGO settings verified:
  .tether/m5-cross-build.log. No compiled CgoFiles were found:
  .tether/m5-cgo-dependencies.log. go.mod/go.sum are unchanged. Native execution
  is Windows/amd64; other targets were compiled, not run.
- `git diff --check`: PASS.

Implementation/accounting: New enables a 500 MiB conversation quota and 2 GiB
total quota per resolved home. Startup-only ConfigureLimits and YAML
attachments.max_conversation_bytes/max_total_bytes accept positive values up to
1 TiB; quotas cannot be disabled with zero. Existing content is preserved if a
lower limit leaves the home over quota. New upload writes are serialized with
usage admission, commit and rollback under the existing service gate, so concurrent
admissions cannot overbook the budget. Streams use the smallest file/image/quota
write cap and an in-memory overflow sentinel; rejected uploads leave no new charge.

Each charge is original bytes plus max(actual extracted JSON bytes, allowance).
Text allowance is 6*max_text_bytes + 128*(max_pages+2) + 4096 bytes, covering JSON
escaping and metadata. Image allowance is base64 capacity for the bounded 512 KiB
prepared JPEG/64 KiB thumbnail plus 4096. Empty/pending/ready/error records all
retain this charge until removal, preventing unbounded tiny-file metadata growth.
Larger existing prepared data is charged in full. Usage derives from persisted
metadata, without a quota cache or schema migration. This is logical admission
accounting, not measurement of SQLite allocated pages, backups, filesystem metadata
or available disk space. A home has one active owning application process;
simultaneous cross-process writers are unsupported.

conversation implements additive AttachmentUsage and ListAttachmentFiles repository
methods. SQL stays exclusively there; image-count admission and deletion/clear use
metadata-only projections instead of loading prepared payloads for a collection.
Storage paths, Store/Client/Provider signatures, immutable model IDs, schema 3 and
the generic inference protocol remain unchanged.

Exactly two workers remain configured. attachments.extraction_timeout defaults
to 20s and can tighten to 1ms; timeout/cancellation errors explain recovery and
are bounded. Part count, metadata and serialized output are bounded before
persistence, complementing existing text/image caps. Existing truncation notices,
per-file/page/prompt limits, source provenance and non-ready exclusion are covered
by the complete M1–M4 regression. No extractor dependency, external program,
provider switch, audio transcription or video extraction is introduced.

Only M5 is newly marked complete. All defined M1–M5 phases now have passing
execution records; optional audio/video and OCR remain outside the enabled feature.

**Continuous modularity / portability assertions**
- No package outside `attachment` and `config` computes storage paths.
- No absolute paths in the database.
- Frontend never calls extractors or model providers directly.
- `CGO_ENABLED=0 go test ./internal/attachment/...` passes.

---

# 5. Additional AGENTS Rules for this Feature

These rules sit **on top of** AGENTS_Tether.MD. Codex must obey both.

1. **Pure-Go extractors only for the default path.**  
   Any extractor that requires CGO or an external binary must be behind a feature flag and feature-detected at runtime. Default builds must not link them.

2. **Relative paths only.**  
   The string stored in the database must be relative to the resolved data directory. Absolute paths are a hard failure.

3. **Vision is opt-in per model.**  
   Never send an image content part unless `vision.Capable` returns true for the conversation’s model. Default is false.

4. **Extraction must honour context cancellation.**  
   Every extractor loop checks `ctx.Done()`.

5. **Hard limits are non-negotiable.**  
   Size, page count, and extracted-text byte limits must be enforced. Tests that omit limits are invalid.

6. **Status state machine is mandatory.**  
   Chat assembly ignores attachments that are not in `ready` state. No silent fallback to raw bytes.

7. **Demarcation of injected content.**  
   Extracted text must be wrapped with a clear `[Attachment: filename]` (or equivalent) marker so both the model and the user can see provenance.

8. **No new top-level concepts.**  
   Attachments are resources of a conversation. Do not create a parallel “document store” or global asset library in V1.

9. **Quota failures are explicit.**  
   Exceeding limits returns a typed error code; never truncate silently without a notice in the content.

10. **Test before expanding scope.**  
    Do not implement audio/video beyond stubs until M1–M4 tests are green.

11. **Migration required.**  
    New tables go through the existing versioned migration mechanism. No ad-hoc `CREATE TABLE` in handlers.

12. **Frontend is upload-only.**  
    No PDF.js extraction, no client-side Office parsing. All intelligence stays on the server.

Violation of any rule above is considered an incorrect implementation even if the feature appears to work on the developer machine.

---

**End of multi-modal specification.**  
Implement in the phase order defined above. Keep diffs small, tests green, and portability invariants intact.
