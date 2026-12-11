-- Optional semantic search embeddings storage (Migration 002)

CREATE TABLE IF NOT EXISTS embeddings (
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    model TEXT NOT NULL,
    vector_blob BLOB NOT NULL,
    updated_at DATETIME NOT NULL,
    PRIMARY KEY(entity_type, entity_id)
);
