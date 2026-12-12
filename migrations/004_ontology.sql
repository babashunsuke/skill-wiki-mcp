-- Migration 004: ontology (RDFS/OWL-style schema), SKOS labels for domains,
-- and a per-workspace knowledge graph with provenance. Additive only.

-- SKOS: domains become skos:Concept in one concept scheme. The domain ID is
-- kept as the concept's local name; name stays the default prefLabel.
ALTER TABLE domains ADD COLUMN label_en TEXT NOT NULL DEFAULT '';
ALTER TABLE domains ADD COLUMN label_ja TEXT NOT NULL DEFAULT '';

-- Ontology classes (rdfs:Class / owl:Class). The schema is global: it holds
-- vocabulary only, never workspace data.
CREATE TABLE IF NOT EXISTS onto_classes (
    id TEXT PRIMARY KEY,               -- CURIE, e.g. 'swo:Technology', 'prov:Entity'
    iri TEXT NOT NULL UNIQUE,
    label_en TEXT NOT NULL DEFAULT '',
    label_ja TEXT NOT NULL DEFAULT '',
    comment TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'approved', -- approved | deprecated
    replaced_by TEXT NOT NULL DEFAULT '',
    external INTEGER NOT NULL DEFAULT 0,     -- 1: reused from a standard vocabulary
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- rdfs:subClassOf (multiple inheritance allowed; cycles are rejected).
CREATE TABLE IF NOT EXISTS onto_subclass (
    class_id TEXT NOT NULL REFERENCES onto_classes(id) ON DELETE CASCADE,
    parent_id TEXT NOT NULL REFERENCES onto_classes(id) ON DELETE CASCADE,
    PRIMARY KEY (class_id, parent_id)
);

-- Properties (owl:ObjectProperty / owl:DatatypeProperty).
CREATE TABLE IF NOT EXISTS onto_properties (
    id TEXT PRIMARY KEY,               -- CURIE, e.g. 'swo:dependsOn', 'prov:wasDerivedFrom'
    iri TEXT NOT NULL UNIQUE,
    label_en TEXT NOT NULL DEFAULT '',
    label_ja TEXT NOT NULL DEFAULT '',
    comment TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT 'object',     -- object | datatype
    domain_id TEXT NOT NULL DEFAULT '',      -- '' = any
    range_id TEXT NOT NULL DEFAULT '',       -- class CURIE, or xsd datatype for datatype properties
    symmetric INTEGER NOT NULL DEFAULT 0,
    transitive INTEGER NOT NULL DEFAULT 0,
    irreflexive INTEGER NOT NULL DEFAULT 0,
    acyclic INTEGER NOT NULL DEFAULT 0,      -- service constraint: no cycles (checked, not an OWL axiom)
    inverse_of TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'approved',
    replaced_by TEXT NOT NULL DEFAULT '',
    external INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Published schema versions with a snapshot for rollback and audit.
CREATE TABLE IF NOT EXISTS onto_versions (
    version INTEGER PRIMARY KEY,
    published_by TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    snapshot_json TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Change proposals: AI agents propose, reviewers decide. Nothing changes the
-- approved schema (or merges entities) without an approved proposal.
CREATE TABLE IF NOT EXISTS onto_proposals (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,                -- add_class | add_property | update_class | update_property | deprecate_class | deprecate_property | merge_entities | add_synonym
    payload_json TEXT NOT NULL,
    rationale TEXT NOT NULL DEFAULT '',
    workspace TEXT NOT NULL DEFAULT '',-- set for instance-level proposals (merge_entities, add_synonym)
    status TEXT NOT NULL DEFAULT 'pending', -- pending | approved | rejected
    proposed_by TEXT NOT NULL DEFAULT '',
    proposer_token TEXT NOT NULL DEFAULT '',
    reviewed_by TEXT NOT NULL DEFAULT '',
    review_note TEXT NOT NULL DEFAULT '',
    applied_version INTEGER,
    created_at DATETIME NOT NULL,
    decided_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_onto_proposals_status ON onto_proposals(status);

-- Knowledge graph entities (instances), always inside one workspace.
CREATE TABLE IF NOT EXISTS graph_entities (
    id TEXT PRIMARY KEY,               -- '<workspace>:<key>'
    workspace TEXT NOT NULL,
    project TEXT NOT NULL DEFAULT '',  -- '' = workspace-level; else visible only with access to the project
    key TEXT NOT NULL,
    class_id TEXT NOT NULL,
    same_as TEXT NOT NULL DEFAULT '',  -- external IRI (owl:sameAs) for imported entities
    label TEXT NOT NULL,
    label_ja TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'proposed', -- proposed | approved | rejected | merged
    merged_into TEXT NOT NULL DEFAULT '',
    origin TEXT NOT NULL DEFAULT 'agent',    -- system | agent | import
    ref_kind TEXT NOT NULL DEFAULT '',       -- skill | wiki | project | experience | mcp_server | mcp_tool (system entities)
    ref_id TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    proposal_id TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE (workspace, key)
);
CREATE INDEX IF NOT EXISTS idx_graph_entities_ws ON graph_entities(workspace, status);
CREATE INDEX IF NOT EXISTS idx_graph_entities_ref ON graph_entities(ref_kind, ref_id);

-- Synonyms / alternative labels (skos:altLabel semantics for instances).
CREATE TABLE IF NOT EXISTS graph_entity_aliases (
    entity_id TEXT NOT NULL REFERENCES graph_entities(id) ON DELETE CASCADE,
    alias TEXT NOT NULL,
    alias_norm TEXT NOT NULL,
    PRIMARY KEY (entity_id, alias_norm)
);
CREATE INDEX IF NOT EXISTS idx_graph_alias_norm ON graph_entity_aliases(alias_norm);

-- Facts: subject-predicate-object with provenance (PROV-O style).
CREATE TABLE IF NOT EXISTS graph_facts (
    id TEXT PRIMARY KEY,
    workspace TEXT NOT NULL,
    subject_id TEXT NOT NULL REFERENCES graph_entities(id) ON DELETE CASCADE,
    predicate_id TEXT NOT NULL,
    object_id TEXT REFERENCES graph_entities(id) ON DELETE CASCADE,
    object_literal TEXT,
    literal_lang TEXT NOT NULL DEFAULT '',
    literal_datatype TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'proposed', -- proposed | approved | rejected | retracted
    verification TEXT NOT NULL DEFAULT 'unverified', -- unverified | verified | disputed
    inferred INTEGER NOT NULL DEFAULT 0,
    rule TEXT NOT NULL DEFAULT '',
    justification_json TEXT NOT NULL DEFAULT '[]',
    source_kind TEXT NOT NULL DEFAULT '',    -- system | skill | wiki | experience | import | agent
    source_id TEXT NOT NULL DEFAULT '',
    source_version TEXT NOT NULL DEFAULT '',
    evidence TEXT NOT NULL DEFAULT '',       -- quoted passage or locator in the source
    conditions_json TEXT NOT NULL DEFAULT '{}',
    software_versions_json TEXT NOT NULL DEFAULT '[]',
    hardware_json TEXT NOT NULL DEFAULT '[]',
    valid_from DATETIME,
    valid_to DATETIME,
    created_by TEXT NOT NULL DEFAULT '',
    proposal_id TEXT NOT NULL DEFAULT '',
    reviewed_by TEXT NOT NULL DEFAULT '',
    reviewed_at DATETIME,
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_graph_facts_subject ON graph_facts(subject_id, status);
CREATE INDEX IF NOT EXISTS idx_graph_facts_object ON graph_facts(object_id, status);
CREATE INDEX IF NOT EXISTS idx_graph_facts_ws ON graph_facts(workspace, status, inferred);
CREATE INDEX IF NOT EXISTS idx_graph_facts_proposal ON graph_facts(proposal_id);

-- Seed ontology. 'swo:' is this service's vocabulary; prov:/dcterms: are reused.
INSERT OR IGNORE INTO onto_classes (id, iri, label_en, label_ja, comment, external) VALUES
 ('prov:Entity',   'http://www.w3.org/ns/prov#Entity',   'Entity',   '実体',     'PROV-O Entity', 1),
 ('prov:Activity', 'http://www.w3.org/ns/prov#Activity', 'Activity', '活動',     'PROV-O Activity', 1),
 ('prov:Plan',     'http://www.w3.org/ns/prov#Plan',     'Plan',     '計画',     'PROV-O Plan: a set of actions to achieve a goal', 1),
 ('prov:Agent',    'http://www.w3.org/ns/prov#Agent',    'Agent',    'エージェント', 'PROV-O Agent', 1),
 ('swo:Technology','urn:skill-wiki:onto:Technology','Technology','技術', 'A technology, product, standard, or component', 0),
 ('swo:Software',  'urn:skill-wiki:onto:Software',  'Software',  'ソフトウェア', '', 0),
 ('swo:Framework', 'urn:skill-wiki:onto:Framework', 'Framework', 'フレームワーク', '', 0),
 ('swo:Platform',  'urn:skill-wiki:onto:Platform',  'Platform',  'プラットフォーム', 'OS, distribution, cloud, or runtime environment', 0),
 ('swo:Hardware',  'urn:skill-wiki:onto:Hardware',  'Hardware',  'ハードウェア', '', 0),
 ('swo:Skill',     'urn:skill-wiki:onto:Skill',     'Skill',     'スキル', 'An Agent Skill (procedure for AI agents)', 0),
 ('swo:Workflow',  'urn:skill-wiki:onto:Workflow',  'Workflow',  'ワークフロー', '', 0),
 ('swo:Policy',    'urn:skill-wiki:onto:Policy',    'Policy',    'ポリシー', 'A rule that must be followed', 0),
 ('swo:Prerequisite','urn:skill-wiki:onto:Prerequisite','Prerequisite','事前準備', 'Something to complete before an action', 0),
 ('swo:Task',      'urn:skill-wiki:onto:Task',      'Task',      'タスク', 'A kind of work to be done', 0),
 ('swo:MCPServer', 'urn:skill-wiki:onto:MCPServer', 'MCP server','MCPサーバー', '', 0),
 ('swo:MCPTool',   'urn:skill-wiki:onto:MCPTool',   'MCP tool',  'MCPツール', '', 0),
 ('swo:Failure',   'urn:skill-wiki:onto:Failure',   'Failure',   '障害', 'A failure, error, or symptom', 0),
 ('swo:Solution',  'urn:skill-wiki:onto:Solution',  'Solution',  '解決策', '', 0),
 ('swo:Experience','urn:skill-wiki:onto:Experience','Experience','経験', 'A recorded work experience', 0),
 ('swo:WikiArticle','urn:skill-wiki:onto:WikiArticle','Wiki article','Wiki記事', '', 0),
 ('swo:Source',    'urn:skill-wiki:onto:Source',    'Source',    '情報源', 'A source document', 0),
 ('swo:Project',   'urn:skill-wiki:onto:Project',   'Project',   'プロジェクト', '', 0);

INSERT OR IGNORE INTO onto_subclass (class_id, parent_id) VALUES
 ('swo:Software','swo:Technology'), ('swo:Framework','swo:Software'),
 ('swo:Platform','swo:Technology'), ('swo:Hardware','swo:Technology'),
 ('swo:MCPServer','swo:Software'),
 ('swo:Skill','prov:Plan'), ('prov:Plan','prov:Entity'),
 ('swo:Workflow','swo:Skill'), ('swo:Policy','swo:Skill'), ('swo:Prerequisite','swo:Skill'),
 ('swo:Experience','prov:Entity'), ('swo:WikiArticle','prov:Entity'), ('swo:Source','prov:Entity');

INSERT OR IGNORE INTO onto_properties (id, iri, label_en, label_ja, comment, kind, domain_id, range_id, symmetric, transitive, irreflexive, acyclic, external) VALUES
 ('swo:uses',          'urn:skill-wiki:onto:uses',          'uses',            '使用する',   '', 'object', '', 'swo:Technology', 0,0,1,0, 0),
 ('swo:requires',      'urn:skill-wiki:onto:requires',      'requires',        '必要とする', '', 'object', '', '', 0,1,1,1, 0),
 ('swo:dependsOn',     'urn:skill-wiki:onto:dependsOn',     'depends on',      '依存する',   '', 'object', '', '', 0,1,1,1, 0),
 ('swo:implements',    'urn:skill-wiki:onto:implements',    'implements',      '実装する',   '', 'object', '', '', 0,0,1,0, 0),
 ('swo:supports',      'urn:skill-wiki:onto:supports',      'supports',        '対応する',   '', 'object', '', '', 0,0,1,0, 0),
 ('swo:runsOn',        'urn:skill-wiki:onto:runsOn',        'runs on',         '動作環境',   '', 'object', '', 'swo:Technology', 0,0,1,0, 0),
 ('swo:compatibleWith','urn:skill-wiki:onto:compatibleWith','compatible with', '互換性がある', '', 'object', '', '', 1,0,1,0, 0),
 ('swo:conflictsWith', 'urn:skill-wiki:onto:conflictsWith', 'conflicts with',  '競合する',   '', 'object', '', '', 1,0,1,0, 0),
 ('swo:governedBy',    'urn:skill-wiki:onto:governedBy',    'governed by',     '適用ポリシー', 'For display and search only; never an authorization rule', 'object', '', 'swo:Policy', 0,0,1,0, 0),
 ('swo:requiresBefore','urn:skill-wiki:onto:requiresBefore','requires before', '事前に必要', 'The prerequisite must be completed before the subject is used', 'object', '', 'swo:Prerequisite', 0,0,1,0, 0),
 ('swo:solves',        'urn:skill-wiki:onto:solves',        'solves',          '解決する',   '', 'object', '', 'swo:Failure', 0,0,1,0, 0),
 ('prov:wasDerivedFrom','http://www.w3.org/ns/prov#wasDerivedFrom','derived from','由来する', 'PROV-O wasDerivedFrom', 'object', '', '', 0,0,1,0, 1),
 ('swo:verifiedOn',    'urn:skill-wiki:onto:verifiedOn',    'verified on',     '検証環境',   '', 'object', '', 'swo:Technology', 0,0,1,0, 0),
 ('dcterms:isPartOf',  'http://purl.org/dc/terms/isPartOf', 'is part of',      '一部である', 'Dublin Core isPartOf', 'object', '', '', 0,1,1,1, 1),
 ('swo:relatedTo',     'urn:skill-wiki:onto:relatedTo',     'related to',      '関連する',   'Generic association (weaker than any specific property)', 'object', '', '', 1,0,1,0, 0),
 ('swo:supersedes',    'urn:skill-wiki:onto:supersedes',    'supersedes',      '置き換える', '', 'object', '', '', 0,0,1,1, 0),
 ('swo:about',         'urn:skill-wiki:onto:about',         'about',           '対象',       'What an experience or article is about', 'object', '', '', 0,0,1,0, 0),
 ('swo:version',       'urn:skill-wiki:onto:version',       'version',         'バージョン', '', 'datatype', '', 'xsd:string', 0,0,0,0, 0);
