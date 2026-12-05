<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" alt="Tether logo" width="260">
  </picture>
</p>

<p align="center"><b>A local AI chat application</b></p>

<!-- Shields.io flat-square badges; versions are sourced from go.mod and web/package.json. -->
<p align="center">
  <a href="LICENSE"><img src="docs/assets/badge-license.svg" alt="License: MIT"></a>
  <a href="#requirements"><img src="docs/assets/badge-go.svg" alt="Go 1.22 or newer"></a>
  <a href="web/package.json"><img src="docs/assets/badge-svelte.svg" alt="Svelte 5"></a>
  <a href="#data-backups-and-portability"><img src="docs/assets/badge-local-first.svg" alt="Local-first: runs on your device"></a>
  <a href="#platform-support"><img src="docs/assets/badge-platform.svg" alt="Platforms: Windows, Linux and macOS"></a>
  <a href="#providers-and-models"><img src="docs/assets/badge-ollama.svg" alt="Provider: Ollama"></a>
</p>

<p align="center">
  <a href="#using-the-application">Features</a> &middot;
  <a href="#windows-install-and-launch">Windows setup</a> &middot;
  <a href="#linux-and-macos-build-and-launch">Linux/macOS setup</a> &middot;
  <a href="#developer-mode">Development</a> &middot;
  <a href="#documentation-reference">Documentation</a> &middot;
  <a href="#license">License</a>
</p>

<!-- TODO: add docs/assets/screenshot-light.png (main chat in light mode) -->
<!-- TODO: add docs/assets/screenshot-dark.png (main chat in dark mode) -->
<!-- TODO: add docs/assets/screenshot-tools.png (slash command and tool-call result) -->
<!-- TODO: add docs/assets/screenshot-models.png (provider and model selection) -->

---

# Tether.AI

A local AI chat application with a Go backend, a Svelte 5 interface, persistent SQLite history, and filesystem-based skills. Tether connects to OpenAI-compatible providers; model inference runs in the provider.

On **Windows**, the installed `Tether` command opens a desktop window, backend, and private Ollama engine. On **Linux and macOS**, run the backend and access the interface in a browser.

## Contents

- [Platform support](#platform-support)
- [Requirements](#requirements)
- [Windows: install and launch](#windows-install-and-launch)
- [Linux and macOS: build and launch](#linux-and-macos-build-and-launch)
- [Using the application](#using-the-application)
- [Shutdown and process ownership](#shutdown-and-process-ownership)
- [Configuration](#configuration)
- [Data, backups, and portability](#data-backups-and-portability)
- [Providers and models](#providers-and-models)
- [Skills and tools](#skills-and-tools)
- [Developer mode](#developer-mode)
- [Builds and cross-compilation](#builds-and-cross-compilation)
- [Tests and verification](#tests-and-verification)
- [HTTP API](#http-api)
- [Troubleshooting](#troubleshooting)
- [Repository structure](#repository-structure)
- [Documentation reference](#documentation-reference)
- [Updating and uninstalling](#updating-and-uninstalling)
- [License](#license)

## Platform support

| Platform | Interface | Launch method | Managed Ollama lifecycle |
|---|---|---|---|
| Windows | Native WebView2 window, or browser | Installed `Tether` command; executable flags for other modes | Available in desktop mode |
| Linux | Browser connected to Go backend | Compiled executable; optional command on PATH | Run provider separately |
| macOS | Browser connected to Go backend | Compiled executable; optional command on PATH | Run provider separately |

Release builds cover **linux/darwin/windows × amd64/arm64**. Desktop and runtime acceptance have been exercised on **Windows/amd64**. Other targets have been cross-compiled and inspected; native execution on those targets still needs verification. Native Linux/macOS desktop windows and installers are not implemented.

Production binaries embed the frontend. Running a built binary does not require Go, Node.js, npm, or a Vite server. A model provider is still required, plus the Microsoft Edge WebView2 Runtime for the Windows desktop interface.

## Requirements

### Running a built application

- A binary matching your OS and architecture.
- Windows desktop: Microsoft Edge WebView2 Runtime.
- Managed mode: Ollama installed on PATH, with at least one installed model. You do not need to start its service separately.
- External-provider mode: a running OpenAI-compatible model server, or external Ollama service, at a configured endpoint.
- Browser mode: a browser and the backend running locally.

Tether does not download model weights or install model providers automatically.

### Building or installing from source

- Go **1.22+**, available as `go`.
- Node.js/npm compatible with the locked frontend: **20.19+ in the 20.x series, 22.12+ in the 22.x series, or 24+**.
- Git to obtain/manage the repository.
- `CGO_ENABLED=0` for Go builds and tests.
- Optional: Make for the supplied targets.

The Windows installer also checks `Program Files\Go\bin\go.exe` if `go` is absent from PATH. These build tools are needed for setup from source, not for running the installed executable.

## Windows: install and launch

Run setup commands from the repository root in **PowerShell**.

### Install once

For the standard Windows data location:

```powershell
.\scripts\install-windows.ps1
```

To retain this workspace's existing trial chats and settings instead:

```powershell
.\scripts\install-windows.ps1 -DataHome (Join-Path $PWD '.tether\trial-home')
```

`-DataHome` must point to an existing directory. It selects that directory directly; it does not copy the history elsewhere.

The installer builds the frontend and Go executable with CGO disabled, then installs:

| Item | Default location |
|---|---|
| Executable | `%LOCALAPPDATA%\Programs\Tether\Tether.exe` |
| PATH command | `%USERPROFILE%\.local\bin\Tether.cmd` |

The command directory is added to user PATH if needed. Installer parameters are `-DataHome`, `-InstallDir`, `-CommandDir`, and `-SkipFrontend`. The last option reuses already-built assets and is intended for development.

### Launch from any directory

```powershell
Tether
```

Open a new PowerShell window if necessary, then verify command discovery with `Get-Command Tether`.

The installed command starts the desktop UI, backend, and private Ollama daemon using your installed models. A caller-supplied `TETHER_HOME` overrides the installer's optional home selection.

### Choose a launch mode

| Purpose | Command |
|---|---|
| Installed desktop with private Ollama | `Tether` |
| Installed desktop using an existing provider | `Tether --managed-ollama=false` |
| Installed binary in browser/server mode | `Tether --desktop=false --managed-ollama=false` |
| Different backend port | `Tether --listen 127.0.0.1:8081` |

For browser/server mode, start the provider separately and open **http://127.0.0.1:8080**, or your chosen address.

### Build and run directly

```powershell
$env:CGO_ENABLED = '0'
npm --prefix web ci
npm --prefix web run build
go build -o tether.exe ./cmd/tether
.\tether.exe --desktop --managed-ollama
```

**A normal source build defaults to server mode.** The installer enables desktop/managed defaults only for its installed build. To request browser mode explicitly regardless of build defaults:

```powershell
.\tether.exe --desktop=false --managed-ollama=false
```

## Linux and macOS: build and launch

These platforms currently use the browser interface. Start your model provider separately with at least one available model. If Ollama is not already running, `ollama serve` can be run in another terminal; do not start a second service on an occupied port.

### Build on the target machine

From the repository root:

```sh
export CGO_ENABLED=0
npm --prefix web ci
npm --prefix web run build
go build -o tether ./cmd/tether
./tether
```

Open **http://127.0.0.1:8080**. For another port:

```sh
./tether --listen 127.0.0.1:8081
```

Open **http://127.0.0.1:8081** instead. Press **Ctrl+C** in the backend terminal to stop Tether. Closing a browser tab does not stop a server-mode backend or external provider.

### Use a cross-built artifact

The repository's build helper generates these files; this guide does not assume a published binary download exists.

| Target | Artifact |
|---|---|
| Linux x86-64 / ARM64 | `build/tether-linux-amd64` / `build/tether-linux-arm64` |
| macOS Intel / Apple Silicon | `build/tether-darwin-amd64` / `build/tether-darwin-arm64` |
| Windows x86-64 / ARM64 | `build/tether-windows-amd64.exe` / `build/tether-windows-arm64.exe` |

For example, after copying a matching artifact to Linux:

```sh
chmod +x ./tether-linux-amd64
./tether-linux-amd64
```

Use the matching `tether-darwin-*` artifact in the same way on macOS. Cross-built Windows artifacts also use normal server defaults; add desktop/managed flags when needed.

### Optional: install a command on PATH

After building `./tether` on Linux or macOS:

```sh
mkdir -p "$HOME/.local/bin"
install -m 755 ./tether "$HOME/.local/bin/Tether"
export PATH="$HOME/.local/bin:$PATH"
Tether
```

Persist the PATH export in your shell startup configuration for future terminals. This command starts **server mode**; open the UI in a browser. It does not enable native desktop or managed Ollama support on these platforms.

## Using the application

1. Launch Tether and confirm your provider shows **Ready**.
2. Select a model; selection creates a conversation.
3. Type a message and press **Enter** or **Send**. Use **Shift+Enter** for a newline.
4. Use **Stop response** to cancel generation. Interrupted replies are retained as partial history when persistence succeeds.
5. Open saved chats from the sidebar or choose **New chat** for a fresh view. A responding chat keeps running when you switch away; its sidebar row shows **Responding?**.

Features and behavior:

- Switching models always creates a new conversation; old chats retain their model.
- Sidebar titles use a short excerpt of the first message, with the model underneath. Empty chats show **New chat**. Legacy default/model-named titles are repaired; custom titles are preserved.
- The **Light/Dark** button remembers your choice. Initial appearance follows OS preference. Both themes use onyx black, white and neutral grays with no green accents. The supplied Tether SVG lockup adapts to each theme.
- Each application launch starts with an empty fresh chat view. SQLite history remains in the sidebar until explicitly deleted; it is not reopened automatically. Browser and desktop preferences are separate, but the same `TETHER_HOME` shares their conversation database.
- Keep a stable backend port to retain renderer preferences tied to that origin.
- Assistant replies render sanitized Markdown with headings, lists, tables and highlighted fenced code. Code panels show their language and a **Copy** action; **Copy response** copies the original full reply for essays or other text. Copy feedback reports success or failure. User messages remain plain text.
- Scrollbars and the keyboard-accessible model menu follow the selected theme.
- Use the delete button next to a chat to remove it, or **Clear all chats** to remove the entire library. A confirmation dialog explains permanent deletion. Active matching responses stop before their database history is removed; frontend drafts/caches are discarded too. New conversations do not reuse deleted history as inference context. Backups and model weights are separate from Tether chat records.

## Shutdown and process ownership

| Mode | Stop action | What stops |
|---|---|---|
| Windows desktop + managed Ollama | Close application window | Tether backend/worker/supervisor, owned WebView2 processes, private Ollama daemon and model workers |
| Windows desktop + external provider | Close application window | Tether and its owned renderers; external providers remain running |
| Browser/server mode | Ctrl+C in backend terminal | Tether backend; external providers remain running |

Normal desktop close cancels inference, drains HTTP, closes the skill watcher/database, and removes remaining owned processes. Windows containment also cleans up owned descendants if the supervisor crashes. Forced termination cannot promise the same graceful persistence as normal window close.

**Tether does not kill independently started Ollama services or other applications' renderers by process name.** Managed mode uses a private session endpoint and does not rewrite the provider URL in `config.yaml`.

The installed-command acceptance trial verified that all 14 processes in its launch tree exited and its backend port closed. See [TESTS.MD](TESTS.MD) for evidence and scope.

## Configuration

First launch creates a missing `config.yaml` with defaults. Unknown YAML keys are ignored; malformed configuration is reported without overwriting it. Start with [configs/config.example.yaml](configs/config.example.yaml).

### Flags and environment

| Setting | Purpose |
|---|---|
| `--listen <host:port>` | Override listen address; default `127.0.0.1:8080` |
| `--config <file>` | Select config file only; does not change data home |
| `--desktop` / `--desktop=false` | Enable/disable Windows desktop host |
| `--managed-ollama` / `--managed-ollama=false` | Enable/disable private Ollama; requires desktop mode |
| `--dev` / `--dev=false` | Enable/disable live frontend, skill watching, debug status |
| `TETHER_HOME` | Application home for config, data, skills, logs |
| `TETHER_LISTEN` | Listen-address environment override |
| `TETHER_DEV` | Developer-mode override; accepts `1`/`0` and Go boolean values |
| `TETHER_DEV_API` | Vite-only API proxy target when using another backend port |

For `listen` and `dev`, precedence is **explicit flags > environment > YAML > defaults**. Desktop/managed mode are CLI settings, not YAML keys. An explicit `TETHER_HOME` overrides the installed command's optional home selection.

YAML `dev_frontend` optionally changes the Vite origin in developer mode; empty uses `http://127.0.0.1:5173`. Production ignores it.

### Ollama-only example

```yaml
listen: 127.0.0.1:8080
dev: false
discovery_timeout: 1500ms
providers:
  ollama: http://127.0.0.1:11434
  lmstudio: ""
  llamacpp: ""
  localai: ""
  textgen: ""
  koboldcpp: ""
  tabbyapi: ""
  custom: []
skills:
  runners_enabled: false
```

Managed mode substitutes its private Ollama endpoint in memory for that session.

## Data, backups, and portability

### Default home locations

| OS | Application home |
|---|---|
| Windows | `%APPDATA%\tether` |
| macOS | `~/Library/Application Support/tether` |
| Linux | `$XDG_DATA_HOME/tether` when XDG_DATA_HOME is absolute; otherwise `~/.local/share/tether` |

Resolution uses an explicit internal resolver override, then `TETHER_HOME`, then the platform location, with the executable directory as fallback when the platform location is unavailable. Relative explicit overrides use the working directory. Prefer an **absolute** `TETHER_HOME` for launches from different directories.

```text
<TETHER_HOME>/
├── config.yaml
├── data/
│   ├── tether.db             # Conversations, messages, schema version
│   └── webview2/             # Windows renderer preferences/cache
├── skills/
│   └── <skill-name>/skill.yaml
└── logs/
    └── ollama.log            # Managed Ollama service output
```

There is no independent `data_dir` key or `TETHER_DATA_DIR`. `--config` changes only the config file. Ollama weights follow **Ollama's own cache policy**, separate from this conversation-data tree unless configured otherwise in Ollama.

### Explicit portable home

From a chosen portable data directory, in PowerShell:

```powershell
$env:TETHER_HOME = (Get-Location).Path
Tether
```

On Linux/macOS:

```sh
export TETHER_HOME="$(pwd)"
/path/to/tether
```

For binary-adjacent storage, point `TETHER_HOME` to the binary's directory explicitly; it is not the normal default when a valid platform location exists.

### Back up or relocate

1. Close Tether completely before copying its database.
2. Copy the application home, including config, `data/tether.db`, and skills.
3. Use a binary matching the destination OS/architecture.
4. Set `TETHER_HOME` to the copied home; adjust provider URLs if needed.
5. Install/make models available separately; copying Tether's home does not copy Ollama's model cache.

Renderer profile/cache files are platform-specific; conversation history and skill YAML are the portable data. Changing `TETHER_HOME` selects another database and can make chats appear absent until their original home is selected.

## Providers and models

| Config key under `providers` | Provider | Default base URL |
|---|---|---|
| `ollama` | Ollama | `http://127.0.0.1:11434` |
| `lmstudio` | LM Studio | `http://127.0.0.1:1234` |
| `llamacpp` | llama.cpp | `http://127.0.0.1:8080` |
| `localai` | LocalAI | `http://127.0.0.1:8080` |
| `textgen` | text-generation-webui, OpenAI mode | `http://127.0.0.1:5000` |
| `koboldcpp` | KoboldCPP | `http://127.0.0.1:5001` |
| `tabbyapi` | TabbyAPI | `http://127.0.0.1:5000` |

Set a URL to `""` to disable its probe. Defaults share ports, including Tether's 8080. Disable unused providers or configure distinct endpoints; probes do not identify server software. Failed providers report status without suppressing other results.

Add an OpenAI-compatible endpoint through config:

```yaml
providers:
  custom:
    - name: my-local-server
      url: http://127.0.0.1:9000/v1
```

Names must be unique, start with an ASCII letter/digit, and contain only ASCII letters, digits, underscores, or hyphens. Enabled built-ins reserve their names. Base URLs can include `/v1` and a path prefix. Credential-bearing URLs, queries, fragments, and redirects are rejected.

Models use IDs such as `ollama/LiquidAI/lfm2.5-1.2b-instruct:latest`. Inference uses one OpenAI-compatible client. API-key configuration and non-OpenAI inference fallbacks are not implemented.

## Skills and tools

Skills live in `<TETHER_HOME>/skills/<folder>/skill.yaml`. An example is bootstrapped only when the library directory is empty.

```yaml
name: concise-assistant
description: Prefer concise responses.
version: 0.1.0
system: Keep answers concise unless the user asks for detail.
runner: none
enabled: true
```

- **No trigger:** enabled system instructions apply to every request.
- **With a trigger:** instructions apply only when that exact slash command is invoked.
- **Disabled:** omitted from prompt injection and command matching.
- **Malformed:** skipped with a warning instead of preventing startup.

The shipped example uses `/echo`, such as `/echo hello`; its instructions do not steer ordinary chat. Restart after production skill edits; developer mode reloads them automatically.

Tools are offered only with reported model support or an explicit config override:

```yaml
tool_support:
  "my-local-server/model-id": true
  "ollama/model-to-disable:latest": false
```

False overrides reported support; unknown support omits tools. Calls/arguments/results are displayed and persisted, but **script execution is not implemented**. Calls receive `runner_unavailable`. There is no arbitrary code runner or automatic follow-up agent loop. `runners_enabled` is reserved; setting it does not add an implementation.

See [SPECS.MD](SPECS.MD) for skill fields and [ARCH.MD](ARCH.MD) for request flow.

## Developer mode

Install frontend dependencies first. From the repository root, use two terminals:

```sh
# Terminal 1: Vite
npm --prefix web run dev
```

```sh
# Terminal 2: Go backend (Linux/macOS)
export CGO_ENABLED=0
go run ./cmd/tether --dev
```

In PowerShell, use `$env:CGO_ENABLED = '0'` instead of `export`, then run the same Go command. Windows can also use `go run ./cmd/tether --dev --desktop --managed-ollama` for a native development window.

For browser development, open **http://127.0.0.1:8080**. Vite listens on 5173; Go proxies frontend/HMR traffic to it, and Vite proxies `/api` to Go.

Developer mode enables live Svelte updates, atomic skill reloads, a **Dev mode** badge, and `GET /api/debug/status`. Chat/provider/path rules remain the same as production. Go code changes still require rebuilding/restarting.

For another backend port, set `TETHER_DEV_API` in Vite's terminal:

```powershell
$env:TETHER_DEV_API = 'http://127.0.0.1:8081'
npm --prefix web run dev
```

```sh
TETHER_DEV_API=http://127.0.0.1:8081 npm --prefix web run dev
```

Start Go with `--listen 127.0.0.1:8081` too. Use YAML `dev_frontend` if the Vite origin itself changes.

## Builds and cross-compilation

**Build the frontend before Go** to embed current assets. The tracked `web/dist/index.html` placeholder supports Go-only scaffold builds; it is not a production frontend build.

| Make target | Action |
|---|---|
| `make frontend` | Install locked npm dependencies and build assets |
| `make build` | Build frontend and `tether.exe`, CGO disabled |
| `make run` | Start source backend in server mode |
| `make desktop` | Start Windows desktop; assets must already be built |
| `make dev` | Start Go developer mode; run Vite separately |
| `make test` | Go tests |
| `make build-all` | Frontend plus all six OS/architecture artifacts |
| `make build-linux` / `make build-darwin` / `make build-windows` | Frontend plus both architectures for the chosen OS |

`make build` names its output `tether.exe` on every host. The explicit Linux/macOS instructions above produce `tether`.

Without Make, build the frontend, then run:

```sh
go run ./scripts/build.go
```

To choose targets/output directory:

```sh
go run ./scripts/build.go -out build linux/amd64 darwin/arm64 windows/amd64
```

The helper sets CGO disabled for each build and checks artifact settings. It does not execute cross-built artifacts or install the Windows command automatically.

## Tests and verification

[TESTS.MD](TESTS.MD) records acceptance gates, execution evidence, and limits. The latest full UI gate recorded **16 passing tests**, including the opt-in real managed Ollama check.

### Go regression

PowerShell:

```powershell
$env:CGO_ENABLED = '0'
go test -count=1 ./...
go vet ./...
```

Linux/macOS:

```sh
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=0 go vet ./...
```

### Browser and native desktop checks

```sh
npm --prefix web run test:e2e
```

This builds assets and runs Playwright against real Go binaries/SQLite. Most model responses use HTTP fixtures. Windows uses installed Edge by default; other systems use Playwright Chromium (`npx playwright install chromium` from `web/`). Go must be on PATH, or `GO` must identify its executable. `TETHER_BROWSER_CHANNEL` selects another installed browser channel.

Native WebView2 tests are Windows-only. Managed Ollama verification requires its opt-in variable and installed models. A skipped gate is not evidence that the feature passed.

### Include real Ollama acceptance

With an installed, running shared Ollama service and at least one model, on Windows:

```powershell
$env:CGO_ENABLED = '0'
$env:TETHER_TEST_OLLAMA_URL = 'http://127.0.0.1:11434'
$env:TETHER_TEST_OLLAMA_BIN = (Get-Command ollama).Source
$env:TETHER_TEST_MANAGED_OLLAMA = '1'
go test -count=1 -v ./...
npm --prefix web run test:e2e
```

Linux/macOS Go live gates:

```sh
export CGO_ENABLED=0
export TETHER_TEST_OLLAMA_URL=http://127.0.0.1:11434
export TETHER_TEST_OLLAMA_BIN="$(command -v ollama)"
go test -count=1 -v ./...
```

The stopped-service check creates a separate isolated daemon; it does not stop the shared service or download models. The Windows managed gate verifies private daemon/model-worker cleanup while shared Ollama stays available.

## Text, PDF, Office and image attachments (M5)

The backend can stage conversation-owned attachments through multipart upload.
Set `attachments.max_file_bytes` in YAML to change the 80 MiB per-file default.
The API requires 127.0.0.1 and exactly one multipart field named `file`, with a
matching Content-Type. Upload/list use `/api/conversations/{id}/attachments`;
metadata/delete use `/api/attachments/{id}`.

Use the paperclip button or drop text/PDF/Office/image files on the message box. Chips show
processing status, removal controls and extracted-text previews. Send becomes
available when processing finishes. Ready text/PDF content is included with source
markers in that conversation's model requests; model switching does not move files.

Extraction defaults to 50 PDF pages and 128 KiB text per file, with visible
truncation notices. YAML `attachments.max_pages`, `max_text_bytes` and
`max_prompt_bytes` configure the page, file-text and combined prompt budgets.
Unsupported/encrypted/scanned PDFs show extraction errors; OCR is not available.
Audio/video remain unsupported. Delete chat/Clear
all include attachment cleanup and cancel active extraction.

Schema version 3 preserves existing conversation history. Test the new binary in
a separate TETHER_HOME before sharing a home with an older installed executable,
which cannot open a newer schema. M2–M5 add no further schema version.

Attachments default to a 500 MiB conversation quota and 2 GiB total quota across
the data home. Configure `attachments.max_conversation_bytes` and `max_total_bytes`
to positive byte limits (up to 1 TiB). Charges include originals plus reserved room
for prepared content and metadata, so even tiny or failed files count. Larger
existing prepared content is charged in full. Remove attachments, delete a chat
or clear chats to free quota. Lowering limits preserves existing data and blocks
new uploads until room is available. Quota errors keep your draft and accepted files.

Quotas measure logical attachment charges, not free disk space or SQLite allocated
pages, backups and other files. Use one running application per data home.
`attachments.extraction_timeout` defaults to 20s and can be tightened to 1ms;
timed-out files show an error with retry guidance. Upload writes remain serialized,
and at most two files extract concurrently. No external extractor is required.

DOCX, PPTX and XLSX extract text on the server without Office or external programs.
DOCX includes body/table text; PPTX follows slide order; XLSX includes shared/inline
strings and cached cell values with sheet/cell labels. Formulas are not evaluated,
and numeric/date formatting, headers/footers, notes, OCR and document layout are
not rendered. Legacy .doc/.ppt/.xls and encrypted/ZIP64 packages are unsupported.
External links and embedded objects are never opened.

The existing `attachments.max_pages` limit counts explicit/rendered Word page
breaks, slides or worksheets (default 50). Word physical pagination cannot be
inferred without a renderer; text and archive bounds still apply without breaks.
`max_text_bytes` includes explicit truncation notices. ZIP/XML parsing has fixed
entry, decompression and nesting limits; corrupt/unsupported files show an error.
Only conventional OOXML package locations are supported. Office text previews,
history persistence, removal and conversation isolation use the same attachment UI.

PNG, JPEG, GIF (first frame) and non-animated WebP show thumbnails and prepared
image previews. Vision-capable models receive normalized JPEG image parts;
text-only models show a warning and receive an omission notice. Unknown models
default to text-only. Optional YAML `vision_support` maps namespaced model IDs to
explicit true/false overrides; switching models starts a new chat, so attach the
images there.

Images default to 8 MiB encoded input and 16 MiPixels, with an 8192-pixel side
ceiling. `attachments.max_image_bytes` and `max_image_pixels` can tighten those
defaults. A conversation admits at most eight images. Prepared images are bounded
to 1536 pixels on the longest edge and 512 KiB; thumbnails to 256 pixels and 64 KiB.
Alpha composites onto white; metadata is stripped, with no EXIF orientation
correction or OCR. Prepared images persist with attachment metadata in schema 3;
deleting attachments/chats also removes their originals and prepared content.

## HTTP API

Available at the backend's local address in desktop and browser modes:

| Method | Route | Purpose |
|---|---|---|
| GET | `/api/health` | Liveness and developer-mode state |
| GET | `/api/models` | Namespaced models and provider status |
| GET | `/api/conversations` | List chats |
| POST | `/api/conversations` | Create chat for `model_id` |
| GET | `/api/conversations/{id}` | Metadata and history |
| DELETE | `/api/conversations/{id}` | Permanently remove one chat and its messages |
| DELETE | `/api/conversations` | Permanently clear all chats and messages |
| POST | `/api/chat/stream` | SSE chat stream |
| GET | `/api/skills` | Loaded skills |
| POST | `/api/conversations/{id}/attachments` | Upload one file (multipart, loopback only) |
| GET | `/api/conversations/{id}/attachments` | List files, extraction status and text |
| GET | `/api/attachments/{id}` | Attachment metadata and extracted text |
| DELETE | `/api/attachments/{id}` | Cancel extraction and remove the file |
| GET | `/api/debug/status` | Dev only; production returns 404 |

SSE events include `token`, `tool_call`, `tool_result`, `error`, and `done`. JSON API errors use an `{error: {code, message}}` object; streaming errors use the SSE error payload. See [SPECS.MD](SPECS.MD) for complete contracts.

```sh
curl http://127.0.0.1:8080/api/health
```

PowerShell can use `Invoke-RestMethod http://127.0.0.1:8080/api/health`. Tether binds to loopback by default and has no multi-user authentication; the deployment model is a single-user local application.

## Troubleshooting

| Symptom | Check or action |
|---|---|
| `Tether` not recognised | Open a new terminal; run `Get-Command Tether`; check command directory on PATH |
| Go/npm missing during setup | Check build tools are available to the setup terminal |
| No models / unavailable provider | Install a model; check URLs/status; external mode requires a running provider |
| Managed Ollama startup fails | Check `ollama` on PATH and `<TETHER_HOME>/logs/ollama.log` |
| Desktop cannot initialise | Verify WebView2 Runtime; use browser mode to isolate desktop-runtime issues |
| Address already in use | Close the other instance or choose `--listen 127.0.0.1:8081`; update browser/development proxy |
| Duplicate models / unused provider errors | Disable unused probes with `""`; default ports overlap |
| `frontend_unavailable` in development | Start Vite and check `dev_frontend`/proxy ports |
| Chats appear missing | Check TETHER_HOME and installed DataHome; --config is not a data-home override |
| Old behavior after source edits | Rebuild frontend/Go, reinstall using the same DataHome, restart |
| Older chat keeps echoing requests | Use current build and New chat; old echoed replies remain in that history |
| Theme resets after changing port | Renderer preferences use origin-specific storage; retain a stable origin |
| Opening the app shows an empty chat | This is intentional; reopen saved history from the sidebar |
| Copy fails | The app uses a clipboard fallback; verify clipboard access and retry while the window is active |
| Model stays loaded in external-provider mode | External provider is independent; use managed desktop mode to own its lifetime |
| Tool execution unavailable | Current version displays requests/results but has no runner |

## Repository structure

```text
Tether.AI/
├── cmd/tether/                  # Flags, startup, server/window lifecycle
├── internal/
│   ├── config/                  # YAML loading and portable paths
│   ├── conversation/            # SQLite, migrations, titles, persistence
│   ├── desktop/                 # WebView2, supervision, owned Ollama
│   ├── devmode/                 # fsnotify skill watcher
│   ├── discovery/               # Provider registry, models, capabilities
│   ├── runtime/                 # Shared OpenAI-compatible streaming client
│   ├── server/                  # Chi routes, SSE, skills, static serving
│   ├── skills/                  # YAML loader, snapshots, slash matching
│   └── types/                   # Shared data-only tool-call contracts
├── web/
│   ├── src/                     # Svelte UI, themes, API/SSE client
│   ├── public/                  # Public static assets
│   ├── e2e/                     # Browser, desktop, developer-mode tests
│   ├── dist/                    # Generated assets embedded by Go
│   ├── embed.go                 # Embedded frontend filesystem
│   ├── package.json             # Commands and dependencies
│   ├── package-lock.json        # Locked dependency graph
│   ├── playwright.config.js     # Browser test configuration
│   └── vite.config.js           # Svelte/Vite and API proxy
├── skills/
│   ├── example-echo/skill.yaml   # Example slash skill
│   └── examples.go              # Bootstrap assets
├── configs/config.example.yaml  # Configuration example
├── scripts/
│   ├── build.go                 # Pure-Go cross-build helper
│   └── install-windows.ps1       # Executable and PATH command setup
├── build/                       # Generated artifacts (Git-ignored)
├── .tether/                     # Trial data/test evidence (Git-ignored)
├── go.mod / go.sum              # Go module and checksums
├── Makefile                     # Build/run/test/dev targets
├── AGENTS_Tether.MD             # Binding engineering rules
├── SPECS.MD                     # Product, formats, API contracts
├── ARCH.MD                      # Architecture and lifecycle contracts
├── Phases.MD                    # Implementation plan/status
├── TESTS.MD                     # Acceptance gates and evidence
├── README.md                    # User/developer entry guide
└── LICENSE                      # MIT license
```

Go tests also live beside packages as `*_test.go`. Generated artifacts and local trial data are separate from application source and the default data home.

## Documentation reference

| Document | Read it for |
|---|---|
| [README.md](README.md) | Setup, usage, launch modes, troubleshooting, navigation |
| [SPECS.MD](SPECS.MD) | Features, supported behavior, config/skills/API formats, scope |
| [ARCH.MD](ARCH.MD) | Interfaces, boundaries, data flow, persistence, lifecycle |
| [AGENTS_Tether.MD](AGENTS_Tether.MD) | Mandatory portability, CGO, modularity, cancellation rules |
| [Phases.MD](Phases.MD) | Implementation order and phase completion |
| [TESTS.MD](TESTS.MD) | Required checks, execution records, verification limits |
| [configs/config.example.yaml](configs/config.example.yaml) | Supported YAML surface and endpoint examples |
| [web/README.md](web/README.md) | Frontend template reference; root README covers the complete app |
| [LICENSE](LICENSE) | License terms |

Engineering source-of-truth order: **AGENTS_Tether.MD → SPECS.MD → ARCH.MD → Phases.MD → TESTS.MD**. This guide does not replace those contracts.

## Updating and uninstalling

### Update

Close Tether before replacing its executable or copying its database. After updating source, rerun the Windows installer with the same `-DataHome` choice if you used one. Without that argument, the regenerated command uses the standard home unless the caller sets `TETHER_HOME`.

Manual builds must rebuild frontend assets before Go. Retain the application home and use an executable for the correct platform/architecture.

### Uninstall the Windows command

With Tether closed, remove its installed executable directory and generated `Tether.cmd`. Remove a PATH entry only if it was added solely for Tether; `.local\bin` may contain other tools.

Application data and Ollama models are separate from the executable. Retain or back up the home to keep chats. If DataHome is inside this repository, such as `.tether/trial-home`, preserve it before deleting or moving the checkout.

## License

Distributed under the [MIT License](LICENSE).

<p align="center">
  <a href="LICENSE">MIT License</a><br>
  Made for people who want control of their own AI.
</p>
