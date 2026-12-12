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
	"sync"
	"time"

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
	// graphSyncMu serializes system-graph syncs (periodic, on demand, and
	// the refresh before a graph read).
	graphSyncMu sync.Mutex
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

		if err := s.applyMigration(ctx, ver, sqlText); err != nil {
			return err
		}
	}
	return nil
}

// fkOffMarker makes a migration run with foreign keys disabled, which SQLite
// requires for table rebuilds (dropping the old table would otherwise
// cascade-delete child rows). Foreign keys are checked before commit.
const fkOffMarker = "-- migrate: foreign_keys=off"

func (s *Store) applyMigration(ctx context.Context, ver int, sqlText string) error {
	// Pin one connection: PRAGMA foreign_keys is per connection and cannot
	// change inside a transaction.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migration %03d: %w", ver, err)
	}
	defer conn.Close()
	fkOff := strings.HasPrefix(strings.TrimSpace(sqlText), fkOffMarker)
	if fkOff {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
			return fmt.Errorf("migration %03d: disable foreign keys: %w", ver, err)
		}
		defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys=ON`) }()
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %d tx: %w", ver, err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, sqlText); err != nil {
		return fmt.Errorf("execute migration %03d: %w", ver, err)
	}
	if fkOff {
		rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			return fmt.Errorf("migration %03d: foreign key check: %w", ver, err)
		}
		bad := rows.Next()
		rows.Close()
		if bad {
			return fmt.Errorf("migration %03d: foreign key check failed; nothing was changed", ver)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, ver); err != nil {
		return fmt.Errorf("record migration %03d: %w", ver, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %d: %w", ver, err)
	}
	return nil
}

// Skill types. policy and prerequisite are resolved differently
// from ordinary knowledge: they are not limited by domain selection or max_results.
const (
	TypeKnowledge       = "knowledge"
	TypeProcedure       = "procedure"
	TypeBestPractice    = "best-practice"
	TypeTroubleshooting = "troubleshooting"
	TypeWorkflow        = "workflow"
	TypePolicy          = "policy"
	TypePrerequisite    = "prerequisite"
	TypeToolUsage       = "tool-usage"
	TypeLessonLearned   = "lesson-learned"
)

// SkillTypes lists every valid skill type.
var SkillTypes = []string{
	TypeKnowledge, TypeProcedure, TypeBestPractice, TypeTroubleshooting, TypeWorkflow,
	TypePolicy, TypePrerequisite, TypeToolUsage, TypeLessonLearned,
}

// ValidSkillType reports whether t is a known skill type.
func ValidSkillType(t string) bool {
	for _, v := range SkillTypes {
		if v == t {
			return true
		}
	}
	return false
}

// AppliesTo holds the conditions under which a skill (typically a policy or
// prerequisite) applies. Empty lists mean "no restriction on this axis".
type AppliesTo struct {
	Projects []string `json:"projects,omitempty"`
	Domains  []string `json:"domains,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
	Agents   []string `json:"agents,omitempty"`
}

// IsEmpty reports whether no condition is set.
func (a AppliesTo) IsEmpty() bool {
	return len(a.Projects) == 0 && len(a.Domains) == 0 && len(a.Keywords) == 0 && len(a.Agents) == 0
}

// Skill represents the logical skill entity.
type Skill struct {
	ID            string    `json:"skill_id"`
	Workspace     string    `json:"workspace"`
	Project       string    `json:"project"`
	Name          string    `json:"name"`
	Slug          string    `json:"slug"`
	Category      string    `json:"category"`
	Description   string    `json:"description"`
	SkillType     string    `json:"type"`
	SourceAgent   string    `json:"source_agent"`
	SourcePath    string    `json:"source_path"`
	OriginType    string    `json:"origin_type"`
	PublishStatus string    `json:"publish_status"`
	ActiveVersion string    `json:"active_version"`
	Revision      int       `json:"revision"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`

	Priority       int        `json:"priority,omitempty"`
	Required       bool       `json:"required,omitempty"`
	AppliesTo      AppliesTo  `json:"applies_to,omitzero"`
	RequiredEnv    []string   `json:"required_env,omitempty"`
	EffectiveAt    *time.Time `json:"effective_at,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	ApprovalStatus string     `json:"approval_status,omitempty"`
	ApprovedBy     string     `json:"approved_by,omitempty"`
	ApprovedAt     *time.Time `json:"approved_at,omitempty"`
	// PublishedVersion is the version served via the Skills Extension.
	PublishedVersion string `json:"published_version,omitempty"`
}

// skillColumns is the column list read by scanSkill. Use with an optional table prefix.
func skillColumns(prefix string) string {
	cols := []string{
		"id", "workspace", "project", "name", "slug", "category", "description", "skill_type",
		"source_agent", "source_path", "origin_type", "publish_status", "active_version",
		"revision", "created_at", "updated_at", "priority", "required", "applies_to_json",
		"required_env_json", "effective_at", "expires_at", "approval_status", "approved_by", "approved_at",
		"published_version",
	}
	if prefix != "" {
		for i := range cols {
			cols[i] = prefix + "." + cols[i]
		}
	}
	return strings.Join(cols, ", ")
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
	WikiID    string `json:"wiki_id"`
	Workspace string `json:"workspace,omitempty"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
}

// SkillSearchResult holds a single search hit for skill_search.
type SkillSearchResult struct {
	Skill         Skill            `json:"skill"`
	RequiredTools []string         `json:"required_tools"`
	Tags          []string         `json:"tags"`
	Domains       []string         `json:"domains,omitempty"`
	RelatedWiki   []RelatedWikiRef `json:"related_wiki,omitempty"`
	// Score and MatchedTerms are set for multi-term (natural-language) queries.
	Score        float64  `json:"score,omitempty"`
	MatchedTerms []string `json:"matched_terms,omitempty"`
}

// RegisterSkillParams contains all records needed to persist a newly registered skill.
type RegisterSkillParams struct {
	Skill   Skill
	Version SkillVersion
	Files   []SkillFile
	// Domains are domain IDs (slugs); unknown IDs are created.
	Domains []string
}

// RegisterSkill inserts a new skill, its initial version, files, and FTS5 index entry atomically.
func (s *Store) RegisterSkill(ctx context.Context, params RegisterSkillParams) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	sk := params.Skill
	if sk.Workspace == "" {
		sk.Workspace = DefaultWorkspace
	}
	if sk.SkillType == "" {
		sk.SkillType = TypeKnowledge
	}
	if sk.ApprovalStatus == "" {
		sk.ApprovalStatus = "none"
	}
	if err := ensureProjectTx(ctx, tx, sk.Project, sk.Workspace); err != nil {
		return err
	}
	appliesJSON, _ := json.Marshal(sk.AppliesTo)
	envJSON, _ := json.Marshal(nonNilSlice(sk.RequiredEnv))
	_, err = tx.ExecContext(ctx, `
		INSERT INTO skills (
			id, workspace, project, name, slug, category, description, skill_type,
			source_agent, source_path, origin_type, publish_status,
			active_version, revision, created_at, updated_at,
			priority, required, applies_to_json, required_env_json,
			effective_at, expires_at, approval_status
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sk.ID, sk.Workspace, sk.Project, sk.Name, sk.Slug,
		sk.Category, sk.Description, sk.SkillType, sk.SourceAgent,
		sk.SourcePath, sk.OriginType, sk.PublishStatus,
		sk.ActiveVersion, sk.Revision,
		sk.CreatedAt.UTC(), sk.UpdatedAt.UTC(),
		sk.Priority, boolInt(sk.Required), string(appliesJSON), string(envJSON),
		sk.EffectiveAt, sk.ExpiresAt, sk.ApprovalStatus,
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

	if err := setSkillDomainsTx(ctx, tx, sk.ID, params.Domains); err != nil {
		return err
	}
	if err := upsertSkillFTS(ctx, tx, sk, params.Version); err != nil {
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
		SELECT `+skillColumns("")+`
		FROM skills WHERE project = ? AND slug = ?`, project, slug)
	return scanSkill(row)
}

// GetSkillByID looks up a skill by its ID.
func (s *Store) GetSkillByID(ctx context.Context, skillID string) (*Skill, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+skillColumns("")+`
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

// ListCategories returns skill counts grouped by legacy category, limited to visible skills.
func (s *Store) ListCategories(ctx context.Context, acl *ACL) ([]CategoryCount, error) {
	query := `SELECT category, COUNT(*) FROM skills`
	cond, args := acl.clause("workspace", "project")
	if cond != "" {
		query += " WHERE " + cond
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

// ProjectCount holds a project name, its workspace, and skill count.
type ProjectCount struct {
	Project   string `json:"project"`
	Workspace string `json:"workspace"`
	Count     int    `json:"count"`
}

// ListProjects returns visible projects and their skill counts.
func (s *Store) ListProjects(ctx context.Context, acl *ACL) ([]ProjectCount, error) {
	query := `SELECT p.name, p.workspace, (SELECT COUNT(*) FROM skills s WHERE s.project = p.name) FROM projects p`
	cond, args := acl.clause("p.workspace", "p.name")
	if cond != "" {
		query += " WHERE " + cond
	}
	query += " ORDER BY p.workspace, p.name"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ProjectCount
	for rows.Next() {
		var p ProjectCount
		if err := rows.Scan(&p.Project, &p.Workspace, &p.Count); err != nil {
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

// GetServerCounts returns aggregate counts limited to rows visible under acl
// (nil = everything), so counts never reveal other workspaces' content.
func (s *Store) GetServerCounts(ctx context.Context, acl *ACL) (*ServerCounts, error) {
	var c ServerCounts
	skillCond, skillArgs := acl.clause("s.workspace", "s.project")
	wikiCond, wikiArgs := acl.clause("w.workspace", "")
	if skillCond == "" {
		skillCond = "1=1"
	}
	if wikiCond == "" {
		wikiCond = "1=1"
	}
	queries := []struct {
		sql  string
		args []any
		dest *int
	}{
		{`SELECT COUNT(*) FROM skills s WHERE ` + skillCond, skillArgs, &c.SkillCount},
		{`SELECT COUNT(*) FROM skill_versions v JOIN skills s ON s.id = v.skill_id WHERE ` + skillCond, skillArgs, &c.SkillVersionCount},
		{`SELECT COUNT(*) FROM wiki_articles w WHERE ` + wikiCond, wikiArgs, &c.WikiArticleCount},
		{`SELECT COUNT(*) FROM ingest_sessions WHERE status = 'active'`, nil, &c.ActiveIngestCount},
		{`SELECT COUNT(*) FROM wiki_conflicts wc JOIN wiki_articles w ON w.id = wc.wiki_id WHERE wc.status = 'open' AND ` + wikiCond, wikiArgs, &c.OpenConflictCount},
	}
	for _, q := range queries {
		if err := s.db.QueryRowContext(ctx, q.sql, q.args...).Scan(q.dest); err != nil {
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

func scanSkill(row rowScanner, extra ...any) (*Skill, error) {
	var sk Skill
	var required int
	var appliesJSON, envJSON string
	var effectiveAt, expiresAt, approvedAt sql.NullTime
	dest := []any{
		&sk.ID, &sk.Workspace, &sk.Project, &sk.Name, &sk.Slug, &sk.Category, &sk.Description, &sk.SkillType,
		&sk.SourceAgent, &sk.SourcePath, &sk.OriginType, &sk.PublishStatus,
		&sk.ActiveVersion, &sk.Revision, &sk.CreatedAt, &sk.UpdatedAt,
		&sk.Priority, &required, &appliesJSON, &envJSON, &effectiveAt, &expiresAt,
		&sk.ApprovalStatus, &sk.ApprovedBy, &approvedAt, &sk.PublishedVersion,
	}
	err := row.Scan(append(dest, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sk.Required = required != 0
	_ = json.Unmarshal([]byte(appliesJSON), &sk.AppliesTo)
	_ = json.Unmarshal([]byte(envJSON), &sk.RequiredEnv)
	sk.EffectiveAt = nullTimePtr(effectiveAt)
	sk.ExpiresAt = nullTimePtr(expiresAt)
	sk.ApprovedAt = nullTimePtr(approvedAt)
	return &sk, nil
}

func nullTimePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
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

// DB exposes the underlying database handle (for tests and maintenance).
func (s *Store) DB() *sql.DB { return s.db }
