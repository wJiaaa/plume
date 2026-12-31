<div align="center">

<img src="resources/icon.png" width="84" alt="Plume" />

# Plume

A native GPU-rendered AI coding and chat desktop app built with Go and [MyGo](https://github.com/egoist/mygo).

English | [简体中文](README_zh-CN.md)

[Website](https://plume.07230805.xyz/en/) · [Download](https://plume.07230805.xyz/en/download/) · [Quick Start](#quick-start) · [Plugin Docs](docs/plugins/v2.md) · [Architecture](ARCHITECTURE.md) · [Contributing](CONTRIBUTING.md)

</div>

<!-- Screenshot placeholder: place release screenshots under docs/assets/ (do not add extra files to resources/) and link them here.
<p align="center">
  <img src="docs/assets/plume-main.png" width="900" alt="Plume workspace" />
</p>
-->

Plume runs as a single native binary on macOS, Windows, and Linux, without Electron or an embedded browser for the main interface. It brings multi-step coding agents, a built-in workspace (terminal, files, Git Diff, document previews), multi-agent collaboration, and an isolated plugin architecture into one desktop client.

## Features

### Native desktop interface

Plume renders its UI directly on the GPU with Go and MyGo. Light and dark themes switch smoothly using Oklab color interpolation, paired with built-in skins, five reading typography presets, configurable code block styles, and an English and Simplified Chinese interface.

Replies render natively with streaming Markdown, offline vector math formulas, Mermaid diagrams, syntax-highlighted code blocks, and interactive UI blocks. The input composer supports rich Markdown editing, inline attachments, and follow-up suggestions.

### Coding agent and workspace guardrails

The built-in agent reads, searches, and edits project files, runs shell commands, writes plans, asks structured questions, and recalls long-term memory across loops of up to 200 steps. While a turn is running, you can steer it at step boundaries, compact long context windows manually or automatically, edit or fork earlier messages, and revert file changes by turn.

Workspace execution is guarded by a three-tier approval flow, symlink escape checks, protected path rules, and Git/Worktree RCE isolation. On macOS, shell commands run in a Seatbelt sandbox that blocks writes outside the workspace and hides your keys and credentials, such as SSH private keys, cloud logins, and package-manager tokens; reading other files and using the network stay allowed. Commands that need those credentials, like `git push` over SSH, ask to run outside the sandbox. On Linux, bubblewrap provides the same protection when it is installed and the system permits it; otherwise Plume asks before running commands. Windows has no system-level sandbox: commands run with your own permissions, behind the approval flow, which also asks before running scripts from your project, and Job Objects clean up the whole process tree.

### Multi-panel workbench and multi-window layout

Work across two sessions side by side in split view, or pop individual sessions and right-hand panels out into separate OS windows.

The right workbench hosts multiple tabs per session:
- A native terminal, project script runner, and local port discovery
- A virtualized project file tree and code search
- A Git Diff viewer with inline and block review comments, image diffs, and worktree controls
- A plan review panel synced with inline comments
- Read-only previews for code, images, video, SQLite databases, and Office documents (`.docx`, `.xlsx`, `.xlsb`, `.xls`, `.ods`, `.pptx`)

### Multi-agent collaboration and built-in extensions

Plume ships with 10 hot-toggleable built-in extensions that you can enable or disable without restarting:
- Collaboration: subagents, side chat, and linked/peer sessions
- Git and engineering: Git worktree isolation
- Operations and utilities: a built-in browser with agent automation and Chrome cookie sync, Intelligent UI inside replies (scored quizzes, flashcards, animated figures, clickable diagrams, animated weather, design proposals you can switch between), AI image generation, session status cards, and token/cost usage analytics with a 53-week heatmap (additional extensions such as Partners, Pull Requests, Code Review `/review`, Media Gallery, Scheduled Tasks, and SSH Console are available from the Marketplace)

### Plugins, Skills, and MCP

Open **Marketplace** to browse the official plugin registry or add your own HTTPS or GitHub (`owner/repo`) sources. The marketplace manages three types of extensions: Skills, MCP connectors (supporting `.mcp.json`, environment variables, and OAuth), and v2 plugins, alongside Hooks and LSP support.

External plugins run as isolated native binary child processes (`runtime: "native-bin"`) over a four-channel JSON-RPC v2 stdio protocol using the pure standard-library Go SDK (`github.com/wJiaaa/plume/pkg`, Go `1.22.0+`, zero cgo), and can optionally ship isolated HTML WebView pages (`ui/`) alongside native light slots.

Official marketplace packages are verified with Ed25519 signatures and staged into immutable directories before launch.

## Download and Install

Prebuilt packages for macOS, Windows, and Linux are available from the [download page](https://plume.07230805.xyz/en/download/) and [GitHub Releases](https://github.com/wJiaaa/plume/releases/latest):

| OS | Architecture / Distribution | Format |
| --- | --- | --- |
| macOS 13.0+ | Apple Silicon (`arm64`) / Intel (`amd64`) | `.dmg` |
| Windows | 64-bit x64 (`amd64`) / ARM64 (`arm64`) | `.exe` installer |
| Linux | Debian / Ubuntu (`x86_64`, `arm64`) | `.deb` |
| Linux | Fedora / RHEL / openSUSE (`x86_64`, `aarch64`) | `.rpm` |
| Linux | Other distributions (`x86_64`, `arm64`) | `.tar.gz` |

- **macOS installation**: open the `.dmg` and drag `Plume.app` into `Applications`.
- **In-app updates**: once installed, Plume checks and applies Ed25519-signed delta updates from the top-right update pill or **Settings › About**, with pause/resume support and bilingual release notes.

## Quick Start

1. **Configure a model provider**: open **Settings › Models** and add an endpoint using the Anthropic Messages, OpenAI Responses, or OpenAI Chat Completions API (including compatible relays or self-hosted endpoints). API keys are stored encrypted on disk. External plugins can also add managed providers or external CLI agent engines.
2. **Open a workspace**: pick a project folder from the sidebar, or start a standalone chat. Toggle right-hand panels for terminal, files, previews, or Git Diff as needed.
3. **Explore extensions**: open **Marketplace** from the left rail to toggle built-in extensions or install Skills, MCP servers, and community plugins.

Local data (SQLite session database, preferences, encrypted credentials, logs, and installed plugins) is stored in `~/.plume-mygo`. Set `PLUME_MYGO_HOME` to override the location.

The key that decrypts your credentials (`vault.key`) sits in the same folder as the encrypted file (`credentials.json`), and both are readable only by your own user account. This protects you if `credentials.json` alone leaks; it does not protect against other programs running as you, or against someone who gets a copy of the whole folder. Leave `vault.key` out of shared backups.

## Build from Source

### Prerequisites

- Go `1.27.4` (matching `go.mod`)
- Python 3 (used by build and localization scripts)
- On Linux desktop builds, standard graphics and audio headers (`libgl1-mesa-dev`, `libwayland-dev`, `libxkbcommon-dev`, `libx11-dev`, `libxcursor-dev`, `libxrandr-dev`, `libxi-dev`, `libasound2-dev`, `pkg-config`)

### Common commands

The [Makefile](Makefile) sets `GOWORK=off` automatically to keep the root module and `pkg/` isolated:

```bash
# Run Plume locally in development mode
make dev

# Build a native desktop bundle for the current platform
make build

# Build the plugin developer CLI (build/plume-plugin)
make build-plugin-cli

# Fast daily check (formatting, static/AST gates, mygo vet, i18n, changed-package tests)
make check-fast

# Full verification gate (all static checks, both modules' headless tests, cross-compile check)
make check
```

Run `make help` to see all available targets.

## Documentation

- [ARCHITECTURE.md](ARCHITECTURE.md): layered modular architecture, package layout, and dependency rules
- [CONTRIBUTING.md](CONTRIBUTING.md): coding standards, commit conventions, and PR checklist
- [AGENTS.md](AGENTS.md): engineering rules and verification workflow for contributors and coding agents
- [docs/plugins/v2.md](docs/plugins/v2.md): Plugin v2 protocol, trust model, capabilities, and UI slots
- [docs/features/plugins-and-market.md](docs/features/plugins-and-market.md): Marketplace registry format, controlled launch, and OTA updates

## Contributing

Issues and pull requests are welcome. Before opening a PR, read [CONTRIBUTING.md](CONTRIBUTING.md) and run `make check` to verify static architecture rules and headless tests.

## License

The root `LICENSE` file has not been added yet and will be finalized prior to open-source release.
