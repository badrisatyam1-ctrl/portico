# Plugin manifest (draft v1)

> Draft. Field names will change once the loader is written. Vendor endpoints and prices below were taken from each vendor's public documentation on 2026-12-01; check the vendor before relying on them.

## Fields

| Field | Meaning |
|---|---|
| `id`, `kind`, `name` | Identity. `kind` is `model`, `tool`, `mcp`, `skill` or `sandbox` |
| `category` | Optional, versioned (`web-search@1`). Declares which standard interface the plugin implements |
| `catalog` | For models: the catalog to sync from (`models.dev`), the provider, and which models |
| `upstream` | Upstream URL, model, field mapping, fixed parameters |
| `provides` | How the capability is exposed: MCP tool, REST path, stand-in tool |
| `supply` | What the company bought: secrets, plan and prepaid allowance, egress route, whether data leaves the region |
| `meter` | List of dimensions. Each says where its quantity comes from and its price (flat or tiered), with currency |
| `post` | Post-processing, such as re-hosting generated images |
| `credential` | `org` (company key), `per_user_oauth`, or `per_user_key` |
| `oauth` | For per-user credentials: the OAuth provider and where to inject the token |
| `tools` | For MCP servers: tool groups (`read`, `write`) that entitlements grant |
| `defaults` | Default entitlement (`everyone`, `request-only`) and quota |

## Model plugins and the models.dev catalog

Model plugins do not hand-copy model lists, context limits or list prices. They point at [models.dev](https://models.dev), an open, community-maintained catalog of models across 300+ providers. Portico syncs it the way models.dev recommends for light clients: a small index with a content hash per provider, then only the provider files that changed.

models.dev separates facts about a model (`models/<lab>/<model>`) from how a provider serves it (`providers/<provider>/models/<model>`: pricing, cache, reasoning controls). Portico follows the same split. The catalog says what a model is and what it lists at. `supply` says what your company actually pays: a contract price in `price_override` wins over the list price. Model IDs follow the catalog's `provider/model` form.

The catalog's pricing is richer than a flat per-token price. It covers input, output, reasoning and cache tokens separately, plus time-of-day multipliers. Portico's meter takes that structure as is (`price: { from: catalog }`) and does not flatten it.

Example: [plugins/model/deepseek.yaml](../plugins/model/deepseek.yaml).

## Example 1: a web search API (adapter, `web-search@1`)

Source: [Tavily Search API](https://docs.tavily.com/documentation/api-reference/endpoint/search), [Credits & Pricing](https://docs.tavily.com/documentation/api-credits).

```yaml
id: search-tavily
kind: tool
category: web-search@1
name: Tavily web search
upstream:
  url: https://api.tavily.com/search          # POST, Bearer tvly-…
  map: { depth: search_depth, max_results: max_results, time_range: time_range,
         include_domains: include_domains, include_usage: true }
provides: { mcp_tool: web_search, rest: /v1/search, stand_in: web_search }
supply:
  api_key: { secret: true }
  plan: { name: pay-as-you-go, free_monthly: 1000 }
  egress: proxy-overseas
  data_leaves_region: true
meter:
  - dim: credit
    quantity: response.usage.credits          # basic = 1, advanced = 2
    price: { currency: USD, per_unit: 0.008 }
credential: org
defaults: { entitled: everyone, quota: { credits_per_day: 200 } }
```

## Example 2: an image generation API (adapter, `image-generation@1`)

Source: [Doubao Seedream 5.5 tutorial](https://docs.volcengine.com/docs/ark/seedream-5-5?lang=zh), [Volcano Ark model pricing](https://docs.volcengine.com/docs/ark/model-pricing?lang=zh). The path matches OpenAI's `images/generations`. The `size` values (`2K`) and the default watermark differ, so this is a thin adapter rather than a manifest-only plugin.

```yaml
id: image-seedream
kind: tool
category: image-generation@1
name: Doubao Seedream 5.5
upstream:
  url: https://ark.cn-beijing.volces.com/api/v3/images/generations
  model: doubao-seedream-5-5-261028
  map: { prompt: prompt, size: size, reference_images: image, output_format: output_format }
  fixed: { response_format: url, watermark: false }
provides: { mcp_tool: generate_image, rest: /v1/images/generations }
supply:
  api_key: { secret: true }
  egress: direct
  data_leaves_region: false
meter:
  - dim: input_image
    quantity: count(request.reference_images)
    price: { currency: CNY, per_unit: 0.05 }
  - dim: output_image
    quantity: count(response.data)
    price:
      currency: CNY
      tiers: [ { max_pixels: 2.61e6, per_unit: 0.13 }, { max_pixels: 4.63e6, per_unit: 0.23 } ]
post: { rehost: object-storage }
credential: org
defaults: { entitled: request-only, quota: { output_image_per_month: 300 } }
```

## Example 3: an MCP server acting as the employee (manifest only, per-user OAuth)

Source: [Feishu remote MCP for developers](https://open.feishu.cn/document/mcp_open_tools/developers-call-remote-mcp-server?lang=zh-CN). The upstream takes the user's token in `X-Lark-MCP-UAT`. It exposes only the tools named in `X-Lark-MCP-Allowed-Tools`. Portico fills both headers per caller from the vault and the caller's entitlements.

```yaml
id: mcp-feishu-docs
kind: mcp
name: Feishu docs
upstream:
  url: https://mcp.feishu.cn/mcp
supply:
  oauth_app: { app_id: "…", app_secret: { secret: true } }
credential: per_user_oauth
oauth:
  provider: feishu
  inject: { header: X-Lark-MCP-UAT }
tools:
  read:  [search-user, get-user, fetch-file, search-doc, fetch-doc, list-docs, get-comments]
  write: [create-doc, update-doc, add-comments]
meter:
  - dim: call
    quantity: 1
    price: { currency: CNY, per_unit: 0 }
defaults: { entitled: everyone, tools: read }
```

## What writing these taught us

- One call can cost a variable amount (search depth, image resolution), so `meter` needs dimensions with quantity sources and tiers, not a flat per-call price.
- Buying is more than a price: free allowances, prepaid plans, egress routes and data residency all belong in `supply`.
- Per-user credentials need an injection target, because each upstream wants the token in a different place.
- Write tools need their own grant.

All examples also live as files in [`plugins/`](../plugins/), where new ones are welcome.
