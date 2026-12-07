<p align="center">
  <img src="doc/logo.png" width="108" alt="Loom">
</p>

<h1 align="center">Loom</h1>

<p align="center">
  <strong>A local, single-user AI gateway — one base URL on your machine for text, decisions, and media MCP tools,<br>paired with a native macOS app and CLI.</strong>
</p>

<p align="center">
  <a href="https://github.com/Zynoo71/loom/releases/latest"><img src="https://img.shields.io/github/v/release/Zynoo71/loom?style=flat-square&color=111113&label=release" alt="Release"></a>
  <img src="https://img.shields.io/badge/macOS-26%2B%20(Apple%20Silicon)-111113?style=flat-square" alt="macOS 26+">
  <img src="https://img.shields.io/badge/Go-1.27-111113?style=flat-square" alt="Go 1.27">
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Zynoo71/loom?style=flat-square&color=111113" alt="MIT License"></a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="doc/screenshots/usage-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="doc/screenshots/usage-light.png">
    <img src="doc/screenshots/usage-dark.png" width="880" alt="Loom Usage and Plan Quotas">
  </picture>
</p>

---

Loom routes every request on your machine by `provider/model` through one local endpoint (`http://127.0.0.1:8488`), records usage and cost for every call, and puts live quotas, spend, and provider health in your menu bar and desktop widget.

## Highlights

| Area | What Loom does |
| --- | --- |
| **Text routing** | Native passthrough for OpenAI `/v1/chat/completions`, OpenAI `/v1/responses`, and Anthropic `/v1/messages`; bidirectional `chat ↔ responses` translation (including passive fallback), `chat → messages` for Anthropic, multi-key failover, and ordered fallback aliases with cooldowns. |
| **Media via MCP** | Streamable HTTP MCP endpoint at `/mcp` (`generate_image`, `generate_video`, `get_video_task`) for coding agents — saves generated files to disk across Dreamina (`dreamina` / `jimeng-novel`), Volcengine Ark, OpenAI & relays, xAI, OpenRouter, and SiliconFlow. |
| **Decision models** | Native passthrough and translation for TypeSafe `/v1/systemone` (TypeSafe Jev, Cloudflare Clef, Gemini Decision, OpenRouter, Ollama) and OpenAI `/v1/decisions` (`gpt-6-luna`). |
| **Native macOS app** | SwiftUI app built for macOS 26 Liquid Glass: menu bar panel, three-size desktop widget, live logo activity glow, Usage / Calls / Health / Providers / Aliases / Agents / Connect / Settings, and in-app updates. |
| **Coding agents** | Detects Claude Code, Codex, [pi](https://github.com/earendil-works/pi), Oh My Pi (`omp`), and Grok — switches models or lists Loom models for `/model`, backs up existing settings, and restores official configs cleanly. |
| **Quotas & pricing** | Tracks 5-hour / weekly / monthly plan windows (Claude Code, Codex, Grok, Antigravity, Kimi Code, GLM Coding Plan), account balances (DeepSeek, OpenRouter, Kimi, Dreamina), and prices every call via upstream cost, overrides, or [models.dev](https://models.dev). |
| **Single-binary CLI** | Pure Go (`CGO_ENABLED=0`) `loom` binary runs the gateway and talks to a running instance over its local admin API, with `--json` and shell completions. |

### Built-in Providers & Plans

- **Official APIs**: DeepSeek, Kimi (Moonshot), Qwen, OpenAI, Anthropic, Gemini, xAI, Zhipu GLM, MiniMax, Volcengine Ark, Mistral, Azure, TypeSafe, Cloudflare Workers AI (with China & Global endpoints where applicable)
- **Coding & Media Plans**: Kimi Code, GLM Coding Plan, Qwen Coding Plan, Ark Coding Plan & Agent Plan, MiniMax Token Plan
- **Relays & Local**: OpenRouter, SiliconFlow, Groq, Ollama, Dreamina CLI (`dreamina` / `jimeng-novel`), plus any custom OpenAI- or Anthropic-compatible relay

### Design Principles

- **No silent degradation** — untranslatable or silently-ignored fields fail fast with `400`, naming the exact field and why.
- **The gateway never executes tools** — function tools are forwarded/translated as data; built-in tools only pass through to upstreams that support them natively.
- **Loopback by default** — listens on `127.0.0.1:8488`; authentication activates once `LOOM_API_KEY` is set, and Loom refuses to bind a non-loopback address without one.

## Screenshots

<table>
  <tr>
    <td align="center" width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="doc/screenshots/calls-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="doc/screenshots/calls-light.png">
        <img src="doc/screenshots/calls-dark.png" alt="Live Calls">
      </picture>
      <br><sub><b>Live Calls</b> — latency, TTFB, cache hit rate, and per-call cost</sub>
    </td>
    <td align="center" width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="doc/screenshots/providers-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="doc/screenshots/providers-light.png">
        <img src="doc/screenshots/providers-dark.png" alt="Providers">
      </picture>
      <br><sub><b>Providers</b> — multi-key rotation, protocols, balances, and plans</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="doc/screenshots/agents-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="doc/screenshots/agents-light.png">
        <img src="doc/screenshots/agents-dark.png" alt="Coding Agents">
      </picture>
      <br><sub><b>Coding Agents</b> — switch Claude Code, Codex, pi, Oh My Pi, and Grok</sub>
    </td>
    <td align="center" width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="doc/screenshots/panel-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="doc/screenshots/panel-light.png">
        <img src="doc/screenshots/panel-dark.png" width="210" alt="Menu Bar Panel">
      </picture>
      <br><sub><b>Menu Bar Panel</b> — live quotas, balances, and today's spend at a glance</sub>
    </td>
  </tr>
</table>

---

## Install

### macOS App (Recommended)

Requires **macOS 26+** on **Apple Silicon**.

**One-line install** (downloads the latest GitHub Release, verifies SHA-256, installs `Loom.app` + `loom` CLI, and avoids Gatekeeper quarantine):

```sh
curl -fsSL https://raw.githubusercontent.com/Zynoo71/loom/main/scripts/install.sh | sh
```

**Or via DMG installer**:

1. Download `Loom-<version>.dmg` from [GitHub Releases](https://github.com/Zynoo71/loom/releases/latest), open it, and drag **Loom** into **Applications**.
2. Loom is ad-hoc signed (not notarized), so macOS prompts once on first launch: open **System Settings → Privacy & Security → Open Anyway**, or run once:
   ```sh
   xattr -dr com.apple.quarantine /Applications/Loom.app
   ```
3. Optional CLI symlink:
   ```sh
   mkdir -p ~/.local/bin
   ln -sf /Applications/Loom.app/Contents/Helpers/loom ~/.local/bin/loom
   ```

**Automatic updates**: once installed in `/Applications`, Loom checks GitHub Releases automatically and updates in place from **Settings → Updates** (SHA-256 verified, no repeat Gatekeeper prompt).

> Loom runs in the menu bar (hide it in **Settings**, then run `loom open` anytime to bring back the window). Enable **Open at Login** in Settings or run `loom autostart on`.

### Build from Source

Requires **Go 1.27+** (and **macOS 26 + Xcode 26+** for the app).

```sh
# macOS: build & install Loom.app to /Applications and loom to ~/.local/bin
make install

# Linux / headless: pure Go static binary (gateway + CLI) at bin/loom
make build
./bin/loom serve
```

---

## Quick Start

Add your providers and keys on the **Providers** page (or via `loom provider add`). Loom listens on `http://127.0.0.1:8488`.

### OpenAI SDK

```python
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8488/v1", api_key="loom")

response = client.chat.completions.create(
    model="deepseek/deepseek-flash",
    messages=[{"role": "user", "content": "hi"}],
)
```

### Anthropic SDK

Point `base_url` at `http://127.0.0.1:8488` (without `/v1`) for providers with an Anthropic endpoint (Anthropic, DeepSeek, Kimi, MiniMax, Qwen, Ark, GLM Coding Plan, OpenRouter, Azure).

### TypeSafe Decision SDK

```python
from typesafe_sdk import Noul, TypeSafeClient

client = TypeSafeClient(
    base_url="http://127.0.0.1:8488",
    api_key="loom",
    model="typesafe/jev-latest",
)
result = client.system_one(
    "I was charged twice.",
    {"billing": Noul(instructions="Is this about billing?")},
)
print(result.nouls["billing"].noul)
```

### Media MCP Tools (Claude Code & Codex)

```sh
# Claude Code
claude mcp add --transport http loom http://127.0.0.1:8488/mcp
```

```toml
# ~/.codex/config.toml
[mcp_servers.loom]
url = "http://127.0.0.1:8488/mcp"
tool_timeout_sec = 300
```

### Coding Agents & Plan Quotas

- **Agents page**: switch Claude Code or Codex to any Loom model (with automatic backup and one-click restore to **Direct**), or list Loom models inside pi, Oh My Pi, and Grok for `/model`.
- **Quotas**: Codex (`codex app-server`), Grok (`grok agent stdio`), and Antigravity (`agy -p /usage`) are read through their own CLIs. For Claude Code, forward its statusline JSON to `POST /limits/claude-code` (see [`doc/api.md`](doc/api.md#post-limitsclaude-code)).

### Command Line

```sh
loom status                                   # base URL, today's spend, active calls, warnings
loom health                                   # 24h success rate, TTFB, throughput per provider
loom limits                                   # official plan windows, coding plans, account balances
loom usage 7d --hours --cache                 # tokens, cost, hourly heatmap, prompt cache hits
loom calls -f                                 # stream live calls; loom calls <id> --req|--resp
loom provider add deepseek key=sk-…           # inspect upstream models, then add
loom alias set smart deepseek/deepseek-flash openrouter/gpt-5
loom agents                                   # inspect & switch coding agents
loom test --all                               # probe configured providers
loom connect deepseek/deepseek-flash          # endpoints & client snippets (loom env / run / ask)
loom doctor                                   # check gateway, config, keys, permissions, db, agents
loom api-key new                              # enable gateway authentication
```

Run `loom help` for all subcommands. `--json`, `--addr <host:port>`, and `--no-color` (or `NO_COLOR`) work globally; `loom completion zsh|bash|fish` generates shell completions.

---

## Configuration

When opened from Finder or at login, Loom reads `~/.config/loom/providers.json` and the `.env` next to it (templates: [`providers.example.json`](providers.example.json), [`.env.example`](.env.example)). Both files can be edited from the app or by hand and reload automatically.

| Variable | Default | Purpose |
| --- | --- | --- |
| `LOOM_ADDR` | `127.0.0.1:8488` | Gateway listen address (`host:port`) |
| `LOOM_PROVIDERS` | `~/.config/loom/providers.json` | Path to `providers.json` (`.env` sits alongside it) |
| `LOOM_DB` | `~/.local/share/loom/loom.db` | SQLite database for calls and usage |
| `LOOM_MEDIA_DIR` | `~/.local/share/loom/media` | Default directory for MCP-generated images & videos |
| `LOOM_DEBUG` | unset | Set to `1` for debug logs |

---

## Development

```sh
cp providers.example.json providers.json   # local upstreams (gitignored)
cp .env.example .env                       # local keys (gitignored)

make test       # gofmt, go vet, staticcheck, go test, swift build & swift test
make build      # bin/loom (pure Go gateway + CLI)
make package    # bin/Loom.app (macOS app + bundled gateway)
make dmg        # bin/Loom-<version>.dmg
make release    # package zip + dmg + SHA256SUMS.txt + latest.json (and publish with PUBLISH=1)
make dev        # isolated dev instance on 127.0.0.1:8489 with a throwaway database
```

## API Reference

- [`doc/api.md`](doc/api.md) — Complete HTTP API contract (Chinese), covering text, decisions, MCP media tools, and local admin endpoints; its endpoint table is verified against the router in tests.

## Credits

- [models.dev](https://models.dev) — model list pricing catalog and reasoning-effort metadata.
- [Magpie](https://github.com/yetone/magpie) — inspired parts of Loom's design and feature implementations.
- [LobeHub Icons](https://github.com/lobehub/lobe-icons) — provider and model logos (MIT; see [`internal/logos/LICENSE`](internal/logos/LICENSE)); all trademarks belong to their respective owners.
- [Geist](https://vercel.com/font) — UI and monospace fonts bundled in the macOS app (SIL OFL 1.1).

## License

[MIT](LICENSE) © 2026 Zynoo
