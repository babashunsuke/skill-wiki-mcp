---
name: ontology-ingest
description: Turn a wiki article, skill, experience, or document into knowledge-graph facts with sources in skill-wiki-mcp. Use when ingesting knowledge or after writing a wiki article.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Ingest knowledge into the graph

You (the agent) extract facts. The server checks them; it does not extract.

## Steps
1. Read the source (`wiki_read`, `skill_get`, `experience_get`). Note its ID and version.
2. List candidate things: technologies, versions, hardware, tools, failures, fixes.
3. For each, call `graph_search` to reuse an existing entity (synonyms count).
4. Choose classes and properties (skill `ontology-discovery`).
5. Write facts as subject – property – object. One claim per fact.
6. Add provenance to every fact:
   `source_kind` (wiki, skill, experience), `source_id`, `source_version`,
   `evidence` (a short quote or section name), and when it matters
   `conditions`, `software_versions`, `hardware`, `valid_from` / `valid_to`.
7. Call `graph_propose_facts` (at most 200 facts per call).
8. Read the result. For `rejected` facts, fix them using the reason
   (wrong property, wrong class, cycle) and send them again.
9. For `possible_duplicates`, do not create more entities; propose a merge
   (`ontology_propose`, kind `merge_entities`) if they are the same thing.
10. If a needed term is missing, propose it (skill `ontology-maintenance`).
11. Tell the user that the facts wait for a reviewer (`graph_review_facts`).
12. Do not review your own facts.

## Rules
- Only state what the source says. Put guesses in no fact.
- Never put secrets, tokens, or customer data into labels or evidence.
- Facts stay in one workspace; you cannot link entities across workspaces.
