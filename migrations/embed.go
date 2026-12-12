// Package migrations embeds SQL schema migration files.
package migrations

import _ "embed"

// InitSQL contains the initial SQLite schema DDL.
//
//go:embed 001_init.sql
var InitSQL string

// EmbeddingsSQL contains migration 002 for optional semantic search embeddings.
//
//go:embed 002_embeddings.sql
var EmbeddingsSQL string

// KnowledgeSQL contains migration 003: workspaces, domains, skill types,
// policies, tool prerequisites, contexts, experiences, and wiki revisions.
//
//go:embed 003_knowledge.sql
var KnowledgeSQL string

// OntologySQL contains migration 004: ontology schema, SKOS labels for
// domains, and the per-workspace knowledge graph.
//
//go:embed 004_ontology.sql
var OntologySQL string

// GraphSyncSQL contains migration 005: triggers that mark workspaces whose
// source records changed, so the system graph is rebuilt before the next read.
//
//go:embed 005_graph_sync.sql
var GraphSyncSQL string

// WikiSlugSQL contains migration 006: wiki slugs unique per workspace
// (table rebuild, run with foreign keys off).
//
//go:embed 006_wiki_slug_workspace.sql
var WikiSlugSQL string

// All returns every migration in order. Pass it to store.Migrate.
func All() []string {
	return []string{InitSQL, EmbeddingsSQL, KnowledgeSQL, OntologySQL, GraphSyncSQL, WikiSlugSQL}
}
