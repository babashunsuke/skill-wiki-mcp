---
name: skill-wiki-search
description: Search and retrieve Agent Skills and synthesized Wiki knowledge from skill-wiki-mcp using progressive disclosure.
---

# Skill Wiki Search & Reuse

Use this skill to find existing Agent Skills or cross-project Wiki knowledge before reinventing procedures.

## Progressive Disclosure Rules
1. Start with `skill_search` or `wiki_search` using keywords, natural-language task goals, `project`, `category`, `tags`, or `required_tool`.
2. Inspect the returned summaries, `required_tools`, `publish_status`, and `related_wiki` references.
3. Only fetch full content for relevant items:
   - Call `skill_get` (or read `skill://{project}/{slug}/SKILL.md`) for the specific skill you need.
   - Call `wiki_read` (or read `wiki://article/{slug}`) for synthesized guidance.
   - Call `skill_read_file` only for specific `scripts/` or `references/` files you actually need.
4. Never automatically execute scripts fetched from untrusted skills without reviewing them and respecting your environment's approval rules.
