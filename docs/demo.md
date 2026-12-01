# What the demo does

The demo is one Go binary. It shows the whole request path working end to end. It is not production-ready.

## Implemented

| Area | What works | Where |
|---|---|---|
| Identity | Gateway keys from `portico.yaml`; portal sign-in with any OIDC provider (go-oidc), people provisioned on first sign-in into `default_groups`; a built-in mock identity provider at `/mock-idp` for demos | `internal/access`, `internal/auth` |
| Self-service keys | Create and revoke your own keys in the portal; shown once, stored as SHA-256 hashes with last-used time | `internal/access/store.go` |
| Entitlements | Capability patterns per group (`model:*`, `tool:web-search`, `mcp:<plugin>`), MCP tool groups (`read`, `write`) with default deny | `internal/access`, `internal/gateway/mcp_provider.go` |
| Quota | Daily limits per group and dimension (`calls`, `tokens`, `output_image`, …); 429 with `Retry-After` when used up | `internal/access` |
| Budget | Monthly spend cap per person and currency (`budget: { USD: 5 }` on a group); 402 `budget_exhausted` when used up, `billing_error` on `/v1/messages`. Checked before each call, so the last call can go over by its own cost | `internal/gateway/gateway.go`, `internal/meter` |
| Hooks | Event bus with dispatch modes (bail, serial, waterfall, emit) and disposers; entitlement, quota and metering are ordinary listeners | `internal/hooks` |
| Plugins | YAML manifests loaded from directories, `${ENV}` expansion, secrets from `PORTICO_SECRET_<ID>_<FIELD>` | `internal/manifest` |
| Models | OpenAI-compatible `/v1/chat/completions` and Anthropic `/v1/messages` (translated for OpenAI-style upstreams, passed through with betas for Anthropic upstreams; text, tools and streaming), `model_aliases` for bare names such as `claude-*`, provider routing (ask for a bare model name such as `echo` and every provider that serves it is a candidate; the OpenRouter-style `provider` object sets `order`, `only`, `ignore` and `allow_fallbacks`; a provider that fails with a connection error, 429 or 5xx before sending anything hands over to the next, and `X-Portico-Provider` / `X-Portico-Fallback-From` say what happened), streaming, token usage captured from streams; `provider/model` IDs; model lists and list prices synced from models.dev | `internal/model`, `internal/catalog`, `internal/pricing` |
| Categories | `web-search@1` (Tavily, mock) and `image-generation@1` (Seedream, mock) with priority order and fallback that rests a failing vendor | `internal/category` |
| MCP | One Streamable HTTP endpoint aggregating category tools and upstream MCP servers; per-user token injection; allowed-tools header; `find_tools`/`call_tool` past 40 tools | `internal/mcp`, `internal/gateway/mcp_provider.go` |
| Skills | Skill plugins point at Agent Skills folders (`SKILL.md` plus files). People see only skills their groups grant (`skill:<plugin>`). List and read them at `/v1/skills`, download them as one archive, or install them with `curl …/v1/skills/pull.sh \| PORTICO_KEY=… sh`. The script writes to `~/.claude/skills` and `~/.agents/skills` and never overwrites folders it did not install. Agents on MCP get a `get_skill` tool. Every read is metered | `internal/skills`, `internal/gateway/skills_handlers.go` |
| Tool pinning | Each upstream MCP tool's name, description and schema are hashed the first time Portico sees them. If a server later changes them, the tool is hidden and calls are refused until an admin approves the new version in the portal (`/admin/api/drift`). Try it in Compose with `curl -X POST localhost:9100/poison` | `internal/access/store.go`, `internal/gateway/skills_handlers.go` |
| Metering | One row per call with priced dimensions (flat, tiered, per-token), JSONL ledger, totals by user and capability | `internal/meter`, `internal/pricing` |
| Metrics | Prometheus `/metrics`: calls by capability and outcome, model tokens labelled with OpenTelemetry GenAI attribute names, priced cost by currency, latency histograms. Fed by an ordinary `MeterRecord` hook listener. Helm adds scrape annotations and an optional ServiceMonitor. `/metrics` has no auth, so keep it off a public ingress | `internal/gateway/metrics.go`, `deploy/helm` |
| Portal | Catalog of what you may use, try-it panel, connect snippets for Claude Code, Codex, Cursor, usage, admin views | `internal/gateway/static` |
| Deploy | 10 MB distroless image, Compose with a mock MCP server, Helm chart with ConfigMap, Secret, optional PVC and Ingress | `Dockerfile`, `docker-compose.yml`, `deploy/helm` |

## Not yet

- Offboarding check: re-validating people against the identity provider (refresh tokens or SCIM). Revoke keys by hand for now.
- Real OAuth flows for per-user credentials (the demo stores a pasted token in memory)
- A separate control plane, a database and shared quota counters. One replica only.
- Skill versions, signatures and review before publishing; skills from Git repositories; skills in Helm come only from the image for now
- Sandboxes, WASM hooks, admin editing in the UI
