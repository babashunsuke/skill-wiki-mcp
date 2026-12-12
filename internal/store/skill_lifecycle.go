package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// UpdateSkillVersionParams holds parameters to append a new immutable version to an existing skill.
type UpdateSkillVersionParams struct {
	SkillID          string
	ExpectedRevision int
	Description      string
	Category         string
	Version          SkillVersion
	Files            []SkillFile
}

// UpdateSkillVersion appends a new version, updates active_version and FTS5, with optimistic locking.
func (s *Store) UpdateSkillVersion(ctx context.Context, p UpdateSkillVersionParams) (*Skill, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var currentRev int
	err = tx.QueryRowContext(ctx, `SELECT revision FROM skills WHERE id = ?`, p.SkillID).Scan(&currentRev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if p.ExpectedRevision > 0 && currentRev != p.ExpectedRevision {
		return nil, fmt.Errorf("%w: skill revision mismatch (expected %d, current %d)", ErrConflict, p.ExpectedRevision, currentRev)
	}

	reqToolsJSON, _ := json.Marshal(nonNilSlice(p.Version.RequiredTools))
	depsJSON, _ := json.Marshal(nonNilSlice(p.Version.Dependencies))
	tagsJSON, _ := json.Marshal(nonNilSlice(p.Version.Tags))

	_, err = tx.ExecContext(ctx, `
		INSERT INTO skill_versions (
			id, skill_id, version, sha256, storage_path, skill_md_content,
			required_tools_json, dependencies_json, tags_json, changelog, created_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Version.ID, p.SkillID, p.Version.Version, p.Version.SHA256,
		p.Version.StoragePath, p.Version.SkillMDContent,
		string(reqToolsJSON), string(depsJSON), string(tagsJSON),
		p.Version.Changelog, p.Version.CreatedBy, p.Version.CreatedAt.UTC(),
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, fmt.Errorf("%w: version %q already exists for skill %s", ErrConflict, p.Version.Version, p.SkillID)
		}
		return nil, err
	}

	for _, f := range p.Files {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO skill_files (id, skill_version_id, rel_path, sha256, size_bytes, mime_type)
			VALUES (?, ?, ?, ?, ?, ?)`,
			f.ID, f.SkillVersionID, f.RelPath, f.SHA256, f.SizeBytes, f.MimeType,
		); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	newRev := currentRev + 1
	_, err = tx.ExecContext(ctx, `
		UPDATE skills
		SET active_version = ?,
		    description = CASE WHEN ? != '' THEN ? ELSE description END,
		    category = CASE WHEN ? != '' THEN ? ELSE category END,
		    revision = ?,
		    updated_at = ?
		WHERE id = ?`,
		p.Version.Version, p.Description, p.Description, p.Category, p.Category, newRev, now, p.SkillID,
	)
	if err != nil {
		return nil, err
	}

	sk, err := scanSkill(tx.QueryRowContext(ctx, `
		SELECT `+skillColumns("")+`
		FROM skills WHERE id = ?`, p.SkillID))
	if err != nil {
		return nil, err
	}

	if err := upsertSkillFTS(ctx, tx, *sk, p.Version); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return sk, nil
}

// SkillHistoryEntry summarizes a version snapshot in skill_history.
type SkillHistoryEntry struct {
	Version   string    `json:"version"`
	SHA256    string    `json:"sha256"`
	Changelog string    `json:"changelog"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	IsActive  bool      `json:"is_active"`
}

// ListSkillHistory returns all versions of a skill ordered newest-first.
func (s *Store) ListSkillHistory(ctx context.Context, skillID string) ([]SkillHistoryEntry, error) {
	sk, err := s.GetSkillByID(ctx, skillID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT version, sha256, changelog, created_by, created_at
		FROM skill_versions WHERE skill_id = ? ORDER BY created_at DESC`, skillID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SkillHistoryEntry
	for rows.Next() {
		var e SkillHistoryEntry
		if err := rows.Scan(&e.Version, &e.SHA256, &e.Changelog, &e.CreatedBy, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.IsActive = e.Version == sk.ActiveVersion
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetSkillPublishStatus updates publish_status and increments revision.
// Publishing records the active version as the published version.
func (s *Store) SetSkillPublishStatus(ctx context.Context, skillID, targetStatus string) (*Skill, error) {
	return s.SetSkillPublishStatusVersion(ctx, skillID, targetStatus, "")
}

// SetSkillPublishStatusVersion updates publish_status; when publishing,
// version (or the active version if empty) becomes the published version.
func (s *Store) SetSkillPublishStatusVersion(ctx context.Context, skillID, targetStatus, version string) (*Skill, error) {
	_, err := s.db.ExecContext(ctx, `
		UPDATE skills SET publish_status = ?, revision = revision + 1, updated_at = ?,
			published_version = CASE WHEN ? = 'published' THEN COALESCE(NULLIF(?, ''), active_version) ELSE '' END
		WHERE id = ?`, targetStatus, time.Now().UTC(), targetStatus, version, skillID)
	if err != nil {
		return nil, err
	}
	return s.GetSkillByID(ctx, skillID)
}

// RollbackSkillVersion switches active_version to a previously registered version and updates FTS5.
func (s *Store) RollbackSkillVersion(ctx context.Context, skillID, targetVersion string) (*Skill, error) {
	ver, _, err := s.GetSkillVersion(ctx, skillID, targetVersion)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE skills SET active_version = ?, revision = revision + 1, updated_at = ?
		WHERE id = ?`, targetVersion, time.Now().UTC(), skillID); err != nil {
		return nil, err
	}

	sk, err := scanSkill(tx.QueryRowContext(ctx, `
		SELECT `+skillColumns("")+`
		FROM skills WHERE id = ?`, skillID))
	if err != nil {
		return nil, err
	}
	if err := upsertSkillFTS(ctx, tx, *sk, *ver); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return sk, nil
}
