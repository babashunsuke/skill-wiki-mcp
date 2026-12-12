---
name: skill-wiki-experience
description: After a task, record what you learned (failures, fixes, version issues, test results, useful parameters) in skill-wiki-mcp so other agents can reuse it. Use at the end of a task or after an unexpected result.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Record an experience

## When
- A procedure failed, or needed a fix or workaround.
- A tool, version, or environment behaved differently than a skill said.
- You found a parameter, setting, or test result worth keeping.

## Steps
1. Call `experience_search` with a short `query` first. Do not add duplicates.
2. Call `experience_register` with:
   - `context_id` (sets the workspace, project, and domains),
   - `kind`: `success`, `failure`, `fix`, `test-result`, `config`, `parameter`,
     `hardware-note`, `version-issue`, `tool-usage`, or `improvement`,
   - `title` (one line), `content` (what you did, what happened, what worked),
   - `environment` (e.g. `{"os": "ubuntu-24.04"}`), `related_skill_ids`.
3. The experience is saved as `unverified`. A reviewer checks it later.

## Rules
- Never include passwords, tokens, keys, or customer data. Secrets are refused.
- Record facts you saw. Mark guesses as guesses.
- Do not edit skills or policies directly because of one experience.
