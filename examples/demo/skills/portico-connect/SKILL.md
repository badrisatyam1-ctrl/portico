---
name: portico-connect
description: Use when someone asks how to reach the company's AI models, search, image generation or MCP tools. Explains how to connect an agent to Portico.
---

# Connect to Portico

1. Open the Portico portal and sign in with your company account.
2. Create a gateway key under "Connect your agent". Copy it right away.
3. Models: point OpenAI-compatible clients at `<portal>/v1`, or Claude Code at `<portal>` with `ANTHROPIC_BASE_URL`.
4. Tools: add the MCP endpoint `<portal>/mcp` with header `Authorization: Bearer <key>`.
5. Skills: run `curl -fsSL <portal>/v1/skills/pull.sh | PORTICO_KEY=<key> sh`.

If a capability shows "not granted", ask your admin. See `faq.md` for common errors.
