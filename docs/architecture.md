# Architecture

> Design draft. Nothing here is implemented yet.

## The request path

Every capability, whether a model, a search API, an MCP tool or a skill, goes through the same five steps in the data plane:

```mermaid
flowchart LR
  R[Request] --> I[Identify<br/>gateway key or OIDC token → person]
  I --> E[Entitle<br/>may this person use this capability / tool?]
  E --> Q[Reserve quota<br/>hold the expected units]
  Q --> P[Call plugin<br/>inject supply or per-user credential]
  P --> M[Meter<br/>settle units and cost, release the hold]
```

A refusal at any step returns a clear error: 401 for an unknown caller, 403 for a missing entitlement, 429 with `Retry-After` for an exhausted quota.

## Two programs

| | Data plane | Control plane |
|---|---|---|
| Job | Serve traffic: model proxy, capability APIs, MCP endpoint, skill reads | Own configuration, credentials, ledger, portal and admin console |
| State | None of its own; caches config, counts quota in a shared store | Database of record |
| Scaling | Horizontal | One active instance is enough to start |
| Failure | A bad plugin fails its own calls only | Data plane keeps serving from cached config |

## Identity

Portico is an OIDC relying party and nothing more on the identity side. People sign in with the company's identity provider. Portico keeps its own records of people, groups, gateway keys and quotas. Offboarding works in two steps. Today Portico re-checks the person against the identity provider when it refreshes their token. Later it will also accept SCIM pushes.

## Plugins

A plugin is a manifest plus, when needed, an adapter. See [plugin-manifest.md](plugin-manifest.md) for the manifest and [plugin-model.md](plugin-model.md) for trust tiers, hooks and service seams.

| Kind of plugin | When | Where it runs |
|---|---|---|
| Manifest only | Upstream already speaks a standard protocol: OpenAI-compatible models, remote MCP servers, static skill packs | No new process |
| Adapter | Upstream is a proprietary API; the adapter implements a category interface as a small MCP or HTTP service | Out of process |
| Built-in hook | Quota, metering, routing strategy, audit | In process, maintained by the core team |

## Categories

A category is a versioned standard interface, such as `web-search@1` or `image-generation@1`. A plugin that declares a category is one interchangeable vendor behind it. The data plane picks a vendor by the admin's order and by price. When a vendor is rate-limited or fails, it rests that vendor and tries the next.

| Category | Input | Output |
|---|---|---|
| `web-search@1` | `query`, `max_results`, `depth`, `time_range`, `include_domains` | `results[]` (`title`, `url`, `content`, `published_at`), optional `answer` |
| `image-generation@1` | `prompt`, `size`, `n`, `reference_images[]`, `output_format` | `images[]` (re-hosted URLs), `usage` |

Each category is exposed three ways: as a tool on the MCP endpoint, as a REST endpoint, and as a stand-in tool added to model requests for models that cannot do it natively.

## MCP endpoint

One MCP endpoint aggregates every MCP server a person is entitled to.

- Tools are named `<server>__<tool>`.
- Past a threshold of tools, the endpoint offers `find_tools` and `call_tool` instead of listing everything, so agents without their own tool search don't fill their context.
- Read and write tools are granted separately.
- For servers that act as the employee, Portico injects the employee's own OAuth token from the vault on each call, in whatever form the upstream expects.
- Tool annotations are treated as untrusted hints; admins own the read/write classification.
- Tool descriptions are hashed at listing time; a changed description pulls the tool until reviewed.

Details in [plugin-model.md](plugin-model.md#mcp-specifics).

## Skills

Skills follow the Agent Skills format. The catalog lists each skill's name and description. Agents read the full skill only when a task fits it. Clients without a local copy can fetch skills through the MCP endpoint or pull them as an archive.

## Metering

A meter row records: time, person, gateway key, capability, plugin, and one or more `{dimension, quantity, unit_price, currency}` entries. Quantities come from the request (images sent), the response (credits used, images returned) or a simple count. Prices can be flat or tiered. Chargeback is a group-by over this one table.

## Sandboxes (planned)

A sandbox is a capability whose unit is time. Each session runs in an isolated runtime. Its outbound traffic to models and tools goes back through Portico, so the session holds a short-lived token and never a vendor key.
