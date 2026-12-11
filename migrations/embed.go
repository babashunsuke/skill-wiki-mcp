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
