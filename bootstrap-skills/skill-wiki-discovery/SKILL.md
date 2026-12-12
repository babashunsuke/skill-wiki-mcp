---
name: skill-wiki-discovery
description: Find and fetch Agent Skills and wiki knowledge from skill-wiki-mcp a little at a time. Use when you need a procedure, know-how, or a skill you do not have locally.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Find skills in skill-wiki-mcp

## Steps
1. For a task, call `skill_resolve` with `task` (plain words, Japanese or English).
   It returns skills with `reasons` and a `uri`. If you know the field, add `domains`.
2. Need more control? Call `skill_search` with `query` and filters
   (`workspace`, `project`, `domains`, `type`, `tags`, `mcp_server`).
   Call `domain_list` to see the domain tree.
3. Read only what you need:
   - `skill_get` with `skill_id` (or `resources/read` of `skill://{project}/{slug}/SKILL.md`).
   - `skill_read_file` only for a file the skill tells you to use.
   - `wiki_search` / `wiki_read` for knowledge merged from many skills.
4. Clients with the MCP Skills Extension can also use `skills/list` and `skills/get`.
   Those show published skills only.

## Rules
- Do not load many skills at once. Start with the top 1 to 3.
- A skill with `publish_status` other than `published` is a draft. Say so if you use it.
- Review scripts before you run them. Follow your environment's approval rules.
- For a real task, prefer `context_resolve`. It also returns policies (skill `skill-wiki-context`).
