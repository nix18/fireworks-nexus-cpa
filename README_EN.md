# fireworks-nexus-cpa

[简体中文](README.md) | English

A native Fireworks Nexus provider plugin for CLIProxyAPI (CPA) and CPA Manager Plus (CPAMP).

Exposes Fireworks Nexus subscriptions under a single provider (`fireworks-nexus`), with multi-key account pooling, dynamic model discovery, native three-protocol forwarding, and subscription quota reporting.

## Features

- **Single provider, three native APIs**: Forwards OpenAI Chat Completions (`/inference/v1/chat/completions`), Anthropic Messages (`/inference/v1/messages`), and OpenAI Responses (`/inference/v1/responses`) natively. Both `auto` and direct model selection work across Nexus subscription tiers.
- **Dynamic model discovery**: Polls `/v1/serverless/models` with pagination (standard models, `-flex` / `-fast` / `-ultrafast` / `-us` routers, `-latest` aliases, `auto`, and optional `:priority` suffix). Automatically excludes `spot` / `flex-spot` entries and retains the last good snapshot on refresh failure.
- **Native quota reporting**: Implements CPA's `QuotaProvider`. Resolves account/user identity via `/verifyApiKey` and reports plan tier (Pro / Team / Ultra / Enterprise) plus 5-hour rolling and monthly usage windows when returned by `/nexusPlanUsage`.
- **Multi-key pool & two-way reconciliation**: `api-keys` is the single source of truth, supporting `${ENV_VAR}` expansion, automatic credential creation/cleanup, auto-restore if a credential file is deleted while configured, and panel-side disable persistence.
- **Built-in settings page**: Adds a **Fireworks Nexus** page to the CPA / CPAMP sidebar with keyless installation, a live model picker for the whitelist, theme sync, and Chinese/English UI.

## Requirements

- CLIProxyAPI `v8.0.52+`
- Go `1.26.10+` with CGO and a C compiler (when building from source)
- A Fireworks Nexus API key (`fw_...`)

> Create a long-lived API key in [nexus.fireworks.ai](https://nexus.fireworks.ai) Settings. Keys minted by `nexus login` expire after 7 days by default and are not suitable for long-running proxy hosting.

## Install

### From CPA Plugin Store (Recommended)

This plugin is available in the official [CLIProxyAPI-Plugins-Store](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store):

1. In the CPA panel, open **Plugins -> Plugin Store**, find `fireworks-nexus-cpa`, and click **Install** and enable it.
2. Open **Plugin Pages -> Fireworks Nexus** in the sidebar, add your API key, and save (no restart needed).

### Manual Install from Releases

1. Download `fireworks-nexus-cpa_<version>_<os>_<arch>.zip` and `checksums.txt` from [Releases](https://github.com/nix18/fireworks-nexus-cpa/releases).
2. Verify the SHA-256 checksum and copy the shared library (`.dll`, `.so`, or `.dylib`) into CPA's `plugins/<os>/<arch>/` directory.
3. Start or restart CPA and enable `fireworks-nexus-cpa` under plugin management.
4. Open **Plugin Pages -> Fireworks Nexus** in the sidebar, add your API key, and save (no restart needed).

### Build from Source

Windows (AMD64):

```powershell
go build -buildmode=c-shared -ldflags "-s -w" -o plugins/windows/amd64/fireworks-nexus-cpa.dll .
```

Linux (AMD64):

```bash
go build -buildmode=c-shared -ldflags "-s -w" -o plugins/linux/amd64/fireworks-nexus-cpa.so .
```

macOS (ARM64):

```bash
go build -buildmode=c-shared -ldflags "-s -w" -o plugins/darwin/arm64/fireworks-nexus-cpa.dylib .
```

## Configuration

Edit options via the **Fireworks Nexus** settings page in CPA/CPAMP, or place them under `plugins.configs.fireworks-nexus-cpa` in `config.yaml`:

```yaml
plugins:
  configs:
    fireworks-nexus-cpa:
      # Gateway root URL; use https://us.api.fireworks.ai for US data residency
      base-url: "https://api.fireworks.ai"

      # Optional custom catalog URL (default: {base-url}/v1/serverless/models)
      # catalog-url: "https://api.fireworks.ai/v1/serverless/models"

      # Nexus API keys (plain strings or {name, value}; supports ${ENV_VAR})
      api-keys:
        - name: "Pro-1"
          value: "fw_xxxxxxxxxxxxxxxx"
        - value: "${FIREWORKS_NEXUS_API_KEY}"

      # Models whitelist (empty = publish all discovered models)
      models-whitelist: []
      # models-whitelist: ["auto", "glm-latest", "deepseek-v4p1-flash-1214-flex"]

      model-prefix:
        enabled: true
        value: "fireworks-nexus"
        apply-to-response: true

      catalog:
        refresh-interval: "15m"
        stale-while-unavailable: true
        coding-only: true
        priority-suffix: true

      protocols:
        chat-completions: true
        messages: true
        responses: true

      request-timeout: "5m"
      stream-idle-timeout: "5m"
      max-stream-duration: "30m"
      max-response-bytes: 67108864
      allow-http: false
```

### Options

| Option | Default | Description |
| --- | --- | --- |
| `api-keys` | `[]` | List of Nexus API keys. Empty keeps the plugin idle with no credential files. |
| `models-whitelist` | `[]` | Allowed model IDs (short ID, prefixed ID, or wire ID). Empty allows all. |
| `base-url` | `https://api.fireworks.ai` | Fireworks gateway root (also accepts `/inference` or `/inference/v1`). |
| `catalog-url` | `{base-url}/v1/serverless/models` | Paginated model catalog endpoint. |
| `catalog.refresh-interval` | `15m` | Catalog refresh interval (minimum `1m`). |
| `catalog.stale-while-unavailable` | `true` | Retain last catalog on refresh failure; seed `auto` on cold-start failure. |
| `catalog.coding-only` | `true` | Keep `coding` models and their `flex`/`fast`/`ultrafast`/`priority` lanes; `false` exposes all chat models. |
| `catalog.priority-suffix` | `true` | Publish `<model>:priority` for priority-capable models and inject `"service_tier": "priority"`. |
| `model-prefix.enabled` | `true` | Prefix public model IDs as `<prefix>/<model>`. |
| `model-prefix.value` | `fireworks-nexus` | Prefix string. |
| `model-prefix.apply-to-response` | `true` | Rewrite echoed upstream IDs back to the requested prefixed ID (real `auto` substitutions stay untouched). |
| `protocols.*` | `true` | Enable/disable `chat-completions`, `messages`, or `responses`. |
| `request-timeout` | `5m` | Non-streaming request timeout and stream start timeout. |
| `stream-idle-timeout` | `5m` | Max silence between stream chunks, reset on each chunk. |
| `max-stream-duration` | `30m` | Absolute max duration of a single stream. |
| `max-response-bytes` | `67108864` | Max response body size in bytes (64 MiB). |
| `allow-http` | `false` | Permit `http://` upstreams (local testing only). |

## Quotas & Accounts

- **Quota endpoints**: Queries `/verifyApiKey`, `/v1/accounts/{account}/users` (cached for 1 hour), `/v1/{user}/nexusPlanUsage`, and `/v1/accounts/{account}/nexusPlans`, mapping present windows to CPA's `rolling` and `monthly` buckets.
- **CPAMP note**: Settings and forwarding work in CPAMP; CPAMP's frontend does not currently render quota columns for third-party plugin providers, so check quotas in the CPA panel or via `/v0/management/quota/fetch`.
- **Prompt cache with multiple keys**: Enable `routing.session-affinity: true` in CPA's global config so conversations stay pinned to one key.
- **Disabling vs removing**: Disable a credential in the panel to pause it temporarily; remove its key from `api-keys` to delete it permanently.

## Test

```bash
go test ./...
go vet ./...
```

## Acknowledgments

- Plugin structure and CPA v8 integration inspired by [sodiseng/opencode-cpa-plus](https://github.com/sodiseng/opencode-cpa-plus) (MIT)
- Fireworks Nexus catalog and quota endpoints referenced from [fw-ai-external/nexus-cli](https://github.com/fw-ai-external/nexus-cli) and [can1357/oh-my-pi](https://github.com/can1357/oh-my-pi)
