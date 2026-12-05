# Tether.AI

Pure-Go backend and Svelte 5 + Vite frontend. The binding design is in
AGENTS_Tether.MD, SPECS.MD, and ARCH.MD.

```
npm --prefix web install
npm --prefix web run build
go build -o tether.exe ./cmd/tether
go test ./...
```

Set `CGO_ENABLED=0` before Go commands (`$env:CGO_ENABLED='0'` in PowerShell).
`make build` installs locked frontend dependencies, builds assets, and builds Go.
A committed `web/dist/index.html` placeholder permits Go-only builds from a fresh
checkout; release builds must build the frontend first.

Run `go run ./cmd/tether`, then visit `http://127.0.0.1:8080`.
On Windows, run `./tether.exe --desktop` (PowerShell: `.\tether.exe --desktop`)
to open Tether in its own native window with the backend started automatically.
`make desktop` or `go run ./cmd/tether --desktop` also works after building assets.
Closing the window stops Tether and saves completed/partial chat through the usual
store lifecycle. Without managed mode, Ollama stays an independent service and
must be running. With `--managed-ollama`, Tether starts its own daemon and closes
that daemon and its model workers with the app.
The desktop host uses the installed Microsoft Edge WebView2 Runtime through
[pure-Go bindings](https://github.com/jchv/go-webview2), so CGO remains disabled.
Other OSes retain server/browser mode; no Node runtime is needed to run the binary.

The Light/Dark button in the header switches the entire interface and remembers
your choice. The first launch follows the OS preference. Desktop renderer data
is stored under `data/webview2` in the same resolved TETHER_HOME. Keep the same
listen port between launches to retain the selected conversation/theme origin.
Existing browser and desktop profiles are separate; SQLite chat history is shared
when both use the same TETHER_HOME.

Sidebar chat titles use a short excerpt of your first message, with the model
listed underneath. Titles persist across restarts. Existing model-named chats
are updated automatically when the new binary opens their database; custom
titles and chat history are preserved. Empty conversations display New chat.

To keep the trial chats from this workspace in the desktop app:

```powershell
$env:TETHER_HOME = Join-Path $PWD '.tether\trial-home'
.\tether.exe --desktop
```

Stop any earlier Tether process listening on 8080 before launching another one,
or choose another loopback port with `--listen 127.0.0.1:8081`.

Install the Windows command once from this repository:

```powershell
.\scripts\install-windows.ps1 -DataHome (Join-Path $PWD '.tether\trial-home')
```

Then type `Tether` from any directory. The command opens the desktop UI, backend
and a private Ollama process automatically, using your existing installed models.
Close the window to exit the entire owned process tree. A Windows Job Object
also removes owned workers if the launcher crashes; normal window close first
cancels inference, saves partial history and closes the database. Any separately
started Ollama service stays untouched. No process names are killed globally.
Open a new terminal if its PATH predates command installation. Re-run the installer
after source updates while Tether is closed. Omit DataHome for the standard home,
or supply TETHER_HOME when launching to override the installed selection.
For development, run `npm --prefix web run dev` in one terminal and
`go run ./cmd/tether --dev` in another. Vite serves on port 5173 and proxies `/api`
to port 8080; the Go dev server proxies frontend requests to Vite.
Open the Go address to use the live frontend and its API on the same origin.
If `--listen` changes the backend port, set `TETHER_DEV_API` to that backend URL
in Vite's terminal. Optional YAML `dev_frontend` selects another Vite URL (default
`http://127.0.0.1:5173`); production ignores this setting.

Path precedence: explicit ResolvePaths override, `TETHER_HOME`, platform data
location (APPDATA on Windows, Application Support on macOS, XDG_DATA_HOME or
~/.local/share on Linux), executable directory fallback. Config, data, skills,
and logs derive from that home. `--config` overrides only the config filename.
Value precedence: explicit flags, TETHER_LISTEN/TETHER_DEV, YAML, defaults.
Unknown config keys are ignored. Missing config is written automatically.

For binary-adjacent portable storage, set `TETHER_HOME` to the directory containing
the executable. Relative overrides use the working directory. Relative platform
variables are ignored, and unavailable platform paths fall back to the executable
directory. Filesystem errors at the selected location are reported explicitly.
All data directories derive from this home; no separate `TETHER_DATA_DIR` or
`data_dir` setting exists. Missing config parents are created automatically;
existing invalid configuration is reported without overwriting it.

Phase 1 verification: `CGO_ENABLED=0 go test -count=1 -v ./internal/config/...`.
This includes platform branch tests and an actual binary startup isolation test.

Working scaffold features: health, bounded provider discovery (Ollama and custom
OpenAI-compatible endpoints, plus automatically registered LM Studio), skill
loading/bootstrap, and embedded frontend.
Conversation endpoints and SSE chat are now active. The Svelte shell supports
model selection, a persisted conversation sidebar, streamed replies, model
switching through new conversations, and stopped/partial replies. Phase 7 adds
slash interception and a visible tool-call/result surface. Script runners,
and markdown polish remain later work. Phase 8 adds live frontend updates,
automatic skill reloads, gated debug status and a developer mode indicator.
Phase 3 implements SQLite persistence/migrations through the Store interface;
startup creates `data/tether.db` under the resolved home and closes it on exit.
Model IDs are fixed at conversation creation. Transactional appends persist
ordered messages and partial flags, and history survives process restarts.
Built-in provider URLs can be changed or disabled (empty string) under
`providers.ollama`, `lmstudio`, `llamacpp`, `localai`, `textgen`, `koboldcpp`,
and `tabbyapi`. `textgen` names text-generation-webui's OpenAI API. Additional
OpenAI-compatible endpoints need only an entry under `providers.custom`.
Names must be unique; discovery returns partial results with per-provider status
within the configured timeout. See configs/config.example.yaml for all defaults.
Some defaults share ports: disable unused probes or use distinct URLs to avoid
duplicate listings. If a model server owns port 8080, change Tether's --listen
address and the Vite API proxy when developing. These probes do not identify
which software is listening, and protected endpoints report HTTP errors.
No skill runner executes code; future runners inherit process privileges and
must remain opt-in and disabled by default.

Phase 2's live acceptance tests are opt-in during ordinary regression runs. To
run every Phase 2 test on PowerShell with an installed, running Ollama service
that has at least one model:

```powershell
$env:CGO_ENABLED = '0'
$env:TETHER_TEST_OLLAMA_URL = 'http://127.0.0.1:11434'
$env:TETHER_TEST_OLLAMA_BIN = (Get-Command ollama).Source
go test -count=1 -v ./internal/discovery/... ./cmd/tether/... ./internal/server/...
```

The stopped-service test starts and terminates a separate Ollama daemon on a
temporary port with isolated home/model directories and Vulkan disabled. It
does not stop the user's service or download models. Skipping the live tests
does not satisfy Phase 2's acceptance gate. TESTS.MD records the executed checks.

Phase 3 verification: set `CGO_ENABLED=0`, then run
`go test -count=1 -v ./internal/conversation/...`. Tests include distinct writer
and reader processes, schema rollback/version checks, direct SQL attempts to
change the model, append rollback, and changing TETHER_HOME without touching the
original database. Close the application before copying its database to another
location.

Phase 4 verification: `CGO_ENABLED=0 go test -count=1 -v ./internal/runtime/... ./internal/server/... ./cmd/tether/...`.
Set the live-test environment variables above to include a real streamed Ollama
reply as well as the running/stopped discovery checks. The binary acceptance test
uses curl for creation, streaming, history and bootstrapped skills.

Phase 5 verification: `npm --prefix web run test:e2e`. This builds production
assets and tests a newly compiled embedded Go binary with a real browser and
SQLite. Go must be on PATH (or set GO to its executable). Windows uses installed
Edge by default; other systems use Playwright Chromium (`npx playwright install
chromium` from web). TETHER_BROWSER_CHANNEL can select another installed channel.
Only the test model provider is a fixture; the frontend/API/database are real.

Phase 6 verification: `CGO_ENABLED=0 go test -count=1 -v ./internal/skills/... ./internal/server/...`.
Enabled skill system fragments without a trigger are always-on, read once per
request and injected before history. Skills with a slash trigger apply their
instructions only when that command is invoked; the shipped /echo example does
not steer ordinary chat. To deactivate a skill set `enabled: false` in its skill.yaml
and restart in production; in developer mode the library reloads automatically.

If an older build repeatedly echoed your requests, update/restart Tether and use
New chat. That build incorrectly applied slash-skill prompts to ordinary turns;
the saved echoed assistant replies can still influence an old conversation.
Existing history is retained, and no changes to Ollama or your launch flags are
needed for this fix.

Phase 7 verification: `CGO_ENABLED=0 go test -count=1 ./...`, followed by
`npm --prefix web run test:e2e`. Exact `/trigger` commands select an enabled skill
before inference and send its arguments as user text; original commands remain
visible in history. `/echo hello` uses the shipped example's prompt instructions.

To offer a skill's YAML `tools` definitions, the model must explicitly report tool
support or have a namespaced config override:

```yaml
tool_support:
  "custom/model-id": true
  "ollama/model-to-disable:latest": false
```

An explicit false overrides reported support. Unknown support omits tools.
Definitions use the existing name/description/parameters YAML fields; names must
be 1-64 ASCII letters, digits, underscores or hyphens. Calls are streamed and
displayed with their arguments, then receive an explicit `runner_unavailable`
result. No scripts execute and no follow-up model loop is run. Both the requests
and results survive refresh/restart through additive SQLite migration 2; version
1 history is preserved. Partial calls remain visible but do not replay dangling
tool protocol fields. The browser test includes these paths and graceful fallback.

Phase 8 verification: `CGO_ENABLED=0 go test -count=1 ./...` and
`npm --prefix web run test:e2e`. `--dev` or `TETHER_DEV=1` enables Vite/HMR,
`GET /api/debug/status`, and a small Dev mode badge. Directory watches observe
skill edits, atomic saves, and added/removed skill folders with a short debounce;
requests receive complete registry snapshots. Watch/reload failures are logged
without stopping chat. Production uses embedded assets, loads skills once, and
returns 404 for debug routes. Both modes retain identical paths, chat formats,
and model-switch rules. Go code changes still require rebuilding/restarting.

Phase 9 release builds: `make build-all` builds the frontend and produces six
artifacts in `build/` for linux/darwin/windows and amd64/arm64. Individual targets
are `make build-linux`, `make build-darwin`, and `make build-windows`.
Without Make, first build the frontend, then run `go run ./scripts/build.go`.
The helper sets CGO_ENABLED=0 per target and verifies each artifact's build
settings. Native runtime validation is performed on Windows; cross-built Unix
and arm64 artifacts still need execution on their target machines.

`TestBinaryRelocationAndConfiguredProviders` builds and copies a standalone
binary plus its home tree into a path containing spaces, Unicode, percent and
fragment characters. It makes the original path unavailable, launches from
another working directory without Node/Go on PATH, and verifies embedded assets,
seven provider namespaces, streamed chat, relocated skills, preserved SQLite
history and an unchanged original bundle. The full test gate is in TESTS.MD.

The adapters target the providers' OpenAI surfaces documented by
[text-generation-webui](https://github.com/oobabooga/textgen/wiki/12-%E2%80%90-OpenAI-API/68b1b958f6e4ee33b0bc5a469298504ab2d200aa),
[KoboldCPP](https://github.com/LostRuins/koboldcpp.net/blob/main/src/content/docs/docs/api/endpoints.mdoc),
and [TabbyAPI](https://theroyallab.github.io/tabbyAPI/).
