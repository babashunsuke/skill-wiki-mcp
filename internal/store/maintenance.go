package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// IntegrityCheck runs SQLite PRAGMA integrity_check and returns the result string.
func (s *Store) IntegrityCheck(ctx context.Context) (string, error) {
	rows, err := s.db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), rows.Err()
}

// OptimizeAndVacuum optimizes both FTS5 virtual tables and vacuums the SQLite database.
func (s *Store) OptimizeAndVacuum(ctx context.Context) error {
	stmts := []string{
		`INSERT INTO skills_fts(skills_fts) VALUES('optimize')`,
		`INSERT INTO wiki_fts(wiki_fts) VALUES('optimize')`,
		`VACUUM`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("%s: %w", stmt, err)
		}
	}
	return nil
}

// BackupToFile creates a consistent online SQLite backup at destPath using VACUUM INTO.
func (s *Store) BackupToFile(ctx context.Context, destPath string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, destPath)
	return err
}

// MergeWikiArticles merges sourceSlug into targetSlug, combining source_refs and archiving sourceSlug.
func (s *Store) MergeWikiArticles(ctx context.Context, workspace, targetSlug, sourceSlug, mergedTitle, mergedSummary, mergedContent string) (*WikiArticle, []WikiSourceRef, error) {
	if targetSlug == "" || sourceSlug == "" || targetSlug == sourceSlug {
		return nil, nil, errors.New("distinct target_slug and source_slug are required")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var targetID string
	var targetRev int
	var targetCat, targetPath, targetWS string
	err = tx.QueryRowContext(ctx, `SELECT id, revision, category, storage_path, workspace FROM wiki_articles WHERE workspace = ? AND slug = ?`, workspace, targetSlug).
		Scan(&targetID, &targetRev, &targetCat, &targetPath, &targetWS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, fmt.Errorf("target wiki %q: %w", targetSlug, ErrNotFound)
	}
	if err != nil {
		return nil, nil, err
	}

	var sourceID, sourceWS string
	err = tx.QueryRowContext(ctx, `SELECT id, workspace FROM wiki_articles WHERE workspace = ? AND slug = ?`, workspace, sourceSlug).Scan(&sourceID, &sourceWS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, fmt.Errorf("source wiki %q: %w", sourceSlug, ErrNotFound)
	}
	if err != nil {
		return nil, nil, err
	}
	if sourceWS != targetWS {
		return nil, nil, errors.New("cannot merge wiki articles across workspaces")
	}

	// Copy source references from source article into target article.
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO wiki_sources (wiki_id, skill_id, skill_version, note)
		SELECT ?, skill_id, skill_version, note FROM wiki_sources WHERE wiki_id = ?`,
		targetID, sourceID); err != nil {
		return nil, nil, err
	}

	// Archive the source article and remove it from FTS5.
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE wiki_articles SET status = 'archived', revision = revision + 1, updated_at = ?
		WHERE id = ?`, now, sourceID); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM wiki_fts WHERE wiki_id = ?`, sourceID); err != nil {
		return nil, nil, err
	}

	newRev := targetRev + 1
	if _, err := tx.ExecContext(ctx, `
		UPDATE wiki_articles
		SET title = ?, summary = ?, status = 'active', revision = ?, updated_at = ?
		WHERE id = ?`,
		mergedTitle, mergedSummary, newRev, now, targetID); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO wiki_revisions (wiki_id, revision, title, summary, status, content_sha256, source_refs_json, author, note, created_at)
		VALUES (?, ?, ?, ?, 'active', ?, (SELECT COALESCE(json_group_array(json_object('skill_id', skill_id, 'skill_version', skill_version)), '[]') FROM wiki_sources WHERE wiki_id = ?), 'web-ui', ?, ?)`,
		targetID, newRev, mergedTitle, mergedSummary, sha256Hex(mergedContent), targetID, "merged "+sourceSlug, now); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM wiki_fts WHERE wiki_id = ?`, targetID); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO wiki_fts (wiki_id, slug, title, category, summary, content)
		VALUES (?, ?, ?, ?, ?, ?)`,
		targetID, targetSlug, mergedTitle, targetCat, mergedSummary, mergedContent); err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}

	art, refs, _, err := s.GetWikiArticleByID(ctx, targetID)
	return art, refs, err
}
