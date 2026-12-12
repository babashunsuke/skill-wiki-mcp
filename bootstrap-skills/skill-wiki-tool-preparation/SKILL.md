---
name: skill-wiki-tool-preparation
description: Before calling a tool on another MCP server (for example edge-diagnostic, Azure DevOps), check the prerequisites and policies bound to that tool in skill-wiki-mcp and record that you completed them.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Prepare before using another MCP tool

## Steps
1. Call `skill_resolve_for_tool` with:
   - `context_id` from `context_resolve`,
   - `server` (the MCP server name), `tool`, and `operation` (`read`, `write`, or `delete`).
2. If `ready` is true, go ahead.
3. If `ready` is false, for each item in `prerequisites`:
   1. Read it with `skill_get`.
   2. Call `prerequisite_ack` with `status: "retrieved"` once you have read it.
   3. Do what it requires.
   4. Call `prerequisite_ack` with `status: "completed"` and short `evidence`.
4. Call `skill_resolve_for_tool` again. Continue only when `ready` is true.
5. Follow every item in `policies`. Use `skills` as how-to guides.

## Rules
- `missing` lists what is still needed. Tell the user if you cannot complete it.
- A prerequisite changed to a new version shows `stale`. Read and complete it again.
- This check is advisory. The server cannot stop the call, so you must not skip it.
