# MCP Client Connection Examples

Connect over Streamable HTTP (recommended via Tailscale/Headscale private network):

- **Endpoint**: `http://<tailscale-host-or-127.0.0.1>:8080/mcp`
- **Header**: `Authorization: Bearer <YOUR_TOKEN>`

Keep tokens out of Git. Check the connection by asking the agent to call `server_capabilities` (it reports `your_role` and `your_workspaces`).

The settings below were checked on 2026-12-14 with the versions shown; Kiro is not verified. See `docs/AGENT_INTEGRATION.md` for details.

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

## Per agent

| Agent | Register the server | Bootstrap Skills directory |
|---|---|---|
| Claude Code 2.1.346 | `claude mcp add -s user --transport http skill-wiki http://<host>:8080/mcp --header "Authorization: Bearer <token>"`, or the JSON above in `.mcp.json` | `.claude/skills/` (project) or `~/.claude/skills/` |
| Codex 0.177.3 | `codex mcp add skill-wiki --url http://<host>:8080/mcp --bearer-token-env-var SKILL_WIKI_TOKEN` | not checked |
| Hermes 0.23.4 | `mcp_servers.skill-wiki` with `url` and `headers` in `config.yaml` (see below) | the profile's `skills/<category>/` (default profile: `~/.hermes/skills/`) |
| Pi 1.10.0 | `pi mcp add skill-wiki --url http://<host>:8080/mcp --bearer-token-env-var SKILL_WIKI_TOKEN` (`-l` for `.pi/mcp.json`) | `.pi/skills/` (project) or `~/.pi/agent/skills/` |

Install the Bootstrap Skills with `skill-wiki-mcp bootstrap-skills -dir <dir> -only skill-wiki-context,skill-wiki-discovery,skill-wiki-tool-preparation,skill-wiki-experience`.

Notes:

- **Hermes** resolves `${SKILL_WIKI_TOKEN}` in `headers` from the profile's `.env` or a secret source, **not** from the shell environment (`hermes mcp test` does use the shell environment, so it can pass while the agent fails to connect):

  ```yaml
  mcp_servers:
    skill-wiki:
      url: http://127.0.0.1:8080/mcp
      headers:
        Authorization: Bearer ${SKILL_WIKI_TOKEN}
  ```

- **Pi** reads a project's `.pi/mcp.json` only in trusted projects (trust it interactively, or run with `-a`).
- **Codex** asks for approval before calling tools that have no annotations. skill-wiki-mcp marks its read tools `readOnlyHint` (added after v0.6.0), and Codex then runs them without asking.

## Enforcing prerequisites in Claude Code (PreToolUse hook)

`claude-code-pretooluse.py` (Python 3, standard library only) asks the server `skill_resolve_for_tool` before each matching tool call and denies the call while a required prerequisite is not completed. The deny message tells the agent which Skill to read and the `context_id` to pass to `prerequisite_ack`; after the ack the next call goes through.

Add to `.claude/settings.json` (or `~/.claude/settings.json`):

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash|mcp__.*",
        "hooks": [{ "type": "command", "command": "python3 /path/to/claude-code-pretooluse.py" }]
      }
    ]
  }
}
```

and set `SKILL_WIKI_URL` and `SKILL_WIKI_TOKEN_FILE` (or `SKILL_WIKI_TOKEN`) for Claude Code. Built-in tools are checked as server `builtin` (`Bash` → `builtin/bash`), so bind prerequisites with `tool_bindings: [{"server": "builtin", "tool": "bash"}]`; MCP tools `mcp__<server>__<tool>` are checked as `<server>/<tool>`. Calls to skill-wiki itself are never gated. When the server cannot be reached the hook denies the call, unless `SKILL_WIKI_HOOK_FAIL_OPEN=1`.
