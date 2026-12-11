// Package search defines optional semantic embedding interfaces to complement SQLite FTS5.
package search

import (
	"context"
	"math"
)

// EmbeddingProvider generates vector embeddings for semantic search when configured.
type EmbeddingProvider interface {
	Name() string
	Embed(ctx context.Context, text string) ([]float32, error)
}

// SemanticResult pairs an item ID with its cosine similarity score.
type SemanticResult struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
}

// CosineSimilarity computes the cosine similarity between two equal-length vectors.
func CosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		va := float64(a[i])
		vb := float64(b[i])
		dot += va * vb
		normA += va * va
		normB += vb * vb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}
