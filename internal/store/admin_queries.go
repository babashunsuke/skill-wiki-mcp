package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// AuditLogEntry represents a row from audit_logs.
type AuditLogEntry struct {
	ID         int64     `json:"id"`
	Timestamp  time.Time `json:"timestamp"`
	TokenID    string    `json:"token_id"`
	Role       string    `json:"role"`
	Action     string    `json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	Status     string    `json:"status"`
	DetailJSON string    `json:"detail_json"`
}

// ListAuditLogs returns the most recent audit log entries.
func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]AuditLogEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, timestamp, token_id, role, action, target_type, target_id, status, detail_json
		FROM audit_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AuditLogEntry
	for rows.Next() {
		var e AuditLogEntry
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.TokenID, &e.Role, &e.Action, &e.TargetType, &e.TargetID, &e.Status, &e.DetailJSON); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// WikiConflictView pairs a WikiConflict with its article slug and title.
type WikiConflictView struct {
	ID                  string    `json:"id"`
	WikiID              string    `json:"wiki_id"`
	WikiSlug            string    `json:"wiki_slug"`
	Workspace           string    `json:"workspace"`
	WikiTitle           string    `json:"wiki_title"`
	Description         string    `json:"description"`
	ConflictingSkillIDs []string  `json:"conflicting_skill_ids"`
	Status              string    `json:"status"`
	CreatedAt           time.Time `json:"created_at"`
}

// ListOpenConflicts returns all unresolved conflicts joined with their Wiki article metadata.
func (s *Store) ListOpenConflicts(ctx context.Context) ([]WikiConflictView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT wc.id, wc.wiki_id, w.slug, w.workspace, w.title, wc.description, wc.conflicting_skill_ids_json, wc.status, wc.created_at
		FROM wiki_conflicts wc
		JOIN wiki_articles w ON w.id = wc.wiki_id
		WHERE wc.status = 'open'
		ORDER BY wc.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []WikiConflictView
	for rows.Next() {
		var v WikiConflictView
		var idsJSON string
		if err := rows.Scan(&v.ID, &v.WikiID, &v.WikiSlug, &v.Workspace, &v.WikiTitle, &v.Description, &idsJSON, &v.Status, &v.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(idsJSON), &v.ConflictingSkillIDs)
		out = append(out, v)
	}
	return out, rows.Err()
}

// ResolveConflict marks a conflict as resolved or dismissed and restores the Wiki article status
// to 'active' if no other open conflicts remain for it.
func (s *Store) ResolveConflict(ctx context.Context, conflictID, resolution string) error {
	if resolution != "resolved" && resolution != "dismissed" {
		resolution = "resolved"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var wikiID string
	err = tx.QueryRowContext(ctx, `SELECT wiki_id FROM wiki_conflicts WHERE id = ?`, conflictID).Scan(&wikiID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE wiki_conflicts SET status = ?, resolved_at = ? WHERE id = ?`,
		resolution, time.Now().UTC(), conflictID); err != nil {
		return err
	}

	var remaining int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM wiki_conflicts WHERE wiki_id = ? AND status = 'open'`, wikiID).Scan(&remaining); err != nil {
		return err
	}
	if remaining == 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE wiki_articles SET status = 'active' WHERE id = ? AND status = 'conflict_review'`, wikiID); err != nil {
			return err
		}
	}

	return tx.Commit()
}
