// Package store manages SQLite persistence, schema migrations, and FTS5 search.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

var (
	// ErrNotFound indicates the requested record does not exist.
	ErrNotFound = errors.New("record not found")
	// ErrConflict indicates a duplicate or revision mismatch.
	ErrConflict = errors.New("conflict")
)

// Store wraps the SQLite database connection.
type Store struct {
	db *sql.DB
}

// Open opens (or creates) the SQLite database at dbPath and enables WAL and foreign keys.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite handles concurrent readers well with WAL, while keeping a single writer connection avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure sqlite pragmas: %w", err)
	}

	return &Store{db: db}, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// Migrate applies all embedded SQL migrations idempotently.
func (s *Store) Migrate(ctx context.Context, migrationSQLs ...string) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`); err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}

	for idx, sqlText := range migrationSQLs {
		ver := idx + 1
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, ver).Scan(&count); err != nil {
			return fmt.Errorf("check migration version %d: %w", ver, err)
		}
		if count > 0 {
			continue
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d tx: %w", ver, err)
		}
		if _, err := tx.ExecContext(ctx, sqlText); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("execute migration %03d: %w", ver, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, ver); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %03d: %w", ver, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", ver, err)
		}
	}
	return nil
}

// Skill represents the logical skill entity.
type Skill struct {
	ID            string    `json:"skill_id"`
	Project       string    `json:"project"`
	Name          string    `json:"name"`
	Slug          string    `json:"slug"`
	Category      string    `json:"category"`
	Description   string    `json:"description"`
	SourceAgent   string    `json:"source_agent"`
	SourcePath    string    `json:"source_path"`
	OriginType    string    `json:"origin_type"`
	PublishStatus string    `json:"publish_status"`
	ActiveVersion string    `json:"active_version"`
	Revision      int       `json:"revision"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// SkillVersion represents an immutable version snapshot of a skill.
type SkillVersion struct {
	ID             string    `json:"id"`
	SkillID        string    `json:"skill_id"`
	Version        string    `json:"version"`
	SHA256         string    `json:"sha256"`
	StoragePath    string    `json:"storage_path"`
	SkillMDContent string    `json:"skill_md_content"`
	RequiredTools  []string  `json:"required_tools"`
	Dependencies   []string  `json:"dependencies"`
	Tags           []string  `json:"tags"`
	Changelog      string    `json:"changelog"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

// SkillFile represents a file belonging to a specific skill version.
type SkillFile struct {
	ID             string `json:"id"`
	SkillVersionID string `json:"skill_version_id"`
	RelPath        string `json:"rel_path"`
	SHA256         string `json:"sha256"`
	SizeBytes      int64  `json:"size_bytes"`
	MimeType       string `json:"mime_type"`
}

// RelatedWikiRef summarizes a Wiki article linked to a skill.
type RelatedWikiRef struct {
	WikiID string `json:"wiki_id"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
}

// SkillSearchResult holds a single search hit for skill_search.
type SkillSearchResult struct {
	Skill         Skill            `json:"skill"`
	RequiredTools []string         `json:"required_tools"`
	Tags          []string         `json:"tags"`
	RelatedWiki   []RelatedWikiRef `json:"related_wiki,omitempty"`
}

// RegisterSkillParams contains all records needed to persist a newly registered skill.
type RegisterSkillParams struct {
	Skill   Skill
	Version SkillVersion
	Files   []SkillFile
}

// RegisterSkill inserts a new skill, its initial version, files, and FTS5 index entry atomically.
func (s *Store) RegisterSkill(ctx context.Context, params RegisterSkillParams) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO skills (
			id, project, name, slug, category, description,
			source_agent, source_path, origin_type, publish_status,
			active_version, revision, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		params.Skill.ID, params.Skill.Project, params.Skill.Name, params.Skill.Slug,
		params.Skill.Category, params.Skill.Description, params.Skill.SourceAgent,
		params.Skill.SourcePath, params.Skill.OriginType, params.Skill.PublishStatus,
		params.Skill.ActiveVersion, params.Skill.Revision,
		params.Skill.CreatedAt.UTC(), params.Skill.UpdatedAt.UTC(),
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return fmt.Errorf("%w: skill %q already exists in project %q", ErrConflict, params.Skill.Slug, params.Skill.Project)
		}
		return err
	}

	reqToolsJSON, _ := json.Marshal(nonNilSlice(params.Version.RequiredTools))
	depsJSON, _ := json.Marshal(nonNilSlice(params.Version.Dependencies))
	tagsJSON, _ := json.Marshal(nonNilSlice(params.Version.Tags))

	_, err = tx.ExecContext(ctx, `
		INSERT INTO skill_versions (
			id, skill_id, version, sha256, storage_path, skill_md_content,
			required_tools_json, dependencies_json, tags_json, changelog, created_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		params.Version.ID, params.Version.SkillID, params.Version.Version,
		params.Version.SHA256, params.Version.StoragePath, params.Version.SkillMDContent,
		string(reqToolsJSON), string(depsJSON), string(tagsJSON),
		params.Version.Changelog, params.Version.CreatedBy, params.Version.CreatedAt.UTC(),
	)
	if err != nil {
		return err
	}

	for _, f := range params.Files {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO skill_files (id, skill_version_id, rel_path, sha256, size_bytes, mime_type)
			VALUES (?, ?, ?, ?, ?, ?)`,
			f.ID, f.SkillVersionID, f.RelPath, f.SHA256, f.SizeBytes, f.MimeType,
		)
		if err != nil {
			return err
		}
	}

	if err := upsertSkillFTS(ctx, tx, params.Skill, params.Version); err != nil {
		return err
	}

	return tx.Commit()
}

func upsertSkillFTS(ctx context.Context, tx *sql.Tx, sk Skill, ver SkillVersion) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM skills_fts WHERE skill_id = ?`, sk.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO skills_fts (
			skill_id, project, name, description, category, tags, required_tools, skill_md_content
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		sk.ID, sk.Project, sk.Name, sk.Description, sk.Category,
		strings.Join(ver.Tags, " "),
		strings.Join(ver.RequiredTools, " "),
		ver.SkillMDContent,
	)
	return err
}

// GetSkillByProjectAndSlug looks up a skill by project and slug.
func (s *Store) GetSkillByProjectAndSlug(ctx context.Context, project, slug string) (*Skill, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, project, name, slug, category, description, source_agent, source_path,
		       origin_type, publish_status, active_version, revision, created_at, updated_at
		FROM skills WHERE project = ? AND slug = ?`, project, slug)
	return scanSkill(row)
}

// GetSkillByID looks up a skill by its ID.
func (s *Store) GetSkillByID(ctx context.Context, skillID string) (*Skill, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, project, name, slug, category, description, source_agent, source_path,
		       origin_type, publish_status, active_version, revision, created_at, updated_at
		FROM skills WHERE id = ?`, skillID)
	return scanSkill(row)
}

// GetSkillVersion retrieves a specific version (or active version if version == "") and its files.
func (s *Store) GetSkillVersion(ctx context.Context, skillID, version string) (*SkillVersion, []SkillFile, error) {
	if version == "" {
		sk, err := s.GetSkillByID(ctx, skillID)
		if err != nil {
			return nil, nil, err
		}
		version = sk.ActiveVersion
	}

	var ver SkillVersion
	var reqToolsJSON, depsJSON, tagsJSON string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, skill_id, version, sha256, storage_path, skill_md_content,
		       required_tools_json, dependencies_json, tags_json, changelog, created_by, created_at
		FROM skill_versions WHERE skill_id = ? AND version = ?`, skillID, version).
		Scan(&ver.ID, &ver.SkillID, &ver.Version, &ver.SHA256, &ver.StoragePath,
			&ver.SkillMDContent, &reqToolsJSON, &depsJSON, &tagsJSON,
			&ver.Changelog, &ver.CreatedBy, &ver.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	_ = json.Unmarshal([]byte(reqToolsJSON), &ver.RequiredTools)
	_ = json.Unmarshal([]byte(depsJSON), &ver.Dependencies)
	_ = json.Unmarshal([]byte(tagsJSON), &ver.Tags)

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, skill_version_id, rel_path, sha256, size_bytes, mime_type
		FROM skill_files WHERE skill_version_id = ? ORDER BY rel_path`, ver.ID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var files []SkillFile
	for rows.Next() {
		var f SkillFile
		if err := rows.Scan(&f.ID, &f.SkillVersionID, &f.RelPath, &f.SHA256, &f.SizeBytes, &f.MimeType); err != nil {
			return nil, nil, err
		}
		files = append(files, f)
	}
	return &ver, files, rows.Err()
}

// ListSkillsFilter filters skill_list results.
type ListSkillsFilter struct {
	Project         string
	Category        string
	PublishStatus   string
	AllowedProjects []string // nil or ["*"] means unrestricted
	Limit           int
	Offset          int
}

// ListSkills returns paginated skill metadata matching the filter.
func (s *Store) ListSkills(ctx context.Context, f ListSkillsFilter) ([]Skill, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}

	var conds []string
	var args []any
	if f.Project != "" {
		conds = append(conds, "project = ?")
		args = append(args, f.Project)
	}
	if f.Category != "" {
		conds = append(conds, "category = ?")
		args = append(args, f.Category)
	}
	if f.PublishStatus != "" {
		conds = append(conds, "publish_status = ?")
		args = append(args, f.PublishStatus)
	}
	if projCond, projArgs := projectACLClause("project", f.AllowedProjects); projCond != "" {
		conds = append(conds, projCond)
		args = append(args, projArgs...)
	}

	query := `SELECT id, project, name, slug, category, description, source_agent, source_path,
	                 origin_type, publish_status, active_version, revision, created_at, updated_at
	          FROM skills`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY updated_at DESC LIMIT ? OFFSET ?"
	args = append(args, f.Limit, f.Offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var skills []Skill
	for rows.Next() {
		sk, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		skills = append(skills, *sk)
	}
	return skills, rows.Err()
}

// SearchSkillsFilter defines parameters for skill_search.
type SearchSkillsFilter struct {
	Query           string
	Project         string
	Category        string
	Tags            []string
	RequiredTool    string
	AllowedProjects []string
	Limit           int
}

// SearchSkills performs FTS5 trigram search (with LIKE fallback for short <3-rune queries) plus structured filters.
func (s *Store) SearchSkills(ctx context.Context, f SearchSkillsFilter) ([]SkillSearchResult, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}

	var conds []string
	var args []any

	q := strings.TrimSpace(f.Query)
	useFTS := q != "" && utf8.RuneCountInString(q) >= 3

	var baseQuery string
	if useFTS {
		// Quote the query as a literal phrase/trigram sequence to avoid FTS5 syntax errors on special chars.
		ftsQuery := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
		baseQuery = `
			SELECT s.id, s.project, s.name, s.slug, s.category, s.description, s.source_agent, s.source_path,
			       s.origin_type, s.publish_status, s.active_version, s.revision, s.created_at, s.updated_at,
			       sv.required_tools_json, sv.tags_json
			FROM skills_fts fts
			JOIN skills s ON s.id = fts.skill_id
			JOIN skill_versions sv ON sv.skill_id = s.id AND sv.version = s.active_version
		`
		conds = append(conds, "skills_fts MATCH ?")
		args = append(args, ftsQuery)
	} else {
		baseQuery = `
			SELECT s.id, s.project, s.name, s.slug, s.category, s.description, s.source_agent, s.source_path,
			       s.origin_type, s.publish_status, s.active_version, s.revision, s.created_at, s.updated_at,
			       sv.required_tools_json, sv.tags_json
			FROM skills s
			JOIN skill_versions sv ON sv.skill_id = s.id AND sv.version = s.active_version
		`
		if q != "" {
			likePat := "%" + escapeLike(q) + "%"
			conds = append(conds, "(s.name LIKE ? ESCAPE '\\' OR s.description LIKE ? ESCAPE '\\' OR s.category LIKE ? ESCAPE '\\' OR sv.tags_json LIKE ? ESCAPE '\\' OR sv.required_tools_json LIKE ? ESCAPE '\\' OR sv.skill_md_content LIKE ? ESCAPE '\\')")
			args = append(args, likePat, likePat, likePat, likePat, likePat, likePat)
		}
	}

	if f.Project != "" {
		conds = append(conds, "s.project = ?")
		args = append(args, f.Project)
	}
	if f.Category != "" {
		conds = append(conds, "s.category = ?")
		args = append(args, f.Category)
	}
	if f.RequiredTool != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM json_each(sv.required_tools_json) WHERE value = ?)")
		args = append(args, f.RequiredTool)
	}
	for _, tag := range f.Tags {
		if tag != "" {
			conds = append(conds, "EXISTS (SELECT 1 FROM json_each(sv.tags_json) WHERE value = ?)")
			args = append(args, tag)
		}
	}
	if projCond, projArgs := projectACLClause("s.project", f.AllowedProjects); projCond != "" {
		conds = append(conds, projCond)
		args = append(args, projArgs...)
	}

	if len(conds) > 0 {
		baseQuery += " WHERE " + strings.Join(conds, " AND ")
	}
	if useFTS {
		baseQuery += " ORDER BY bm25(skills_fts), s.updated_at DESC LIMIT ?"
	} else {
		baseQuery += " ORDER BY s.updated_at DESC LIMIT ?"
	}
	args = append(args, f.Limit)

	rows, err := s.db.QueryContext(ctx, baseQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []SkillSearchResult
	for rows.Next() {
		var r SkillSearchResult
		var reqToolsJSON, tagsJSON string
		err := rows.Scan(
			&r.Skill.ID, &r.Skill.Project, &r.Skill.Name, &r.Skill.Slug, &r.Skill.Category,
			&r.Skill.Description, &r.Skill.SourceAgent, &r.Skill.SourcePath,
			&r.Skill.OriginType, &r.Skill.PublishStatus, &r.Skill.ActiveVersion,
			&r.Skill.Revision, &r.Skill.CreatedAt, &r.Skill.UpdatedAt,
			&reqToolsJSON, &tagsJSON,
		)
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(reqToolsJSON), &r.RequiredTools)
		_ = json.Unmarshal([]byte(tagsJSON), &r.Tags)
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range results {
		refs, err := s.GetRelatedWikiForSkill(ctx, results[i].Skill.ID)
		if err == nil {
			results[i].RelatedWiki = refs
		}
	}
	return results, nil
}

// GetRelatedWikiForSkill returns Wiki articles referencing the given skill ID.
func (s *Store) GetRelatedWikiForSkill(ctx context.Context, skillID string) ([]RelatedWikiRef, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT w.id, w.slug, w.title
		FROM wiki_sources ws
		JOIN wiki_articles w ON w.id = ws.wiki_id
		WHERE ws.skill_id = ?
		ORDER BY w.title`, skillID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var refs []RelatedWikiRef
	for rows.Next() {
		var ref RelatedWikiRef
		if err := rows.Scan(&ref.WikiID, &ref.Slug, &ref.Title); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

// CategoryCount holds a category name and item count.
type CategoryCount struct {
	Category string `json:"category"`
	Count    int    `json:"count"`
}

// ListCategories returns skill counts grouped by category.
func (s *Store) ListCategories(ctx context.Context, allowedProjects []string) ([]CategoryCount, error) {
	query := `SELECT category, COUNT(*) FROM skills`
	var args []any
	if projCond, projArgs := projectACLClause("project", allowedProjects); projCond != "" {
		query += " WHERE " + projCond
		args = append(args, projArgs...)
	}
	query += " GROUP BY category ORDER BY category"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []CategoryCount
	for rows.Next() {
		var c CategoryCount
		if err := rows.Scan(&c.Category, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ProjectCount holds a project name and skill count.
type ProjectCount struct {
	Project string `json:"project"`
	Count   int    `json:"count"`
}

// ListProjects returns registered projects and their skill counts.
func (s *Store) ListProjects(ctx context.Context, allowedProjects []string) ([]ProjectCount, error) {
	query := `SELECT project, COUNT(*) FROM skills`
	var args []any
	if projCond, projArgs := projectACLClause("project", allowedProjects); projCond != "" {
		query += " WHERE " + projCond
		args = append(args, projArgs...)
	}
	query += " GROUP BY project ORDER BY project"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ProjectCount
	for rows.Next() {
		var p ProjectCount
		if err := rows.Scan(&p.Project, &p.Count); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ServerCounts holds aggregate counts for server_status.
type ServerCounts struct {
	SkillCount        int `json:"skill_count"`
	SkillVersionCount int `json:"skill_version_count"`
	WikiArticleCount  int `json:"wiki_article_count"`
	ActiveIngestCount int `json:"active_ingest_count"`
	OpenConflictCount int `json:"open_conflict_count"`
}

// GetServerCounts returns aggregate counts across core tables.
func (s *Store) GetServerCounts(ctx context.Context) (*ServerCounts, error) {
	var c ServerCounts
	queries := []struct {
		sql  string
		dest *int
	}{
		{`SELECT COUNT(*) FROM skills`, &c.SkillCount},
		{`SELECT COUNT(*) FROM skill_versions`, &c.SkillVersionCount},
		{`SELECT COUNT(*) FROM wiki_articles`, &c.WikiArticleCount},
		{`SELECT COUNT(*) FROM ingest_sessions WHERE status = 'active'`, &c.ActiveIngestCount},
		{`SELECT COUNT(*) FROM wiki_conflicts WHERE status = 'open'`, &c.OpenConflictCount},
	}
	for _, q := range queries {
		if err := s.db.QueryRowContext(ctx, q.sql).Scan(q.dest); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

// RecordAudit writes an entry into audit_logs.
func (s *Store) RecordAudit(ctx context.Context, tokenID, role, action, targetType, targetID, status string, detail any) error {
	detailBytes, _ := json.Marshal(detail)
	if len(detailBytes) == 0 {
		detailBytes = []byte("{}")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_logs (token_id, role, action, target_type, target_id, status, detail_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		tokenID, role, action, targetType, targetID, status, string(detailBytes),
	)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSkill(row rowScanner) (*Skill, error) {
	var sk Skill
	err := row.Scan(
		&sk.ID, &sk.Project, &sk.Name, &sk.Slug, &sk.Category, &sk.Description,
		&sk.SourceAgent, &sk.SourcePath, &sk.OriginType, &sk.PublishStatus,
		&sk.ActiveVersion, &sk.Revision, &sk.CreatedAt, &sk.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sk, nil
}

func projectACLClause(col string, allowed []string) (string, []any) {
	if len(allowed) == 0 {
		return "", nil
	}
	for _, p := range allowed {
		if p == "*" {
			return "", nil
		}
	}
	placeholders := make([]string, len(allowed))
	args := make([]any, len(allowed))
	for i, p := range allowed {
		placeholders[i] = "?"
		args[i] = p
	}
	return fmt.Sprintf("%s IN (%s)", col, strings.Join(placeholders, ",")), args
}

func nonNilSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
