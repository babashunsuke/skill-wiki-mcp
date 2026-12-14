# ONTOLOGY_DESIGN.md — ontology design

Target: `feat/ontology-graph` (migration 004)

## 1. Purpose and scope

Make it possible to describe knowledge such as Skills, wiki articles, experiences and MCP tools in terms of **kinds (classes)** and **relations (properties)**.
Existing features are not rebuilt; this is layered on top of them.

| Standard | How it is used here | Status |
|---|---|---|
| RDF 1.1 | Internal data is held as S-P-O and imported / exported as Turtle | Implemented (Turtle is a subset; see below) |
| RDFS | `rdfs:Class`, `rdfs:subClassOf`, `rdfs:domain` / `rdfs:range`, `rdfs:label` (ja/en) | Implemented |
| SKOS | Knowledge domains are exported as `skos:ConceptScheme` / `skos:Concept` (`prefLabel` ja/en, `altLabel`, `broader`, `related`) | Implemented (export only; SKOS import is not implemented) |
| OWL 2 | `owl:SymmetricProperty`, `owl:TransitiveProperty`, `owl:IrreflexiveProperty`, `owl:inverseOf`, `owl:deprecated` | Partly implemented. Inference is a subset of OWL 2 RL rules (`prp-symp`, `prp-trp`, `prp-inv1/2`) |
| SHACL | Checks for domain / range / literal kind / irreflexivity / acyclicity / contradiction | **SHACL-like checks**. Not a SHACL processor |
| SPARQL | Joins of triple patterns (BGP) only | **Not SPARQL**. No OPTIONAL / UNION / FILTER / property paths |
| PROV-O | Reuses `prov:Entity` / `prov:Activity` / `prov:Agent` / `prov:Plan`. Exported provenance uses `prov:wasDerivedFrom`, `prov:generatedAtTime`, `prov:wasAttributedTo` | Implemented |

**Full conformance to OWL / SHACL / SPARQL is not claimed.** What is implemented is listed in the table above.

## 2. Namespaces

| Prefix | IRI | Use |
|---|---|---|
| `swo:` | `urn:skill-wiki:onto:` | This service's vocabulary |
| `prov:` | `http://www.w3.org/ns/prov#` | Provenance (reusing the standard) |
| `dcterms:` | `http://purl.org/dc/terms/` | `isPartOf`, `isReplacedBy` |
| `skos:` | `http://www.w3.org/2004/02/skos/core#` | Domains, aliases |
| Domain | `urn:skill-wiki:domain:<existing domain ID>` | Existing IDs are used as is |
| Entity | `urn:skill-wiki:ws:<workspace>:e:<key>` | Individuals per workspace |

Terms from standard vocabularies (`external = 1`) cannot be changed (`update_*` is rejected). Turtle export does not redefine them; it emits only `rdfs:isDefinedBy`.

## 3. Keep classes and instances apart

- **Classes** (`onto_classes`) are a vocabulary shared by all workspaces. They contain no data.
- **Instances** (`graph_entities`) are individuals belonging to a workspace. Each has exactly one class.
- Adding or changing classes goes through governance (§6). Agents can propose individuals.

## 4. Do not confuse the classification hierarchy with class inheritance

| Hierarchy | Meaning | Stored in | Use |
|---|---|---|---|
| `rdfs:subClassOf` | "A is a kind of B" (a Framework is a kind of Software) | `onto_subclass` | domain/range checks, class-filtered search |
| `skos:broader` | "A falls under the field B" (gstreamer is under video-processing) | `domains.parent_id` | Classifying and filtering Skills / wiki articles |

The two live in different tables and different APIs. Knowledge domains are not made into classes.

## 5. Initial ontology

### Classes (`rdfs:subClassOf`)

```
prov:Entity
├── prov:Plan
│   └── swo:Skill ── swo:Workflow / swo:Policy / swo:Prerequisite
├── swo:Experience
├── swo:WikiArticle
└── swo:Source
prov:Activity, prov:Agent
swo:Technology
├── swo:Software
│   ├── swo:Framework
│   └── swo:MCPServer
├── swo:Platform
└── swo:Hardware
swo:Task, swo:MCPTool, swo:Failure, swo:Solution, swo:Project
```

Skill type → class: `policy` → `swo:Policy`, `prerequisite` → `swo:Prerequisite`, `workflow` → `swo:Workflow`, anything else → `swo:Skill`.

### Properties

| ID | Characteristics | range | Notes |
|---|---|---|---|
| `swo:uses` | irreflexive | `swo:Technology` | |
| `swo:requires` | transitive, irreflexive, acyclic | | |
| `swo:dependsOn` | transitive, irreflexive, acyclic | | Mirrors `skill_relations.depends_on` |
| `swo:implements` / `swo:supports` | irreflexive | | |
| `swo:runsOn` / `swo:verifiedOn` | irreflexive | `swo:Technology` | |
| `swo:compatibleWith` | symmetric, irreflexive | | |
| `swo:conflictsWith` | symmetric, irreflexive | | Reported as a contradiction when it holds together with `compatibleWith` |
| `swo:governedBy` | irreflexive | `swo:Policy` | **For display and search. Never used for authorization** |
| `swo:requiresBefore` | irreflexive | `swo:Prerequisite` | For display and search |
| `swo:solves` | irreflexive | `swo:Failure` | |
| `prov:wasDerivedFrom` | irreflexive | | Wiki → source Skill |
| `dcterms:isPartOf` | transitive, irreflexive, acyclic | | Skill → Project, Tool → Server |
| `swo:relatedTo` | symmetric | | Weak relation when no specific one applies |
| `swo:supersedes` | irreflexive, acyclic | | |
| `swo:about` | irreflexive | | Subject of an experience / article |
| `swo:version` | datatype (`xsd:string`) | | |

"Acyclic" is not an OWL axiom but a constraint of this service. Facts that would create a cycle are rejected when proposed.

## 6. Governance

```
proposal (contributor) ──► review (reviewer) ──► publish (publisher) ──► new version
ontology_propose            ontology_review         ontology_publish
                            approval = draft        snapshot saved
```

- Kinds: `add_class` / `update_class` / `deprecate_class` / `add_property` / `update_property` / `deprecate_property` (schema), `merge_entities` / `add_synonym` (individuals).
- **Schema changes affect every workspace, so reviewing and publishing them requires permission on the `*` workspace.** Individual proposals are approved by a reviewer of that workspace and take effect on approval.
- Checked at proposal time: CURIE form, existence, existence of parents / domain / range / inverse property, `subClassOf` cycles.
- **Reuse of existing definitions is encouraged.** A warning is returned when the ID or a label (ja/en) matches an existing term. Schema changes require a `rationale` (why the existing terms are not enough).
- You cannot approve your own proposal (except admin).
- **Approved but unpublished = draft.** It is not in the schema. `ontology_publish` applies drafts in approval order, validates the resulting schema, then saves a snapshot in `onto_versions`.
- **Deprecation and migration:** give `deprecate_*` a `replaced_by`. With `migrate: true`, publishing rewrites existing facts and individuals to the replacement.
- **Impact analysis:** `term` in `ontology_validate` returns the number of individuals and facts using it (only those visible to the caller), subclasses, referencing properties and related open proposals.
- **Rollback:** `rollback_to` restores a past snapshot as a new version. Terms added later are deprecated rather than deleted (so existing facts do not lose their references). Facts are not rewritten.

## 7. Inference

- The `ontology.Reasoner` interface. The built-in `RuleReasoner` (named `builtin-owl2rl-subset`) applies symmetric, transitive and inverse rules to a fixed point, up to 20,000 results.
- Only **approved, explicit facts within their validity period** are premises. Proposed facts and chains of inferred results are not used (chaining inferred results happens only inside the fixed-point computation).
- Inferred results are stored with `graph_facts.inferred = 1`, with `rule` and `justification_json` (IDs of the premise facts).
- Inference never creates self-loops for irreflexive properties (validation reports them).
- Recomputed after: fact reviews, entity merges, system graph syncs, ontology publishes.
- An external reasoner can be plugged in by implementing `Reasoner`.

## 8. Validation (SHACL-like)

`ontology.ValidateSchema` and `ontology.ValidateFacts`:

| Code | Meaning |
|---|---|
| `unknown_property` / `unknown_parent` / `unknown_domain` / `unknown_range` / `unknown_inverse` | Undefined vocabulary |
| `domain_violation` / `range_violation` | Subject or object class does not fit (subclasses allowed) |
| `literal_expected` / `resource_expected` | Datatype and object properties mixed up |
| `irreflexive` | Self-reference |
| `cycle` / `subclass_cycle` | Cycle in an acyclic property or in the class hierarchy |
| `contradiction` | `compatibleWith` and `conflictsWith` both hold |
| `deprecated_property` | Use of a deprecated term (the replacement is suggested) |
| `dangling_subject` / `dangling_object` | Missing referent |

**Validation checks data quality; it is not access control.**
