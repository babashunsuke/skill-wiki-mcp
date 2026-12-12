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
2. Install the bootstrap skills into your agent's skills directory: `skill-wiki-mcp bootstrap-skills -dir <dir>` (for example `.agents/skills/`, `.pi/skills/`, or `.kiro/skills/`).
3. Ask the agent to run `server_capabilities` to verify connectivity, role, and workspaces.
4. Agent-specific behavior (Hermes, Pi, Kiro) is **not verified** yet; see `docs/AGENT_INTEGRATION.md`.
