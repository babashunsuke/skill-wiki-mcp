# AGENT_INTEGRATION

> **Verification status (2026-12-14):** Claude Code, Codex, Hermes and Pi were connected to a real server with a reader token (§5, [TEST_REPORT.md](TEST_REPORT.md)). Kiro is **not verified** (not logged in on the test machine). Small local LLMs were used only to drive Hermes and Pi; their accuracy is not evaluated (§6).

## 1. Connection common to all agents

This server is a standard MCP (Streamable HTTP) server. Any client that supports Streamable HTTP and custom headers can connect.

- Endpoint: `http://<host>:8080/mcp`
- Header: `Authorization: Bearer <token>`
- To check the connection: call `server_capabilities` and look at `your_role` and `your_workspaces`

```json
{
  "mcpServers": {
    "skill-wiki": {
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp",
      "headers": { "Authorization": "Bearer ${SKILL_WIKI_TOKEN}" }
    }
  }
}
```

Keep tokens in environment variables or a secret store, and never commit them to Git. Issuing a separate token per agent lets you tell them apart in the audit log and manage `trusted_environment` per environment.

## 2. Installing the Bootstrap Skills (before connecting over MCP)

To avoid the circularity of fetching "how to get Skills over MCP" over MCP, the Bootstrap Skills are embedded in the binary.

```sh
skill-wiki-mcp bootstrap-skills -list
skill-wiki-mcp bootstrap-skills -dir <the agent's skills directory>
skill-wiki-mcp bootstrap-skills -dir <dir> -only skill-wiki-context,skill-wiki-tool-preparation
```

For ordinary agents, four are enough: `skill-wiki-context`, `skill-wiki-discovery`, `skill-wiki-tool-preparation` and `skill-wiki-experience`. Give `skill-wiki-ingest` and `skill-wiki-maintenance` only to the agent in charge of administration. If much of the work spans several technologies, add `semantic-context-resolution` and `knowledge-graph-query`. `ontology-discovery`, `ontology-ingest` and `ontology-maintenance` are for whoever curates the graph (the four basic Skills were loaded by Claude Code, Hermes and Pi; the larger combinations are **not verified**). The same Skills are also registered in the server's `skill-wiki` project, so updates can be fetched with `skill_get`.

## 3. Clients without Skills Extension support

Clients that do not support `skills/list` can do the same with the server's own tools.

| Skills Extension | Alternative tool |
|---|---|
| `skills/list` | `skill_list` / `skill_search` (`publish_status: "published"`) |
| `skills/get` | `skill_get` |
| `resources/directory/read` | The file list from `skill_get` |
| `resources/read` | `skill_read_file` (or `resources/read` if the client supports it) |

## 4. Checks before tool use (hooks)

This server cannot stop calls to other MCP servers. If enforcement is needed, call `skill_resolve_for_tool` from the agent's pre-tool-use hook and stop when it returns `ready: false`. In agents without hooks, only the instructions in the Bootstrap Skill `skill-wiki-tool-preparation` apply (they cannot enforce anything).

For Claude Code, [`deploy/mcp-clients/claude-code-pretooluse.py`](../deploy/mcp-clients/README.md) does this (verified, §5). It keeps one context per Claude Code session, and its deny message tells the agent which prerequisite to read and the `context_id` for `prerequisite_ack`. Built-in tools are checked as server `builtin` (`Bash` → `builtin/bash`).

## 5. Per agent

Checked on 2026-12-14 (Ubuntu) against a server with a reader token. "Skills Extension" was checked with a logging proxy between client and server: none of the clients declares the extension in `initialize` or calls `skills/list` / `skills/get`, so all of them use the tools of §3. The server's own `skills/list` and `skills/get` were called directly and work. Exact commands are in [deploy/mcp-clients/README.md](../deploy/mcp-clients/README.md).

### Claude Code (2.1.346)

| Item | Status |
|---|---|
| How to connect over MCP | `claude mcp add -s user --transport http ...` or `.mcp.json` (`type: http`, `headers` with `${VAR}`). Verified |
| Where local Skills go | `.claude/skills/<name>/SKILL.md` (project) or `~/.claude/skills/`. The four Bootstrap Skills were listed by the agent. Verified for the project directory |
| Skills Extension support | No (protocol 2025-11-25, no extension declared) |
| Fallback via the server's own tools | Works: `server_capabilities`, `context_resolve`, `skill_get`, `prerequisite_ack` |
| Initialization at startup | No automatic call. The agent calls `context_resolve` when the Bootstrap Skill or the prompt says so |
| Pre-tool-use hooks | PreToolUse hook verified: `Bash` was denied while a required prerequisite was pending; the agent read it with `skill_get`, called `prerequisite_ack` with the hook's `context_id`, and the retried call ran |

Without `-s user`, `claude mcp add` registers the server for the current directory only (local scope).

### Codex (codex-cli 0.177.3)

| Item | Status |
|---|---|
| How to connect over MCP | `mcp_servers.<name>.url` and `bearer_token_env_var` in `config.toml` (or `codex mcp add --url ... --bearer-token-env-var ...`). Verified |
| Where local Skills go | Not checked |
| Skills Extension support | No (protocol 2025-06-18, no extension declared) |
| Fallback via the server's own tools | Works: `server_capabilities`, `context_resolve`, `skill_get` |
| Tool approval | Codex asks for approval before calling tools without annotations, and `codex exec` rejects those calls. With the `readOnlyHint` / `destructiveHint` annotations added after v0.6.0 the calls run without approval. For older servers set `mcp_servers.<name>.default_tools_approval_mode = "approve"` |
| Initialization at startup / hooks | Not checked |

### Hermes (hermes-agent 0.23.4)

| Item | Status |
|---|---|
| How to connect over MCP | `mcp_servers.<name>` with `url` and `headers` in `config.yaml`. `${VAR}` in headers is resolved from the profile's `.env` or a secret source, **not from the shell environment**; `hermes mcp test` does read the shell environment, so it can succeed while the agent fails to connect. Verified |
| Where local Skills go | `skills/<category>/<name>/SKILL.md` in the profile (default profile `~/.hermes/skills/`). The four Bootstrap Skills appeared in `skills_list`. Verified with a separate profile |
| Skills Extension support | No (protocol 2025-11-25, no extension declared) |
| Fallback via the server's own tools | Works: `server_capabilities`, `context_resolve` |
| Initialization at startup / hooks | Not checked |

### Pi (1.10.0)

| Item | Status |
|---|---|
| How to connect over MCP | `pi mcp add <name> --url ... --bearer-token-env-var ...` (`~/.pi/agent/mcp.json`, or `.pi/mcp.json` with `-l`; project files are read only in trusted projects or with `-a`). Verified |
| Where local Skills go | `.pi/skills/` (project). The four Bootstrap Skills were listed together with the global ones. Verified |
| Skills Extension support | No (protocol 2025-11-25, no extension declared) |
| Fallback via the server's own tools | Works: `server_capabilities`, `context_resolve` |
| Initialization at startup / hooks | Not checked |

### Kiro (kiro-cli 3.6.2)

| Item | Status |
|---|---|
| How to connect over MCP | Workspace `.kiro/settings/mcp.json` or `kiro-cli mcp add`. Not verified (not logged in on the test machine) |
| Where local Skills go | Earlier documents say `.kiro/skills/`. Not verified |
| Everything else | Not verified |

## 6. Small local LLMs

- A reader sees only the 40 read tools. If that is still too many, instruct the agent through a Bootstrap Skill to use only `context_resolve` → `skill_get` → `skill_resolve_for_tool` → `prerequisite_ack` → `experience_register`.
- Results include reasons (`reasons`, `matched_terms`) and next steps (`next`) to make decisions easier.
- **The accuracy of Skill search, tool selection and the Context Resolver with small local LLMs is not verified** ([TEST_REPORT.md](TEST_REPORT.md)).

## 7. Verification steps

Check the following with each agent (done for Claude Code, Codex, Hermes and Pi on 2026-12-14; not for Kiro) and record the results in this document and in TEST_REPORT.md.

1. Agent name and version, and the URL of the official documentation consulted
2. `server_capabilities` can be called
3. The `context_resolve` → `skill_get` flow is used naturally
4. Published Skills are visible through the Skills Extension (if supported)
5. `skill_resolve_for_tool` can be called from a pre-tool-use hook (if any)
6. A reader token does not see write tools
