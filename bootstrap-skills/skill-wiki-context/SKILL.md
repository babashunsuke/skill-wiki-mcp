---
name: skill-wiki-context
description: Start every task by asking skill-wiki-mcp which policies, prerequisites, skills, wiki articles, and past experiences apply. Use at the start of a task and when the goal changes.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Resolve the context for a task

## At the start of a task
1. Call `context_resolve` with:
   - `task`: what you are about to do, in one or two sentences.
   - `project` (and `workspace` if you know it).
   - `domains` if you know them; otherwise read `suggested_domains` in the answer.
   - `agent`: your agent name. `environment`: e.g. `["ubuntu-24.04"]`.
2. Keep the returned `context_id`. Pass it to later calls.
3. Read the answer in this order:
   1. `blocked`: if true, stop. Tell the user the `block_reasons`. Do not work around them.
   2. `policies`: rules you must follow. Read each one with `skill_get`.
   3. `prerequisites`: things to do first. Do them, then call `prerequisite_ack`
      with `status: "completed"` (skill `skill-wiki-tool-preparation`).
   4. `skills`, `wiki`: read only those you need.
   5. `experiences`: past results. `trust` says if a reviewer checked them.
   6. `warnings`: tell the user about anything relevant.

## When the goal changes
Call `context_resolve` again with the same `context_id` and the new `task`.

## Rules
- Policies and required prerequisites are never cut by `max_results`.
- Workspaces are separate. Do not copy knowledge from one workspace into another.
- Context expires after about 2 hours. Then resolve again.
