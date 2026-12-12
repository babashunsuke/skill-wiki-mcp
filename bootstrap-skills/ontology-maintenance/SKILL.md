---
name: ontology-maintenance
description: Propose, review, and publish ontology changes in skill-wiki-mcp (new or deprecated classes and properties, synonyms, entity merges), and check data quality. Use for ontology governance or when validation reports issues.
metadata:
  service: skill-wiki-mcp
  version: "1.0"
---

# Maintain the ontology

## Propose (contributor)
1. Check existing terms first (`ontology_list_classes`, `ontology_list_properties`).
2. Check the draft: `ontology_validate` with `kind` and `payload`. Read warnings
   about similar terms; reuse them if they fit.
3. Call `ontology_propose` with `kind`, `payload`, and a `rationale`
   (why existing terms are not enough). Kinds: `add_class`, `update_class`,
   `deprecate_class`, `add_property`, `update_property`, `deprecate_property`,
   `merge_entities`, `add_synonym`.
4. For a deprecation, give `replaced_by`. Set `migrate: true` to move existing
   data to the replacement on publish. Check impact first:
   `ontology_validate` with `term`.

## Review (reviewer) and publish (publisher)
- `ontology_list_proposals`, then `ontology_review` (`approve` / `reject`).
  Schema changes need a grant on all workspaces. You cannot review your own.
- Approved schema changes are drafts until `ontology_publish`.
  Use `dry_run: true` first. `rollback_to` restores an earlier version.

## Quality checks
- `ontology_validate` with `workspace` lists domain/range violations, cycles,
  contradictions (compatible and conflicting at once), and duplicate entities.
- Validation is not access control.
