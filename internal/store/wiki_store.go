package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// WikiArticle represents a Wiki knowledge article.
type WikiArticle struct {
	ID          string    `json:"wiki_id"`
	Slug        string    `json:"slug"`
	Title       string    `json:"title"`
	Category    string    `json:"category"`
	Status      string    `json:"status"`
	StoragePath string    `json:"storage_path"`
	Summary     string    `json:"summary"`
	Revision    int       `json:"revision"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// WikiSourceRef links a Wiki article to an originating Skill version.
type WikiSourceRef struct {
	SkillID      string `json:"skill_id"`
	SkillVersion string `json:"skill_version"`
	Note         string `json:"note,omitempty"`
}

// WikiConflict records a detected contradiction or overlap requiring review.
type WikiConflict struct {
	ID                   string     `json:"id"`
	WikiID               string     `json:"wiki_id"`
	Description          string     `json:"description"`
	ConflictingSkillIDs  []string   `json:"conflicting_skill_ids"`
	Status               string     `json:"status"`
	CreatedAt            time.Time  `json:"created_at"`
	ResolvedAt           *time.Time `json:"resolved_at,omitempty"`
}

// WikiSearchResult holds a single hit from wiki_search.
type WikiSearchResult struct {
	Article        WikiArticle `json:"article"`
	SourceSkillIDs []string    `json:"source_skill_ids"`
}

// SaveWikiParams bundles an article and its relations for atomic persistence.
type SaveWikiParams struct {
	Article          WikiArticle
	Content          string
	SourceRefs       []WikiSourceRef
	RelatedSlugs     []string
	ExpectedRevision int // Used on update for optimistic locking; 0 on create.
	IsUpdate         bool
}

// SaveWikiArticle creates or updates a Wiki article, its sources, links, and FTS5 entry atomically.
func (s *Store) SaveWikiArticle(ctx context.Context, p SaveWikiParams) (*WikiArticle, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	saved, err := saveWikiArticleTx(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return saved, nil
}

// SaveWikiBatch atomically saves multiple Wiki articles and optional conflicts in a single SQLite transaction.
func (s *Store) SaveWikiBatch(ctx context.Context, items []SaveWikiParams, conflicts []WikiConflict) ([]WikiArticle, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	savedList := make([]WikiArticle, 0, len(items))
	for _, item := range items {
		saved, err := saveWikiArticleTx(ctx, tx, item)
		if err != nil {
			return nil, err
		}
		savedList = append(savedList, *saved)
	}

	for _, c := range conflicts {
		skillIDsJSON, _ := json.Marshal(nonNilSlice(c.ConflictingSkillIDs))
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO wiki_conflicts (id, wiki_id, description, conflicting_skill_ids_json, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			c.ID, c.WikiID, c.Description, string(skillIDsJSON), c.Status, c.CreatedAt.UTC(),
		); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE wiki_articles SET status = 'conflict_review' WHERE id = ?`, c.WikiID); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return savedList, nil
}

func saveWikiArticleTx(ctx context.Context, tx *sql.Tx, p SaveWikiParams) (*WikiArticle, error) {
	now := time.Now().UTC()
	art := p.Article

	if !p.IsUpdate {
		art.Revision = 1
		if art.CreatedAt.IsZero() {
			art.CreatedAt = now
		}
		art.UpdatedAt = now
		_, err := tx.ExecContext(ctx, `
			INSERT INTO wiki_articles (id, slug, title, category, status, storage_path, summary, revision, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			art.ID, art.Slug, art.Title, art.Category, art.Status, art.StoragePath, art.Summary, art.Revision, art.CreatedAt.UTC(), art.UpdatedAt.UTC(),
		)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				return nil, fmt.Errorf("%w: wiki article %q already exists", ErrConflict, art.Slug)
			}
			return nil, err
		}
	} else {
		var currentRev int
		var existingID string
		err := tx.QueryRowContext(ctx, `SELECT id, revision FROM wiki_articles WHERE slug = ?`, art.Slug).Scan(&existingID, &currentRev)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if p.ExpectedRevision > 0 && currentRev != p.ExpectedRevision {
			return nil, fmt.Errorf("%w: revision mismatch for %q (expected %d, current %d)", ErrConflict, art.Slug, p.ExpectedRevision, currentRev)
		}
		art.ID = existingID
		art.Revision = currentRev + 1
		art.UpdatedAt = now
		_, err = tx.ExecContext(ctx, `
			UPDATE wiki_articles
			SET title = ?, category = ?, status = ?, storage_path = ?, summary = ?, revision = ?, updated_at = ?
			WHERE id = ?`,
			art.Title, art.Category, art.Status, art.StoragePath, art.Summary, art.Revision, art.UpdatedAt.UTC(), art.ID,
		)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM wiki_sources WHERE wiki_id = ?`, art.ID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM wiki_links WHERE from_wiki_id = ?`, art.ID); err != nil {
			return nil, err
		}
	}

	for _, ref := range p.SourceRefs {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO wiki_sources (wiki_id, skill_id, skill_version, note)
			VALUES (?, ?, ?, ?)`,
			art.ID, ref.SkillID, ref.SkillVersion, ref.Note,
		); err != nil {
			return nil, err
		}
	}

	for _, relSlug := range p.RelatedSlugs {
		var targetID string
		err := tx.QueryRowContext(ctx, `SELECT id FROM wiki_articles WHERE slug = ?`, relSlug).Scan(&targetID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if targetID == art.ID {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO wiki_links (from_wiki_id, to_wiki_id, link_type)
			VALUES (?, ?, 'related')`,
			art.ID, targetID,
		); err != nil {
			return nil, err
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM wiki_fts WHERE wiki_id = ?`, art.ID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO wiki_fts (wiki_id, slug, title, category, summary, content)
		VALUES (?, ?, ?, ?, ?, ?)`,
		art.ID, art.Slug, art.Title, art.Category, art.Summary, p.Content,
	); err != nil {
		return nil, err
	}

	return &art, nil
}

// GetWikiArticleBySlug retrieves a Wiki article and its source references by slug.
func (s *Store) GetWikiArticleBySlug(ctx context.Context, slug string) (*WikiArticle, []WikiSourceRef, []string, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, slug, title, category, status, storage_path, summary, revision, created_at, updated_at
		FROM wiki_articles WHERE slug = ?`, slug)
	art, err := scanWikiArticle(row)
	if err != nil {
		return nil, nil, nil, err
	}
	return s.loadWikiRelations(ctx, art)
}

// GetWikiArticleByID retrieves a Wiki article and its source references by ID.
func (s *Store) GetWikiArticleByID(ctx context.Context, wikiID string) (*WikiArticle, []WikiSourceRef, []string, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, slug, title, category, status, storage_path, summary, revision, created_at, updated_at
		FROM wiki_articles WHERE id = ?`, wikiID)
	art, err := scanWikiArticle(row)
	if err != nil {
		return nil, nil, nil, err
	}
	return s.loadWikiRelations(ctx, art)
}

func (s *Store) loadWikiRelations(ctx context.Context, art *WikiArticle) (*WikiArticle, []WikiSourceRef, []string, error) {
	srcRows, err := s.db.QueryContext(ctx, `SELECT skill_id, skill_version, note FROM wiki_sources WHERE wiki_id = ? ORDER BY skill_id`, art.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer srcRows.Close()

	var refs []WikiSourceRef
	for srcRows.Next() {
		var r WikiSourceRef
		if err := srcRows.Scan(&r.SkillID, &r.SkillVersion, &r.Note); err != nil {
			return nil, nil, nil, err
		}
		refs = append(refs, r)
	}
	if err := srcRows.Err(); err != nil {
		return nil, nil, nil, err
	}

	linkRows, err := s.db.QueryContext(ctx, `
		SELECT w.slug FROM wiki_links wl
		JOIN wiki_articles w ON w.id = wl.to_wiki_id
		WHERE wl.from_wiki_id = ?
		UNION
		SELECT w.slug FROM wiki_links wl
		JOIN wiki_articles w ON w.id = wl.from_wiki_id
		WHERE wl.to_wiki_id = ?`, art.ID, art.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer linkRows.Close()

	var related []string
	for linkRows.Next() {
		var slug string
		if err := linkRows.Scan(&slug); err != nil {
			return nil, nil, nil, err
		}
		related = append(related, slug)
	}
	return art, refs, related, linkRows.Err()
}

// ListAllWikiArticles returns all active/conflict_review Wiki articles ordered by category and title.
func (s *Store) ListAllWikiArticles(ctx context.Context) ([]WikiArticle, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, slug, title, category, status, storage_path, summary, revision, created_at, updated_at
		FROM wiki_articles ORDER BY category, title`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []WikiArticle
	for rows.Next() {
		art, err := scanWikiArticle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *art)
	}
	return out, rows.Err()
}

// SearchWikiFilter defines parameters for wiki_search.
type SearchWikiFilter struct {
	Query    string
	Category string
	Status   string
	Limit    int
}

// SearchWiki performs FTS5 trigram search (with LIKE fallback for <3-rune queries) across Wiki articles.
func (s *Store) SearchWiki(ctx context.Context, f SearchWikiFilter) ([]WikiSearchResult, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	q := strings.TrimSpace(f.Query)
	useFTS := q != "" && utf8.RuneCountInString(q) >= 3

	var conds []string
	var args []any
	var baseQuery string

	if useFTS {
		ftsQuery := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
		baseQuery = `
			SELECT w.id, w.slug, w.title, w.category, w.status, w.storage_path, w.summary, w.revision, w.created_at, w.updated_at
			FROM wiki_fts fts
			JOIN wiki_articles w ON w.id = fts.wiki_id`
		conds = append(conds, "wiki_fts MATCH ?")
		args = append(args, ftsQuery)
	} else {
		baseQuery = `
			SELECT w.id, w.slug, w.title, w.category, w.status, w.storage_path, w.summary, w.revision, w.created_at, w.updated_at
			FROM wiki_articles w`
		if q != "" {
			likePat := "%" + escapeLike(q) + "%"
			conds = append(conds, "(w.title LIKE ? ESCAPE '\\' OR w.summary LIKE ? ESCAPE '\\' OR w.slug LIKE ? ESCAPE '\\' OR w.category LIKE ? ESCAPE '\\')")
			args = append(args, likePat, likePat, likePat, likePat)
		}
	}

	if f.Category != "" {
		conds = append(conds, "w.category = ?")
		args = append(args, f.Category)
	}
	if f.Status != "" {
		conds = append(conds, "w.status = ?")
		args = append(args, f.Status)
	}

	if len(conds) > 0 {
		baseQuery += " WHERE " + strings.Join(conds, " AND ")
	}
	if useFTS {
		baseQuery += " ORDER BY bm25(wiki_fts), w.updated_at DESC LIMIT ?"
	} else {
		baseQuery += " ORDER BY w.updated_at DESC LIMIT ?"
	}
	args = append(args, f.Limit)

	rows, err := s.db.QueryContext(ctx, baseQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []WikiSearchResult
	for rows.Next() {
		art, err := scanWikiArticle(rows)
		if err != nil {
			return nil, err
		}
		results = append(results, WikiSearchResult{Article: *art})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range results {
		srcRows, err := s.db.QueryContext(ctx, `SELECT DISTINCT skill_id FROM wiki_sources WHERE wiki_id = ?`, results[i].Article.ID)
		if err == nil {
			for srcRows.Next() {
				var sid string
				if err := srcRows.Scan(&sid); err == nil {
					results[i].SourceSkillIDs = append(results[i].SourceSkillIDs, sid)
				}
			}
			_ = srcRows.Close()
		}
	}
	return results, nil
}

// WikiLintIssue represents a single integrity issue detected by wiki_lint.
type WikiLintIssue struct {
	Type        string `json:"type"`
	Severity    string `json:"severity"`
	WikiSlug    string `json:"wiki_slug,omitempty"`
	Description string `json:"description"`
	Suggestion  string `json:"suggestion,omitempty"`
}

// LintWiki checks for missing sources, unresolved conflicts, and stale skill versions.
func (s *Store) LintWiki(ctx context.Context, scope string) ([]WikiLintIssue, error) {
	if scope == "" {
		scope = "all"
	}
	var issues []WikiLintIssue

	if scope == "all" || scope == "sources" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT w.slug FROM wiki_articles w
			LEFT JOIN wiki_sources ws ON ws.wiki_id = w.id
			WHERE w.status != 'archived'
			GROUP BY w.id HAVING COUNT(ws.skill_id) = 0`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var slug string
			if err := rows.Scan(&slug); err == nil {
				issues = append(issues, WikiLintIssue{
					Type:        "missing_source",
					Severity:    "error",
					WikiSlug:    slug,
					Description: "Wiki article has no recorded source skill references",
					Suggestion:  "Update the article with valid source_refs or archive it",
				})
			}
		}
		_ = rows.Close()
	}

	if scope == "all" || scope == "conflicts" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT w.slug, wc.description
			FROM wiki_conflicts wc
			JOIN wiki_articles w ON w.id = wc.wiki_id
			WHERE wc.status = 'open'`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var slug, desc string
			if err := rows.Scan(&slug, &desc); err == nil {
				issues = append(issues, WikiLintIssue{
					Type:        "open_conflict",
					Severity:    "warning",
					WikiSlug:    slug,
					Description: desc,
					Suggestion:  "Review conflicting skill sources and resolve via wiki_update",
				})
			}
		}
		_ = rows.Close()
	}

	if scope == "all" || scope == "stale" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT w.slug, s.project, s.slug, ws.skill_version, s.active_version
			FROM wiki_sources ws
			JOIN wiki_articles w ON w.id = ws.wiki_id
			JOIN skills s ON s.id = ws.skill_id
			WHERE w.status != 'archived' AND ws.skill_version != s.active_version`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var wSlug, proj, sSlug, citedVer, activeVer string
			if err := rows.Scan(&wSlug, &proj, &sSlug, &citedVer, &activeVer); err == nil {
				issues = append(issues, WikiLintIssue{
					Type:        "stale_source",
					Severity:    "info",
					WikiSlug:    wSlug,
					Description: fmt.Sprintf("Cites %s/%s v%s, but active version is v%s", proj, sSlug, citedVer, activeVer),
					Suggestion:  "Re-ingest the updated skill version and update the Wiki article",
				})
			}
		}
		_ = rows.Close()
	}

	return issues, nil
}

// CreateIngestSession persists a new ingest transaction session.
func (s *Store) CreateIngestSession(ctx context.Context, id, agentName string, skillIDs []string, stagingDir string, expiresAt time.Time) error {
	idsJSON, _ := json.Marshal(nonNilSlice(skillIDs))
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO ingest_sessions (id, agent_name, skill_ids_json, staging_dir, status, created_at, expires_at)
		VALUES (?, ?, ?, ?, 'active', ?, ?)`,
		id, agentName, string(idsJSON), stagingDir, time.Now().UTC(), expiresAt.UTC(),
	)
	return err
}

// IngestSessionRow represents a persisted ingest session.
type IngestSessionRow struct {
	ID         string
	AgentName  string
	SkillIDs   []string
	StagingDir string
	Status     string
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

// GetIngestSession loads an ingest session by ID.
func (s *Store) GetIngestSession(ctx context.Context, id string) (*IngestSessionRow, error) {
	var row IngestSessionRow
	var idsJSON string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, agent_name, skill_ids_json, staging_dir, status, created_at, expires_at
		FROM ingest_sessions WHERE id = ?`, id).
		Scan(&row.ID, &row.AgentName, &idsJSON, &row.StagingDir, &row.Status, &row.CreatedAt, &row.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(idsJSON), &row.SkillIDs)
	return &row, nil
}

// UpdateIngestSessionStatus updates the status of an ingest session.
func (s *Store) UpdateIngestSessionStatus(ctx context.Context, id, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ingest_sessions SET status = ? WHERE id = ?`, status, id)
	return err
}

func scanWikiArticle(row rowScanner) (*WikiArticle, error) {
	var a WikiArticle
	err := row.Scan(
		&a.ID, &a.Slug, &a.Title, &a.Category, &a.Status,
		&a.StoragePath, &a.Summary, &a.Revision, &a.CreatedAt, &a.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}
