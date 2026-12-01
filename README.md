# Portico

**One entrance to every AI capability your company buys.**

Portico is an open-source enterprise AI gateway. Models, web search, image generation, MCP servers, agent skills, and later sandboxes are all **plugins**. The company buys each capability once. It then decides who may use it and meters every call. Employees find what they need in one catalog and connect it to their agent with one command.

[Website](https://caoergou.github.io/portico/) · [中文](README.zh-CN.md) · [Architecture](docs/architecture.md) · [Plugin model](docs/plugin-model.md) · [Plugin manifest](docs/plugin-manifest.md)

> **Status: early demo.** A working Go gateway with mock and real vendors, Docker, Compose and a Helm chart. Not production-ready: state lives in one process and a local file.

## Try the demo

```bash
docker compose up --build
# open http://localhost:8080 and sign in with pk-alice-demo (admin), pk-bob-demo or pk-carol-demo
```

The demo runs without any vendor key: mock models, mock search, mock images, and a mock MCP server that shows which user token Portico injected. Add real vendors by setting the keys in `.env` (see `.env.example`).

```bash
# OpenAI-compatible chat, metered per user
curl localhost:8080/v1/chat/completions -H "Authorization: Bearer pk-bob-demo" \
  -d '{"model":"mock/echo","messages":[{"role":"user","content":"hi"}]}'

# web-search@1: Portico picks the vendor and falls back
curl localhost:8080/v1/search -H "Authorization: Bearer pk-bob-demo" -d '{"query":"ai gateway"}'

# Same model from two providers: Portico picks the order and fails over
curl -i localhost:8080/v1/chat/completions -H "Authorization: Bearer pk-bob-demo" \
  -d '{"model":"echo","messages":[{"role":"user","content":"hi #down:mock"}],"provider":{"order":["mock","mock-backup"]}}'

# Install every skill you are granted into ~/.claude/skills and ~/.agents/skills
curl -fsSL localhost:8080/v1/skills/pull.sh | PORTICO_KEY=pk-bob-demo sh

# Claude Code against Portico (claude-* is mapped by model_aliases)
ANTHROPIC_BASE_URL=http://localhost:8080 ANTHROPIC_API_KEY=pk-bob-demo claude

# One MCP endpoint for every tool you are entitled to
claude mcp add --transport http portico http://localhost:8080/mcp --header "Authorization: Bearer pk-alice-demo"
```

Other ways to run it:

| | |
|---|---|
| From source | `make run` (Go 1.24) |
| Kubernetes | `helm install portico deploy/helm/portico` |
| Check config and plugins | `portico validate -config examples/demo/portico.yaml` |

What the demo implements and what it does not is listed in [docs/demo.md](docs/demo.md).

## Why

Teams adopting AI agents end up with a pile of separate keys and dashboards:

- an LLM relay for model keys, billed in tokens
- a few search and image APIs, each with its own invoice
- MCP servers wired into each laptop by hand, some with personal tokens pasted into config files
- skills and prompts copied around in chat

No one can answer simple questions. Who can use the image API? What did the search API cost last month, by team? Which MCP tools can write to our documents? When someone leaves, which tokens do we revoke?

Open-source gateways route model traffic, MCP traffic, or, like [agentgateway](https://agentgateway.dev), both. What stays scattered is the rest: search and image APIs bought from vendors, skills, and the record of who may use what and what it cost. Portico puts all of them behind **one identity, one entitlement model, and one meter**, and makes each kind of capability a plugin.

## What it is

| Capability kind | Examples | How agents use it | Metered in |
|---|---|---|---|
| Model | Claude, GPT, DeepSeek, Qwen | OpenAI / Anthropic compatible API | tokens |
| Capability API | web search, image generation, OCR, speech | MCP tool, REST endpoint, or a stand-in tool injected into model requests | calls, images, seconds |
| MCP server | docs, issue trackers, internal data | one aggregated MCP endpoint with tools on demand | calls |
| Skill | coding standards, release runbooks | a skill catalog agents read when a task fits | reads |
| Sandbox *(planned)* | code execution, headless browser | per-session isolated runtime whose egress goes back through Portico | seconds |

**Categories.** Web search, image generation and similar capabilities have one standard interface each. Every vendor is an adapter plugin behind it. Employees ask for "search". Portico picks the vendor, falls back when one is rate-limited, and records the cost.

## Core concepts

| Concept | Meaning |
|---|---|
| **Capability** | Something an employee or agent can use |
| **Plugin** | A package that provides one or more capabilities, described by a manifest |
| **Supply** | What the company bought: vendor keys, plans, prepaid credits, unit prices, egress route |
| **Entitlement** | Who (person, group, department) may use which capability, at which quota, down to individual MCP tools |
| **Meter** | One row per use: who, which capability, which units, what it cost |
| **Distribution** | Getting capabilities into agents: API endpoints, the MCP endpoint, the skill catalog, client config |

## Architecture

```mermaid
flowchart LR
  subgraph Clients
    A[Coding agents<br/>Claude Code · Codex · Cursor]
    B[Scripts & CI]
    C[Catalog portal]
  end
  subgraph DP[Data plane · stateless]
    D[Model proxy]
    E[Capability APIs]
    F[MCP endpoint]
    G[Skill reads]
  end
  subgraph CP[Control plane]
    H[Catalog & plugins]
    I[Supply ledger]
    J[Entitlements & quotas]
    K[Per-user credential vault]
    L[Metering & chargeback]
  end
  IdP[(Your OIDC provider)]
  V[(Vendors & MCP servers)]
  A & B --> DP
  C --> CP
  DP -- config / meter rows --> CP
  DP --> V
  IdP -. who is this .-> DP & CP
```

Every call takes the same five steps: **identify the person → check entitlement → reserve quota → call the plugin → record the meter row.**

- **Identity is only OIDC.** Bring any OIDC provider. Portico keeps people, groups, keys and quotas itself.
- **Data plane and control plane are separate programs.** The data plane holds no state and scales out. The control plane owns configuration, credentials and the ledger.
- **Per-user credentials stay in the vault.** When an MCP server needs the employee's own OAuth token, Portico injects it on each call. The agent never sees it.

More in [docs/architecture.md](docs/architecture.md). How open plugins are, and why the data plane is Go: [docs/plugin-model.md](docs/plugin-model.md).

## A plugin, in one file

```yaml
id: search-tavily
kind: tool
category: web-search@1
upstream:
  url: https://api.tavily.com/search
  map: { depth: search_depth, max_results: max_results }
provides: { mcp_tool: web_search, rest: /v1/search, stand_in: web_search }
supply:
  api_key: { secret: true }
  egress: proxy-overseas
  data_leaves_region: true
meter:
  - dim: credit
    quantity: response.usage.credits     # basic = 1, advanced = 2
    price: { currency: USD, per_unit: 0.008 }
credential: org
defaults: { entitled: everyone, quota: { credits_per_day: 200 } }
```

Three worked examples (a search API, an image API, and an MCP server with per-user OAuth) are in [docs/plugin-manifest.md](docs/plugin-manifest.md).

## Design principles

1. **Everything is a plugin, even the built-ins.** Turning a plugin off means it is gone: nothing listed, nothing called.
2. **Standard protocols at the edges.** OpenAI / Anthropic APIs, MCP, and Agent Skills. Any client that speaks them works, and so does any personal hub that can add a remote provider.
3. **Adapters run out of process.** A misbehaving vendor adapter crashes alone, not the gateway that the whole company depends on.
4. **One meter for every unit.** Tokens, calls, images and seconds land in the same ledger, so chargeback is one query.
5. **Least privilege down to the tool.** Read and write tools of an MCP server are granted separately.

## Roadmap

- [x] Data plane skeleton: OIDC login, gateway keys, model proxy, meter rows *(demo)*
- [x] Plugin manifest draft and loader *(demo)*
- [x] Category interfaces: `web-search@1`, `image-generation@1` *(demo)*
- [x] Aggregated MCP endpoint with tools on demand, per-user token injection and tool pinning *(demo; real OAuth flows to come)*
- [x] Skill catalog and distribution *(demo; no versions or signatures yet)*
- [x] Catalog portal: browse, connect, see your usage and budget *(demo; requesting access to come)*
- [ ] Persistence and more than one replica: database, shared quota counters
- [ ] Admin console: install plugins, record supply, set entitlements, view spend
- [ ] Sandboxes as a capability kind

## Prior art and inspiration

Portico borrows ideas from projects that solved parts of this problem well. [models.dev](https://models.dev) supplies model metadata and list prices. [magpie](https://github.com/yetone/magpie) showed how to run search vendors, an MCP router and a skill router as plugins under one key limit, for one person's agents. The [Model Context Protocol](https://modelcontextprotocol.io) and [Agent Skills](https://agentskills.io) give the edges a common language. Many LLM and MCP gateways shaped how we think about routing and fallback.

## Get involved

Portico is at the design stage, the cheapest time to change it, and you do not need to write Go to help.

| You have | Do this |
|---|---|
| 5 minutes | [Share how your team handles AI access today](https://github.com/caoergou/portico/issues/new?template=use-case.yml) |
| 15 minutes | [Point out a flaw in the design](https://github.com/caoergou/portico/issues/new?template=design-feedback.yml) |
| 30 minutes | Write a manifest for a vendor or MCP server you use, in [`plugins/`](plugins/) |
| An idea | Start a thread in [Discussions](https://github.com/caoergou/portico/discussions) |

See [CONTRIBUTING.md](CONTRIBUTING.md) and the [good first issues](https://github.com/caoergou/portico/labels/good%20first%20issue).

## Acknowledgments

Portico stands on ideas from magpie, DeepSeek Harness and Cordis, models.dev, the Model Context Protocol, Agent Skills, ToolHive, OpenMeter and many gateways before it. What we took from each is in [ACKNOWLEDGMENTS.md](ACKNOWLEDGMENTS.md).

## License

[Apache-2.0](LICENSE)
