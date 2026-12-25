# anim-runner

[日本語](README.md) | English

`anim-runner` is a lightweight Go CLI wrapper that renders GIF animations and status bars in the footer of your terminal while development commands run and complete.  
It preserves stdout/stderr streaming and child exit codes transparently, making everyday command execution more visual and enjoyable.

![anim-runner demo in Windows Terminal (Sixel)](docs/assets/demo.gif)

## Key Features

- **Transparent Execution**: Uses PTY (Unix) / ConPTY (Windows) to preserve live output and exit codes. Automatically falls back to Passthrough Mode for non-TTY pipes, redirects, CI environments, and common interactive tools (`vim`, `ssh`, `less`, etc.).
- **Bundled & Custom GIFs**: Embeds four original default GIFs (`running`, `long_running`, `success`, `failure`) directly in the binary. Swap them with your own GIFs via config file or CLI flags.
- **Multi-Renderer Backend**: Supports TrueColor half-block (`halfblock`), Sixel (`sixel`), and Kitty Graphics Protocol (`kitty`). With the default `auto` mode, `anim-runner` detects capabilities via environment variables and a dynamic DA1 terminal query—including image-enabled IDE integrated terminals and Windows Terminal over WSL2/SSH. To skip the startup probe round-trip on high-latency SSH connections or shell hooks, set `renderer` explicitly in `config.toml`.
- **Transparent Shell Hooks**: Generates shell wrapper functions for `bash`, `zsh`, and `PowerShell` so commands like `go test` and `docker build` automatically run with animations.
- **Log Keyword Triggers**: Matches plain text or regular expressions against live command output (after ANSI escape stripping) to dynamically switch the animation and status label.
- **Opt-in Terminal Notifications**: Sends terminal notifications via BEL, OSC 9, or OSC 99 on completion, long-running threshold, or log rule matches (disabled by default).

## Supported Environments

| Environment | Mode | Notes |
| :--- | :--- | :--- |
| Linux / WSL2 (Ubuntu, etc.) | Managed Mode (full) | TrueColor terminal recommended (Sixel works on Windows Terminal v1.22+, etc.) |
| macOS | Managed Mode (full) | Kitty / WezTerm / iTerm2 / Ghostty, etc. |
| Windows (native) | Managed Mode (ConPTY) | Windows 10 1809+ / Windows Terminal recommended (safely falls back to Passthrough when ConPTY/VT is unavailable) |

### High-Resolution Sixel Rendering in IDE Integrated Terminals

xterm.js-based integrated terminals (VS Code, Cursor, Antigravity, Windsurf, etc.) disable inline image support by default, so `anim-runner` falls back to TrueColor half-block (`halfblock`). To enable crisp Sixel rendering, add the following setting to your IDE's `settings.json`:

```json
{
  "terminal.integrated.enableImages": true
}
```

After enabling the setting and restarting the integrated terminal, the default `renderer = "auto"` automatically detects Sixel support via a DA1 query and switches to `sixel`.

If you want to skip the startup DA1 round-trip (for example, over high-latency Remote SSH or via shell hooks), you can pin the renderer in `~/.config/anim-runner/config.toml` (or override per invocation with `--renderer sixel`):

```toml
[default]
renderer = "sixel"
```

Note: Do not force `renderer = "sixel"` unless `"terminal.integrated.enableImages": true` is enabled in your IDE, or the image will not render properly (pinning `sixel` under `[default]` also bypasses auto-fallback in non-Sixel terminals and multiplexers). With `renderer = "auto"`, `anim-runner` safely falls back to `halfblock` inside terminal multiplexers (e.g., `tmux`, `screen`, `zellij`) and unsupported terminals to avoid terminal corruption.

## Installation

### Homebrew (macOS / Linux)

```bash
brew install --cask 138nono/tap/anim-runner
```

Note: Available once the Homebrew Tap repository (`138nono/homebrew-tap`) is published. On macOS, if Gatekeeper warns about an unsigned binary, allow it in System Settings (Privacy & Security) or run `xattr -dr com.apple.quarantine "$(brew --prefix)/Caskroom/anim-runner"`.

### Scoop (Windows)

```powershell
scoop bucket add 138nono https://github.com/138nono/scoop-bucket
scoop install 138nono/anim-runner
```

Note: Available once the Scoop bucket repository (`138nono/scoop-bucket`) is published.

### `go install`

```bash
go install github.com/138nono/anim-runner/cmd/anim-runner@latest
```

Requires Go `1.27.5` or later. Make sure `$(go env GOPATH)/bin` (or `$(go env GOBIN)` if set) is on your `PATH`.

### Prebuilt Binaries from GitHub Releases

Download the archive for your OS and architecture (`linux` / `darwin` / `windows`, `amd64` / `arm64`) from the [Releases page](https://github.com/138nono/anim-runner/releases) and place `anim-runner` on your `PATH`.

## Usage

### 1. One-Shot Execution

```bash
# Wrap any command
anim-runner -- go test -v ./...

# Specify custom GIF, footer height, and long-running threshold
anim-runner --height 8 --long-running-after 3s --running-gif ./my.gif -- make test

# Explicitly select Sixel or Kitty rendering
anim-runner --renderer sixel -- go test -v ./...

# Enable opt-in terminal notifications on completion and long-running threshold
# (Protocol flag: --notify-protocol auto|bell|osc9|osc99|off)
anim-runner --notify --notify-min-duration 10s --notify-on-long-running -- go test ./...

# Load a specific configuration file
# (Per-state GIF flags: --running-gif / --long-running-gif / --success-gif / --failure-gif)
anim-runner --config ~/.config/anim-runner/config.toml -- go test ./...

# Disable animation (passthrough) or print version
anim-runner --no-anim -- ls -la
anim-runner --version
```

### 2. Animation Preview (`preview`)

Preview the bundled default GIFs or your own custom GIFs directly in your terminal.

```bash
# Preview all 4 states (running / long_running / success / failure) in sequence
anim-runner preview

# Preview a specific state, renderer, custom GIF, or config.toml profile
anim-runner preview --renderer sixel
anim-runner preview --state long_running --duration 3s
anim-runner preview --gif ./my.gif --height 8
anim-runner preview --config ~/.config/anim-runner/config.toml
```

Note: When `--config` is omitted, `preview` uses the bundled default GIFs without auto-loading `config.toml`.

### 3. Transparent Shell Hooks (Daily Use)

With `anim-runner` on your `PATH`, add one line to your shell configuration file:

```bash
# ~/.bashrc
eval "$(anim-runner init bash)"

# ~/.zshrc
eval "$(anim-runner init zsh)"
```

```powershell
# PowerShell ($PROFILE) — supports both `pwsh` and Windows PowerShell 5.1
# Note: On Windows PowerShell 5.1 with non-ASCII paths, set
# `[Console]::OutputEncoding = [Text.Encoding]::UTF8` beforehand.
anim-runner init powershell | Out-String | Invoke-Expression
```

To test a locally built binary, pass its absolute path with `--bin` (you can also pin the config file with `--config`):

```bash
eval "$(./bin/anim-runner init bash --bin "$PWD/bin/anim-runner")"
```

Note: By default, hooks wrap `go` (`build` / `test` / `vet`) and `docker` (`build`). After adding a new command name under `[[commands]]` in `config.toml`, reload your shell hook (`eval "$(anim-runner init ...)"`).  
Note: Managed Mode forwards interactive prompts (such as `y/N` confirmations and password prompts) safely to the child PTY. For full-screen TUI apps or interactive shells (`vim`, `less`, `docker exec -it`, etc.), register them in `passthrough_commands` / `passthrough = true`, or bypass per command with `ANIM_RUNNER_DISABLE=1 <command>` (or `--no-anim` for one-shot runs).

### 4. Configuration (`config.toml`), Log Triggers & Opt-in Notifications

Following the XDG Base Directory Specification, `anim-runner` loads `~/.config/anim-runner/config.toml` (or `$XDG_CONFIG_HOME/anim-runner/config.toml` when set). No config file is required to get started; defaults and bundled GIFs work out of the box.

- **Per-command overrides (`[[commands]]`)**: Customize renderer, GIFs, height, long-running threshold, notifications, and passthrough per command/subcommand. Common value-taking global flags before subcommands (e.g., `git -C /path status`, `docker --context prod build`) are recognized automatically, and custom CLIs can define additional flags via `[global_value_flags]` / `global_value_flags`.
- **Log keyword triggers (`[[log_rules]]` / `[[commands.log_rules]]`)**: Dynamically switch the animation and status label as soon as a substring or regex matches command output (after ANSI color stripping).
- **Opt-in terminal notifications**: Configure `notify = true`, `notify_protocol = "auto"|"bell"|"osc9"|"osc99"|"off"`, `notify_min_duration_ms`, `notify_on_long_running = true`, and per-rule `notify = true` (all OFF by default; `auto` safely falls back to `bell` on unknown or unsupported terminals such as Windows Terminal, tmux, or VS Code integrated terminals, and notifications are never emitted in Passthrough Mode).

See [`docs/config.example.toml`](docs/config.example.toml) for a full template.

### 5. Environment & Config Diagnostics (`doctor`)

Inspect your current terminal environment (TTY status, terminal size, cell pixel dimensions, key environment variables), the auto-detected renderer (`sixel` / `kitty` / `halfblock`) and notification protocol, and the resolved `config.toml` path and validity. When `anim-runner` falls back to `halfblock`, `doctor` explains why and shows hints for enabling high-resolution Sixel / Kitty rendering.

```bash
# Diagnose the current terminal environment and default config.toml
anim-runner doctor

# Validate a specific config file or skip active DA1 terminal probing
anim-runner doctor --config ~/.config/anim-runner/config.toml
anim-runner doctor --no-probe
```

Tip: Including the output of `anim-runner doctor` in bug reports makes troubleshooting much faster.

## Development & Contributing

Basic build and test commands from source:

```bash
make build      # Build bin/anim-runner
make test       # Run unit tests
make test-race  # Run tests with the race detector
make check      # Run gofmt / go vet / test / golangci-lint
```

For contributing rules, tooling requirements, repository layout, CI, and release steps, see:

- [Contributing Guide (`CONTRIBUTING.md`)](CONTRIBUTING.md)
- [Security Policy (`SECURITY.md`)](SECURITY.md)
- [Development Guide (`docs/development.md`)](docs/development.md) (Japanese)
- [Architecture Specification (`docs/architecture/specification.md`)](docs/architecture/specification.md) (Japanese)

## License

This repository separates the license of the source code from the bundled default GIF assets:

- **Source code**: [MIT License](LICENSE)
- **Bundled GIF assets & demo GIF (`assets/*.gif`, `docs/assets/demo.gif`)**: [CC BY-NC-ND 4.0](assets/LICENSE) (Attribution-NonCommercial-NoDerivatives)
  - The default GIFs (and `docs/assets/demo.gif`, which showcases them) are original assets created with AI generation tools based on the author's own pet, and are **not** covered by the root MIT License.
  - Building and running `anim-runner` to display them, as well as non-commercial, unmodified redistribution with attribution under CC BY-NC-ND 4.0, is permitted. **Commercial use (NC), distribution of derivative works (ND), and redistribution without attribution (BY) are prohibited**. Separately, because the GIFs are modeled after the author's pet, we kindly ask (as a non-binding courtesy, imposing no legal restriction beyond CC BY-NC-ND 4.0) that you refrain from extracting and redistributing them as standalone files.
  - If you wish to fork or redistribute commercially under a pure MIT License, replace the four GIF files under `assets/` with your own identically named GIFs (or remove them and update `assets/embed.go`) and delete `docs/assets/demo.gif` and `assets/LICENSE` before building.

Third-party Go module licenses are listed in [`THIRD_PARTY_NOTICES`](THIRD_PARTY_NOTICES).
