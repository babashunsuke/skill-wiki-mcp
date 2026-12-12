---
name: knowledge-graph-query
description: Query the skill-wiki-mcp knowledge graph - find entities, follow dependencies and compatibility, find paths, and explain inferred facts with their sources. Use when a question is about how technologies, skills, tools, or failures relate.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Query the knowledge graph

## Steps
1. `graph_search` with a name or synonym. Use `classes` to narrow
   (e.g. `["swo:Technology"]`; subclasses are included).
2. `graph_get_entity` to see facts with status, verification, source, and conditions.
3. `graph_get_neighbors` with `depth` 1–2 and `predicates`
   (e.g. `["swo:dependsOn"]`) to follow relations. Keep depth small.
4. `graph_find_path` to see how two entities connect.
5. `graph_query` for patterns, e.g.
   `[{"s":"?x","p":"swo:conflictsWith","o":"<entity id>"}]`.
6. `graph_explain` on any fact before relying on it, especially `inferred` ones.

## Rules
- Prefer `approved` and `verified` facts. Say so when a fact is unverified,
  inferred, or has conditions (versions, hardware).
- Results only include workspaces you can read. Missing data is not proof
  that something is false (open world).
- `graph_query` is a small pattern language, not SPARQL.
