# Plugin model

> Design draft. Nothing here is implemented yet.

Personal agent hubs run plugins with the user's own rights, and say so: installing a plugin means trusting it. A company gateway is different. Code running inside it can see every employee's requests and credentials. So Portico decides how open a plugin can be by **who wrote it and what it can see**.

## Trust tiers

| Tier | Who may write it | Where it runs | What it can see | Language | v1 |
|---|---|---|---|---|---|
| **Manifest** | Admins | Runs no code | Its own manifest | YAML | yes |
| **Out-of-process adapter** | Anyone, reviewed before listing | Its own container | One call at a time, plus the one credential Portico injects for that call. Never the vault | Any, speaking MCP or HTTP | yes |
| **Built-in hook** | Core maintainers | Inside the data plane | Everything | Go, compiled in | yes, core only |
| **Third-party in-process hook** | Anyone | WASM sandbox inside the data plane | Only fields the host hands it | Anything that compiles to WASM | reserved |

Third-party code never runs in the gateway process except inside a WASM sandbox.

## Language

The data plane is written in **Go**. It is a long-running proxy holding many concurrent streaming connections (SSE, MCP Streamable HTTP), and goroutines with `context` cancellation fit that well. Most open LLM gateways are written in Go, so known protocol quirks have reference fixes. The official MCP Go SDK, `go-oidc` and `x/oauth2` cover the protocol work. Go also ships as a single static binary that scales horizontally on Kubernetes. Adapters can be written in any language.

## Hooks

Built-in hooks register on named events. Each event declares a **dispatch mode** as part of its public contract, so a hook author knows whether they may short-circuit and whether the gateway waits for them. Every registration returns a disposer, so plugins install and uninstall without a restart, and "off" means gone.

| Event | Mode | Meaning |
|---|---|---|
| `request/authenticate` | bail | First hook that identifies the caller wins |
| `capability/entitle` | bail | Any hook may deny; first denial stops |
| `quota/reserve` | serial | Hold expected units; returns a release |
| `request/transform` | waterfall | Wrap and rewrite the request (redaction, stand-in tools) |
| `vendor/select` | serial | Pick a vendor within a category |
| `response/transform` | waterfall | Rewrite the response (re-host images) |
| `meter/record` | emit | Observe asynchronously; never blocks the request |

Mode meanings: **emit** observes without returning anything. **waterfall** wraps around `next()` like middleware. **serial** runs in order and is awaited. **bail** runs in order until one hook returns a decision.

## Service seams

Core services sit behind interfaces with a stable key. Plugins depend on a service, not on a concrete implementation, and start only when what they depend on is ready.

| Seam | Default implementation | Could be replaced by |
|---|---|---|
| `Identity` | OIDC relying party | SCIM-fed directory |
| `Vault` | Encrypted table in the control plane | External secret manager |
| `Quota` | Shared counter store | — |
| `Meter` | Ledger table | A metering service |
| `Catalog` | Control-plane database | A registry that speaks a catalog standard |

The list of seams, who provides each and who consumes it is generated from code, so the docs cannot drift.

## Configuration in layers

A running gateway is a base bundle with a company patch on top, then an environment overlay. Patches target entries by id. The admin console writes only the differences from the base. A `--dump-config` command prints the final tree. This keeps deployments reviewable in Git.

## Adapter contract

- A tool or category adapter is an MCP server. The category interface is an agreed tool name with an `inputSchema` and `outputSchema`, such as `web_search@1`.
- A model adapter is an OpenAI-compatible HTTP service.
- Portico sends the caller id, the request id and the one credential for this call in headers. Adapters keep no state.
- Adapters return usage in the response. Portico settles it with the manifest's `meter` rules.

## MCP specifics

| Concern | Decision |
|---|---|
| Per-user OAuth | The vault keys tokens by (user `sub`, server). Each token is bound to its destination server so it cannot be redirected. When a credential is missing, the caller gets a tool result saying authorization is needed, with a link, instead of a bare 401 |
| Read vs. write | Tool annotations (`readOnlyHint`, `destructiveHint`) are only a starting point. The MCP spec says clients must treat them as untrusted unless the server is trusted. Admins own the classification, tools are filtered per person, and the default is deny |
| Tool description drift | Each tool's description is hashed when the server is listed. If the description changes, the tool is pulled until an admin reviews it |
| Revocation | Unbinding or offboarding takes effect within the token cache window, documented as at most five minutes |
| Protocol versions | The endpoint speaks both the 2025-11-25 protocol and the stateless revision |
| Too many tools | Past a threshold, `find_tools` and `call_tool` replace the full list |

## Credits

Patterns adapted from projects that solved them in other settings: plugins with declared dependencies, typed events with dispatch modes, reversible registrations and layered config patches from [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness) and its Cordis framework; plugin search vendors, an MCP router and tools on demand from [magpie](https://github.com/yetone/magpie); per-user OAuth custody from [ToolHive](https://github.com/stacklok/toolhive).
