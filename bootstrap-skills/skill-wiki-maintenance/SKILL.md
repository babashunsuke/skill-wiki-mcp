---
name: skill-wiki-maintenance
description: Keep the skill-wiki-mcp knowledge base healthy - lint the wiki, resolve conflicts, classify skills into domains, link dependencies, and turn verified experiences into skill or wiki updates. Use for maintainer and reviewer work.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Maintain the wiki and skills

Needs editor rights or higher. Review work needs the reviewer role.

## Wiki health
1. `wiki_lint` finds broken links, missing sources, open conflicts, and stale skill versions.
2. For stale articles, re-ingest the changed skills (skill `skill-wiki-ingest`).
3. Check changes with `wiki_history`.

## Classification
1. `domain_list` shows the tree. `domain_suggest` proposes domains for a text.
2. `skill_classify` sets `type`, `domains`, `applies_to`, `tool_bindings`,
   `depends_on`, `related`, `conflicts_with`, and `supersedes`.
3. Merge duplicate domains with `domain_merge` (the old ID stays as an alias).
4. `skill_dependencies` shows the dependency tree. Cycles are rejected.

## Experiences into knowledge
1. `experience_search` with `status: ["unverified"]`. Reviewers use `experience_review`
   to mark each one `verified` or `rejected`.
2. For verified ones, draft a change: `skill_update` (a new version) or a new skill with
   `skill_register` and `origin_type: "wiki_generated"` (saved as a draft).
3. Then mark the experience `incorporated`.

## Policies and publishing
- Policies and prerequisites take effect only after `skill_review` approves them.
- `skill_publish` (publisher role) checks the Agent Skills format before publishing.
- Never overwrite an original skill. Always add a new version.
