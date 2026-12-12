---
name: skill-wiki-ingest
description: Discover local Agent Skills across .agents/skills, .claude/skills, .kiro/skills, .pi/skills, register them into skill-wiki-mcp, and synthesize them into the LLM Wiki.
metadata:
  service: skill-wiki-mcp
  version: "1.1"
---

# Skill Wiki Ingestion Workflow

Use this skill when asked to collect, register, or Wiki-fy Agent Skills from a project into `skill-wiki-mcp`.

## 1. Discover Local Skills
Recursively scan the target workspace for `SKILL.md` under:
- `.agents/skills/`
- `.agent/skills/`
- `.claude/skills/`
- `.kiro/skills/`
- `.pi/skills/`
- Any user-specified skills directory

For each discovered skill directory, collect `SKILL.md` and all relative files under `scripts/`, `references/`, `assets/`, and `templates/` (do not follow symlinks or include secrets/private keys).

## 2. Register Raw Skills
Call `skill_register` for each discovered skill with:
- `project`: current project name (`workspace` too, if the project is new)
- `name`, `description` (taken from the SKILL.md frontmatter when omitted)
- `type` (`knowledge`, `procedure`, `troubleshooting`, ...), `domains` (see `domain_list`), `tags`, `required_tools`
- `source_agent`: your agent name (`hermes`, `pi`, `kiro`, etc.)
- `source_path`: relative path where `SKILL.md` was found
- `files`: array of `{path, content, encoding}`

If `already_registered: true` is returned, skip re-uploading. If content changed, call `skill_update` with the current `revision`.

## 3. Synthesize into the LLM Wiki (Transactional)
1. Call `ingest_begin` with the registered `skill_ids` (all from one workspace). Read the returned `schema_md` (`SCHEMA.md`).
2. Call `ingest_context` to read the target skills and existing related Wiki articles.
3. Extract technical knowledge, workflows, constraints, and dependencies across skills (never just copy `SKILL.md`).
4. Stage new or updated articles using `wiki_create` / `wiki_update` with `ingest_id` and `expected_revision`, always citing `source_refs: [{skill_id, skill_version}]`.
5. If contradictions exist between skills, report them in `conflicts_detected` on `ingest_commit` instead of silently overwriting.
6. Call `ingest_commit` to persist atomically. If interrupted or unable to complete, call `ingest_abort`.
7. After an interruption, `ingest_status` shows the session state and the staged article slugs.
