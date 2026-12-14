# AGENT_INTEGRATION

> **Verification status:** Apart from the Claude Code MCP connection (§5), **nothing in this document has been tested with a real agent (not verified)**. The agents' versions and official documentation were also not checked when this was written (2026-12-12). Do not fill in the "to be confirmed" items by guesswork; add them once confirmed.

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

For ordinary agents, four are enough: `skill-wiki-context`, `skill-wiki-discovery`, `skill-wiki-tool-preparation` and `skill-wiki-experience`. Give `skill-wiki-ingest` and `skill-wiki-maintenance` only to the agent in charge of administration. If much of the work spans several technologies, add `semantic-context-resolution` and `knowledge-graph-query`. `ontology-discovery`, `ontology-ingest` and `ontology-maintenance` are for whoever curates the graph (none of these combinations has been **verified** with a real agent). The same Skills are also registered in the server's `skill-wiki` project, so updates can be fetched with `skill_get`.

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

## 5. Per agent

### Hermes

| Item | Status |
|---|---|
| How to connect over MCP | To be confirmed (not verified) |
| Where local Skills go | To be confirmed (not verified) |
| Skills Extension support | Not in the ext-skills list of supporting clients (as of 2026-12-12). Not verified |
| Fallback via the server's own tools | Should work as in §3. Not verified |
| Initialization at startup | To be confirmed (not verified) |
| Pre-tool-use hooks | To be confirmed (not verified) |
| Fetching and placing related files | Fetch with `skill_read_file` and save locally. Not verified |

### Pi

| Item | Status |
|---|---|
| How to connect over MCP | To be confirmed (not verified) |
| Where local Skills go | Earlier documents say `.pi/skills/`. To be confirmed (not verified) |
| Skills Extension support | Not in the ext-skills list of supporting clients (as of 2026-12-12). Not verified |
| Fallback via the server's own tools | Should work as in §3. Not verified |
| Initialization at startup | To be confirmed (not verified) |
| Pre-tool-use hooks | To be confirmed (not verified) |
| Fetching and placing related files | Fetch with `skill_read_file` and save locally. Not verified |

### Kiro

| Item | Status |
|---|---|
| How to connect over MCP | To be confirmed (not verified) |
| Where local Skills go | Earlier documents say `.kiro/skills/`. To be confirmed (not verified) |
| Skills Extension support | The ext-skills list of supporting clients does not mention support (as of 2026-12-12). Not verified |
| Fallback via the server's own tools | Should work as in §3. Not verified |
| Initialization at startup | To be confirmed (not verified) |
| Pre-tool-use hooks | To be confirmed (not verified) |
| Fetching and placing related files | Fetch with `skill_read_file` and save locally. Not verified |

### Claude Code / Codex

The ext-skills list of supporting clients does not mention Skills Extension support for Claude Code (as of 2026-12-12). Check the official documentation for where Skills go and how hooks work.

- **The Claude Code MCP connection is confirmed** (2026-12-13). Registered with `claude mcp add -s user --transport http skill-wiki http://<host>:<port>/mcp --header "Authorization: Bearer <token>"`; tool calls (list, register, search, publish) worked. Without `-s user`, the server is registered for that directory only (local scope).
- Bootstrap Skill placement, initialization at startup and pre-tool-use hooks are not verified.
- Codex is not verified.

## 6. Small local LLMs

- A reader sees only the 40 read tools. If that is still too many, instruct the agent through a Bootstrap Skill to use only `context_resolve` → `skill_get` → `skill_resolve_for_tool` → `prerequisite_ack` → `experience_register`.
- Results include reasons (`reasons`, `matched_terms`) and next steps (`next`) to make decisions easier.
- **The accuracy of Skill search, tool selection and the Context Resolver with small local LLMs is not verified** ([TEST_REPORT.md](TEST_REPORT.md)).

## 7. Verification steps (not done)

Check the following with each agent and record the results in this document and in TEST_REPORT.md.

1. Agent name and version, and the URL of the official documentation consulted
2. `server_capabilities` can be called
3. The `context_resolve` → `skill_get` flow is used naturally
4. Published Skills are visible through the Skills Extension (if supported)
5. `skill_resolve_for_tool` can be called from a pre-tool-use hook (if any)
6. A reader token does not see write tools
