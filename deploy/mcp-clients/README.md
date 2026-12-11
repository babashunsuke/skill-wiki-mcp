# MCP Client Connection Examples (Hermes, Pi, Kiro)

Connect over Streamable HTTP (recommended via Tailscale/Headscale private network):

- **Endpoint**: `http://<tailscale-host-or-127.0.0.1>:8080/mcp`
- **Header**: `Authorization: Bearer <YOUR_TOKEN>`

## Generic JSON MCP Configuration

```json
{
  "mcpServers": {
    "skill-wiki": {
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp",
      "headers": {
        "Authorization": "Bearer ${SKILL_WIKI_TOKEN}"
      }
    }
  }
}
```

## Hermes / Pi / Kiro Usage Notes
1. Set `SKILL_WIKI_TOKEN` in your shell or secret store (never commit tokens to Git).
2. Install the meta-skills from `skills/skill-wiki-ingest` and `skills/skill-wiki-search` into your agent's skills directory (`.agents/skills/`, `.pi/skills/`, or `.kiro/skills/`).
3. Ask the agent to run `server_status` to verify connectivity and permissions.
