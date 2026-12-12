---
name: ontology-discovery
description: Find the right ontology class or property in skill-wiki-mcp before describing knowledge as a graph. Use when you need to say what kind of thing something is (technology, skill, failure, tool) or how two things relate.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Discover the ontology

## When
- Before you propose facts with `graph_propose_facts`.
- When you are unsure which class or relation fits.

## Steps
1. Call `ontology_list_classes` with `query` (Japanese or English), or with
   `parent` (e.g. `swo:Technology`) to see a branch of the hierarchy.
2. Call `ontology_list_properties` with `for_class` set to the subject's class.
   Read `domain`, `range`, and the characteristics (symmetric, transitive).
3. Pick the most specific existing term that is true. Prefer reuse.
4. Only if nothing fits, follow the `ontology-maintenance` skill to propose a term.

## Rules
- A class says what a thing *is* (`rdfs:subClassOf`). A knowledge domain is a
  *category* (`skos:broader`). Do not use one for the other.
- Skills are things too: a skill can `swo:uses` a technology.
- `swo:governedBy` and `swo:requiresBefore` are for display and search. They
  never allow or forbid anything. Policies come from `context_resolve`.
