# Plugin manifests

Community-maintained manifests, one file per vendor or server, grouped by kind. They are the quickest way to contribute and the best test of the [manifest format](../docs/plugin-manifest.md).

| Kind | Folder | Examples |
|---|---|---|
| Model | [`model/`](model/) | [DeepSeek](model/deepseek.yaml), using the [models.dev](https://models.dev) catalog for models and list prices |
| Capability API | [`tool/`](tool/) | [Tavily search](tool/tavily.yaml), [Seedream image generation](tool/seedream.yaml) |
| MCP server | [`mcp/`](mcp/) | [Feishu docs](mcp/feishu-docs.yaml), with per-user OAuth |
| Skill | `skill/` | wanted |
| Sandbox | `sandbox/` | wanted |

## Rules

- Start the file with a comment that links the vendor's public endpoint and pricing pages, plus the date you read them.
- Public information only: no keys, tokens or internal URLs.
- For models, point at the models.dev catalog instead of copying model lists and prices by hand. If a model or price is missing, fix it upstream in [models.dev](https://github.com/anomalyco/models.dev) so everyone benefits.
- If the format cannot express something, say so in your pull request. That feedback is worth more than the file.

Once the loader exists, CI will validate every file against the manifest schema, the way models.dev validates its TOML files.
