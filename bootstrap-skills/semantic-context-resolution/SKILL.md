---
name: semantic-context-resolution
description: Get the policies, prerequisites, skills, articles, and graph-based related knowledge for a task from skill-wiki-mcp, with reasons and paths. Use at the start of a task, especially one that spans several technologies.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Resolve context with the knowledge graph

## Steps
1. Call `context_resolve` with `task`, `project` (or `workspace`), and
   `environment` (e.g. `["Ubuntu 24.04", "Jetson Orin"]`).
2. Follow `policies` and complete `prerequisites` first. These come from
   explicit rules. Record prerequisites with `prerequisite_ack`.
3. Read `graph.related`: each item has a `reason`, a `path`, and `sources`.
   Skills or articles marked `graph:` were found through relations.
4. Read `warnings` and `graph.compatibility`. A `conflicts with` line means
   the environment may not work; check the fact with `graph_explain`.
5. Fetch only what you need with `skill_get` or `wiki_read`.
6. If results are too broad, set `graph_depth` to 1 or `graph` to false.

## Rules
- Graph relations are advice. They never allow an action, and they never
  replace a policy. Unknown means "not allowed" until a policy says otherwise.
- If `blocked` is true, stop and tell the user.
