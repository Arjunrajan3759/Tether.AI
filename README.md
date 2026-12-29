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
  <a href="#get-started"><img src="docs/assets/badge-go.svg" alt="Go 1.22 or newer"></a>
  <a href="web/package.json"><img src="docs/assets/badge-svelte.svg" alt="Svelte 5"></a>
  <a href="#how-it-works"><img src="docs/assets/badge-local-first.svg" alt="Local-first: runs on your device"></a>
  <a href="#get-started"><img src="docs/assets/badge-platform.svg" alt="Platforms: Windows, Linux and macOS"></a>
  <a href="#get-started"><img src="docs/assets/badge-ollama.svg" alt="Provider: Ollama"></a>
</p>

Chat with models on your computer. Tether saves your conversations locally and lets you attach files or use slash commands.

| Dark mode | Light mode |
| --- | --- |
| [![Tether in dark mode](docs/assets/screenshot-dark.png)](docs/assets/screenshot-dark.png) | [![Tether in light mode](docs/assets/screenshot-light.png)](docs/assets/screenshot-light.png) |

## Get started

Install [Go 1.22+](https://go.dev/dl/), [Node.js 24](https://nodejs.org/) and [Ollama](https://ollama.com/download). Open a terminal in the project folder.

If you don't have a model yet, open Ollama and download one with `ollama pull llama3.2:1b`.

### Windows

Run the installer once in PowerShell. It uses [WebView2](https://developer.microsoft.com/en-us/microsoft-edge/webview2/) for the desktop window.

```powershell
.\scripts\install-windows.ps1
```

Open a new PowerShell window and run `Tether`. It starts Ollama for you.

### Linux and macOS

Keep Ollama running. If it's stopped, run `ollama serve` in another terminal.

```sh
npm --prefix web ci
npm --prefix web run build
CGO_ENABLED=0 go build -o tether ./cmd/tether
./tether
```

Open [Tether](http://127.0.0.1:8080), choose a model and send a message.

## How it works

```mermaid
flowchart TD
    UI["Svelte chat · Desktop or browser"] <-->|Messages and replies| API["Go server"]
    API <-->|OpenAI API| Model["Ollama or another compatible provider"]
    API <-->|Chat history| DB[(SQLite)]
    Files["Attachments and skills"] --> API
```

[Architecture](ARCH.MD) · [Tests](TESTS.MD) · [MIT license](LICENSE)
