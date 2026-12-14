package store

import (
	"context"
	"encoding/binary"
	"math"
	"sort"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/search"
)

// UpsertEmbedding stores or updates a float32 embedding vector for a skill or wiki article.
func (s *Store) UpsertEmbedding(ctx context.Context, entityType, entityID, model string, vec []float32) error {
	blob := encodeFloat32Slice(vec)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO embeddings (entity_type, entity_id, model, vector_blob, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(entity_type, entity_id) DO UPDATE SET
			model = excluded.model,
			vector_blob = excluded.vector_blob,
			updated_at = excluded.updated_at`,
		entityType, entityID, model, blob, time.Now().UTC(),
	)
	return err
}

// SearchSemantic ranks stored embeddings of entityType by cosine similarity to queryVec.
func (s *Store) SearchSemantic(ctx context.Context, entityType, model string, queryVec []float32, limit int) ([]search.SemanticResult, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT entity_id, vector_blob FROM embeddings
		WHERE entity_type = ? AND model = ?`, entityType, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []search.SemanticResult
	for rows.Next() {
		var id string
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			return nil, err
		}
		vec := decodeFloat32Slice(blob)
		score := search.CosineSimilarity(queryVec, vec)
		if score > 0 {
			results = append(results, search.SemanticResult{ID: id, Score: score})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].Score > results[j].Score
	})
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

func encodeFloat32Slice(vec []float32) []byte {
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

func decodeFloat32Slice(buf []byte) []float32 {
	n := len(buf) / 4
	vec := make([]float32, n)
	for i := 0; i < n; i++ {
		vec[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[i*4:]))
	}
	return vec
}
