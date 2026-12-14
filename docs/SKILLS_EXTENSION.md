# SKILLS_EXTENSION (SEP-2640 support)

## Target specification

| Item | Value |
|---|---|
| Extension ID | `io.modelcontextprotocol/skills` |
| SEP | SEP-2640 (Final) |
| Spec text | modelcontextprotocol/ext-skills `specification/beta/skills.mdx`, `schema/beta/schema.ts` |
| Base protocol | `2026-07-28` |
| SDK | `github.com/modelcontextprotocol/go-sdk` v1.9.1 (no Skills Extension support) |

Checked on 2026-12-12. The spec is Beta and may change. If it does, review `internal/mcpserver/sep2640.go`.

## Implementation

The `initialize` response declares the extension `io.modelcontextprotocol/skills` with `{"directoryRead": true}`.

| Method | Behavior |
|---|---|
| `skills/list` | Paging by `cursor` (50 per page), `nextCursor` |
| `skills/get` | One Skill by `uri` (`skill://{project}/{slug}/SKILL.md`) |
| `resources/directory/read` | Directory listing inside a Skill. Directories have `mimeType: "inode/directory"` and no trailing `/` in the URI |
| `resources/read` | Standard resource read (`skill://` template) |

Results carry the required `resultType: "complete"`, `ttlMs` (60000) and `cacheScope`. `cacheScope` is `"private"`: results depend on the caller's permissions, so they must not be reused from a shared cache.

Shape of a Skill entry:

```json
{
  "uri": "skill://camera/yocto-gstreamer-build/SKILL.md",
  "frontmatter": { "name": "yocto-gstreamer-build", "description": "...", "metadata": {"...": "..."} },
  "resources": [
    { "uri": "skill://camera/yocto-gstreamer-build/SKILL.md", "digest": "sha256:<64 hex>", "size": 123 },
    { "uri": "skill://camera/yocto-gstreamer-build/references/layers.md", "digest": "sha256:<64 hex>", "size": 17 }
  ]
}
```

- `frontmatter` is the SKILL.md YAML as is (converted to JSON types).
- **Only published Skills the caller can read** are delivered. Drafts and policies pending approval are not.
- The version delivered is `published_version`. After a Skill is updated, standard clients keep seeing the old version until it is published again (the same goes for `resources/read`).
- Skills that do not meet the spec's requirements (last path segment of the URI = `frontmatter.name`, a `description`, at most 512 resources, at most 16 MiB) are left out of the entries. `skill_publish` validates the Agent Skills format at publish time, so this normally does not happen.
- A missing Skill, a hidden Skill and an invalid URI all return `-32602` (Invalid params). Hidden and nonexistent Skills are not distinguished.

## Relation to this service's own extensions

Workspaces, knowledge domains, Skill types, policies, prerequisites, tool associations and context are **not part of the standard**. They are provided by this server's own MCP tools (`context_resolve` and others), and the standard messages are not extended. Standard clients can use published Skills through the Skills Extension alone; other features require calling the server's own tools.

## Not supported / not verified

- Change notifications (`notifications/...`): not implemented, because the spec does not define them.
- Following changes from the spec's Beta to Final: not verified.
- Use of the Skills Extension from real clients: as of 2026-12-14, Claude Code 2.1.346, Codex 0.177.3, Hermes 0.23.4 and Pi 1.10.0 neither declare the extension in `initialize` nor call `skills/list` / `skills/get`; they use the server's own tools (`skill_list`, `skill_get`). Kiro is **not verified**. So use through the extension by a real client is still **not verified** ([AGENT_INTEGRATION.md](AGENT_INTEGRATION.md)). Tests use hand-written JSON-RPC calls.
