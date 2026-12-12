package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// WikiArticle represents a Wiki knowledge article.
type WikiArticle struct {
	ID          string    `json:"wiki_id"`
	Workspace   string    `json:"workspace"`
	Slug        string    `json:"slug"`
	Title       string    `json:"title"`
	Category    string    `json:"category"`
	Status      string    `json:"status"`
	StoragePath string    `json:"storage_path"`
	Summary     string    `json:"summary"`
	Revision    int       `json:"revision"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Domains     []string  `json:"domains,omitempty"`
}

const wikiCols = `id, workspace, slug, title, category, status, storage_path, summary, revision, created_at, updated_at`

// WikiSourceRef links a Wiki article to an originating Skill version.
type WikiSourceRef struct {
	SkillID      string `json:"skill_id"`
	SkillVersion string `json:"skill_version"`
	Note         string `json:"note,omitempty"`
}

// WikiConflict records a detected contradiction or overlap requiring review.
type WikiConflict struct {
	ID                  string     `json:"id"`
	WikiID              string     `json:"wiki_id"`
	Description         string     `json:"description"`
	ConflictingSkillIDs []string   `json:"conflicting_skill_ids"`
	Status              string     `json:"status"`
	CreatedAt           time.Time  `json:"created_at"`
	ResolvedAt          *time.Time `json:"resolved_at,omitempty"`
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
	// Domains replaces the article's domains when non-nil.
	Domains []string
	// Author and Note are recorded in wiki_revisions.
	Author string
	Note   string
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
		if art.Workspace == "" {
			art.Workspace = DefaultWorkspace
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO wiki_articles (`+wikiCols+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			art.ID, art.Workspace, art.Slug, art.Title, art.Category, art.Status, art.StoragePath, art.Summary, art.Revision, art.CreatedAt.UTC(), art.UpdatedAt.UTC(),
		)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				if strings.Contains(err.Error(), "storage_path") {
					// Do not reveal which workspace holds the file.
					return nil, fmt.Errorf("%w: wiki file %s is already used; choose another slug or category", ErrConflict, art.StoragePath)
				}
				return nil, fmt.Errorf("%w: wiki slug %q already exists in workspace %s; choose another slug", ErrConflict, art.Slug, art.Workspace)
			}
			return nil, err
		}
	} else {
		var currentRev int
		var existingID, existingWS string
		var createdAt time.Time
		if art.Workspace == "" {
			return nil, errors.New("workspace is required to update a wiki article")
		}
		err := tx.QueryRowContext(ctx, `SELECT id, revision, workspace, created_at FROM wiki_articles WHERE workspace = ? AND slug = ?`, art.Workspace, art.Slug).Scan(&existingID, &currentRev, &existingWS, &createdAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if p.ExpectedRevision > 0 && currentRev != p.ExpectedRevision {
			return nil, fmt.Errorf("%w: revision mismatch for %q (expected %d, current %d)", ErrConflict, art.Slug, p.ExpectedRevision, currentRev)
		}
		if art.Workspace != "" && art.Workspace != existingWS {
			return nil, ErrNotFound
		}
		art.Workspace = existingWS
		art.CreatedAt = createdAt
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
		err := tx.QueryRowContext(ctx, `SELECT id FROM wiki_articles WHERE slug = ? AND workspace = ?`, relSlug, art.Workspace).Scan(&targetID)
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

	if p.Domains != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM wiki_domains WHERE wiki_id = ?`, art.ID); err != nil {
			return nil, err
		}
		for _, d := range p.Domains {
			id, err := ensureDomainTx(ctx, tx, d)
			if err != nil {
				return nil, err
			}
			if id != "" {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO wiki_domains (wiki_id, domain_id) VALUES (?, ?)`, art.ID, id); err != nil {
					return nil, err
				}
			}
		}
	}

	art.Domains = nil
	if rows, err := tx.QueryContext(ctx, `SELECT domain_id FROM wiki_domains WHERE wiki_id = ? ORDER BY domain_id`, art.ID); err == nil {
		for rows.Next() {
			var d string
			if rows.Scan(&d) == nil {
				art.Domains = append(art.Domains, d)
			}
		}
		_ = rows.Close()
	}

	refsJSON, _ := marshalJSON(nonNilRefs(p.SourceRefs))
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO wiki_revisions (wiki_id, revision, title, summary, status, content_sha256, source_refs_json, author, note, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		art.ID, art.Revision, art.Title, art.Summary, art.Status, sha256Hex(p.Content), refsJSON, p.Author, p.Note, art.UpdatedAt.UTC(),
	); err != nil {
		return nil, err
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

// GetWikiArticleBySlug retrieves a Wiki article and its source references by
// workspace and slug (slugs are unique per workspace).
func (s *Store) GetWikiArticleBySlug(ctx context.Context, workspace, slug string) (*WikiArticle, []WikiSourceRef, []string, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+wikiCols+`
		FROM wiki_articles WHERE workspace = ? AND slug = ?`, workspace, slug)
	art, err := scanWikiArticle(row)
	if err != nil {
		return nil, nil, nil, err
	}
	return s.loadWikiRelations(ctx, art)
}

// WikiSlugWorkspaces lists the workspaces visible through acl that have an
// article with this slug, so callers can resolve a slug given without a
// workspace (exactly one match) or ask for one (several).
func (s *Store) WikiSlugWorkspaces(ctx context.Context, slug string, acl *ACL) ([]string, error) {
	q := `SELECT workspace FROM wiki_articles WHERE slug = ?`
	args := []any{slug}
	if cond, cargs := acl.clause("workspace", ""); cond != "" {
		q += " AND " + cond
		args = append(args, cargs...)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY workspace`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ws string
		if err := rows.Scan(&ws); err != nil {
			return nil, err
		}
		out = append(out, ws)
	}
	return out, rows.Err()
}

// GetWikiArticleByID retrieves a Wiki article and its source references by ID.
func (s *Store) GetWikiArticleByID(ctx context.Context, wikiID string) (*WikiArticle, []WikiSourceRef, []string, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+wikiCols+`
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
		WHERE wl.from_wiki_id = ? AND w.workspace = ?
		UNION
		SELECT w.slug FROM wiki_links wl
		JOIN wiki_articles w ON w.id = wl.from_wiki_id
		WHERE wl.to_wiki_id = ? AND w.workspace = ?`, art.ID, art.Workspace, art.ID, art.Workspace)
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
	if err := linkRows.Err(); err != nil {
		return nil, nil, nil, err
	}
	if doms, err := s.WikiDomainsMap(ctx, []string{art.ID}); err == nil {
		art.Domains = doms[art.ID]
	}
	return art, refs, related, nil
}

// ListAllWikiArticles returns every Wiki article ordered by category and title (internal use).
func (s *Store) ListAllWikiArticles(ctx context.Context) ([]WikiArticle, error) {
	return s.ListWikiArticles(ctx, nil)
}

// ListWikiArticles returns Wiki articles visible under acl ordered by category and title.
func (s *Store) ListWikiArticles(ctx context.Context, acl *ACL) ([]WikiArticle, error) {
	query := `SELECT ` + wikiCols + ` FROM wiki_articles`
	cond, args := acl.clause("workspace", "")
	if cond != "" {
		query += " WHERE " + cond
	}
	query += " ORDER BY category, title"
	rows, err := s.db.QueryContext(ctx, query, args...)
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
	Query     string
	Category  string
	Status    string
	Workspace string
	Domains   []string // expanded domain IDs; matches any
	ACL       *ACL
	Limit     int
}

// SearchWiki performs FTS5 trigram search (with LIKE fallback for <3-rune queries) across Wiki articles.
func (s *Store) SearchWiki(ctx context.Context, f SearchWikiFilter) ([]WikiSearchResult, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	q := strings.TrimSpace(f.Query)
	terms := ExtractTerms(q)
	if len(terms) > 1 {
		return s.searchWikiByTerms(ctx, f, terms)
	}
	useFTS := q != "" && utf8.RuneCountInString(q) >= 3

	var conds []string
	var args []any
	var baseQuery string

	if useFTS {
		ftsQuery := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
		baseQuery = `
			SELECT ` + prefixCols("w", wikiCols) + `
			FROM wiki_fts fts
			JOIN wiki_articles w ON w.id = fts.wiki_id`
		conds = append(conds, "wiki_fts MATCH ?")
		args = append(args, ftsQuery)
	} else {
		baseQuery = `
			SELECT ` + prefixCols("w", wikiCols) + `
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
	c2, a2 := f.wikiConds()
	conds = append(conds, c2...)
	args = append(args, a2...)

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

	return s.decorateWiki(ctx, results)
}

func (f *SearchWikiFilter) wikiConds() ([]string, []any) {
	var conds []string
	var args []any
	if f.Workspace != "" {
		conds = append(conds, "w.workspace = ?")
		args = append(args, f.Workspace)
	}
	if len(f.Domains) > 0 {
		conds = append(conds, "EXISTS (SELECT 1 FROM wiki_domains wd WHERE wd.wiki_id = w.id AND wd.domain_id IN ("+placeholders(len(f.Domains))+"))")
		for _, d := range f.Domains {
			args = append(args, d)
		}
	}
	if c, a := f.ACL.clause("w.workspace", ""); c != "" {
		conds = append(conds, c)
		args = append(args, a...)
	}
	return conds, args
}

func (s *Store) searchWikiByTerms(ctx context.Context, f SearchWikiFilter, terms []Term) ([]WikiSearchResult, error) {
	var ors []string
	var args []any
	for _, t := range terms {
		p := "%" + escapeLike(t.Text) + "%"
		ors = append(ors, `(lower(w.title) LIKE ? ESCAPE '' OR lower(w.summary) LIKE ? ESCAPE '' OR lower(w.slug) LIKE ? ESCAPE '' OR lower(fts.content) LIKE ? ESCAPE '')`)
		args = append(args, p, p, p, p)
	}
	conds := []string{"(" + strings.Join(ors, " OR ") + ")"}
	if f.Category != "" {
		conds = append(conds, "w.category = ?")
		args = append(args, f.Category)
	}
	if f.Status != "" {
		conds = append(conds, "w.status = ?")
		args = append(args, f.Status)
	}
	c2, a2 := f.wikiConds()
	conds = append(conds, c2...)
	args = append(args, a2...)
	rows, err := s.db.QueryContext(ctx, `SELECT `+prefixCols("w", wikiCols)+`, fts.content
		FROM wiki_articles w JOIN wiki_fts fts ON fts.wiki_id = w.id
		WHERE `+strings.Join(conds, " AND ")+` LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	type scored struct {
		r     WikiSearchResult
		score float64
	}
	var list []scored
	for rows.Next() {
		var content string
		art, err := scanWikiArticle(rows, &content)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		head := strings.ToLower(art.Title + " " + art.Summary + " " + art.Slug)
		body := strings.ToLower(content)
		var sc float64
		for _, t := range terms {
			if strings.Contains(head, t.Text) {
				sc += 3 * t.Weight
			}
			if strings.Contains(body, t.Text) {
				sc += t.Weight
			}
		}
		list = append(list, scored{WikiSearchResult{Article: *art}, sc})
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var results []WikiSearchResult
	for _, it := range list {
		if len(results) >= limit {
			break
		}
		results = append(results, it.r)
	}
	return s.decorateWiki(ctx, results)
}

func (s *Store) decorateWiki(ctx context.Context, results []WikiSearchResult) ([]WikiSearchResult, error) {
	ids := make([]string, len(results))
	for i := range results {
		ids[i] = results[i].Article.ID
	}
	doms, _ := s.WikiDomainsMap(ctx, ids)
	for i := range results {
		results[i].Article.Domains = doms[results[i].Article.ID]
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
	Workspace   string `json:"workspace,omitempty"`
	Description string `json:"description"`
	Suggestion  string `json:"suggestion,omitempty"`
}

// LintWiki checks for missing sources, unresolved conflicts, and stale skill versions.
func (s *Store) LintWiki(ctx context.Context, scope string, acl *ACL) ([]WikiLintIssue, error) {
	if scope == "" {
		scope = "all"
	}
	var issues []WikiLintIssue
	aclCond, aclArgs := acl.clause("w.workspace", "")
	if aclCond == "" {
		aclCond = "1=1"
	}

	if scope == "all" || scope == "sources" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT w.slug, w.workspace FROM wiki_articles w
			LEFT JOIN wiki_sources ws ON ws.wiki_id = w.id
			WHERE w.status != 'archived' AND `+aclCond+`
			GROUP BY w.id HAVING COUNT(ws.skill_id) = 0`, aclArgs...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var slug, ws string
			if err := rows.Scan(&slug, &ws); err == nil {
				issues = append(issues, WikiLintIssue{
					Type:        "missing_source",
					Severity:    "error",
					WikiSlug:    slug,
					Workspace:   ws,
					Description: "Wiki article has no recorded source skill references",
					Suggestion:  "Update the article with valid source_refs or archive it",
				})
			}
		}
		_ = rows.Close()
	}

	if scope == "all" || scope == "conflicts" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT w.slug, w.workspace, wc.description
			FROM wiki_conflicts wc
			JOIN wiki_articles w ON w.id = wc.wiki_id
			WHERE wc.status = 'open' AND `+aclCond, aclArgs...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var slug, ws, desc string
			if err := rows.Scan(&slug, &ws, &desc); err == nil {
				issues = append(issues, WikiLintIssue{
					Type:        "open_conflict",
					Severity:    "warning",
					WikiSlug:    slug,
					Workspace:   ws,
					Description: desc,
					Suggestion:  "Review conflicting skill sources and resolve via wiki_update",
				})
			}
		}
		_ = rows.Close()
	}

	if scope == "all" || scope == "stale" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT w.slug, w.workspace, s.project, s.slug, ws.skill_version, s.active_version
			FROM wiki_sources ws
			JOIN wiki_articles w ON w.id = ws.wiki_id
			JOIN skills s ON s.id = ws.skill_id
			WHERE w.status != 'archived' AND ws.skill_version != s.active_version AND `+aclCond, aclArgs...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var wSlug, wWS, proj, sSlug, citedVer, activeVer string
			if err := rows.Scan(&wSlug, &wWS, &proj, &sSlug, &citedVer, &activeVer); err == nil {
				issues = append(issues, WikiLintIssue{
					Type:        "stale_source",
					Severity:    "info",
					WikiSlug:    wSlug,
					Workspace:   wWS,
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
func (s *Store) CreateIngestSession(ctx context.Context, id, agentName string, skillIDs []string, stagingDir string, expiresAt time.Time, workspace, tokenID string) error {
	idsJSON, _ := json.Marshal(nonNilSlice(skillIDs))
	if workspace == "" {
		workspace = DefaultWorkspace
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO ingest_sessions (id, agent_name, skill_ids_json, staging_dir, status, created_at, expires_at, workspace, token_id)
		VALUES (?, ?, ?, ?, 'active', ?, ?, ?, ?)`,
		id, agentName, string(idsJSON), stagingDir, time.Now().UTC(), expiresAt.UTC(), workspace, tokenID,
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
	Workspace  string
	TokenID    string
}

// GetIngestSession loads an ingest session by ID.
func (s *Store) GetIngestSession(ctx context.Context, id string) (*IngestSessionRow, error) {
	var row IngestSessionRow
	var idsJSON string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, agent_name, skill_ids_json, staging_dir, status, created_at, expires_at, workspace, token_id
		FROM ingest_sessions WHERE id = ?`, id).
		Scan(&row.ID, &row.AgentName, &idsJSON, &row.StagingDir, &row.Status, &row.CreatedAt, &row.ExpiresAt, &row.Workspace, &row.TokenID)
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

func scanWikiArticle(row rowScanner, extra ...any) (*WikiArticle, error) {
	var a WikiArticle
	err := row.Scan(append([]any{
		&a.ID, &a.Workspace, &a.Slug, &a.Title, &a.Category, &a.Status,
		&a.StoragePath, &a.Summary, &a.Revision, &a.CreatedAt, &a.UpdatedAt,
	}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func nonNilRefs(r []WikiSourceRef) []WikiSourceRef {
	if r == nil {
		return []WikiSourceRef{}
	}
	return r
}

// WikiRevision is one entry of an article's change history.
type WikiRevision struct {
	Revision      int             `json:"revision"`
	Title         string          `json:"title"`
	Summary       string          `json:"summary,omitempty"`
	Status        string          `json:"status"`
	ContentSHA256 string          `json:"content_sha256"`
	SourceRefs    []WikiSourceRef `json:"source_refs"`
	Author        string          `json:"author,omitempty"`
	Note          string          `json:"note,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
}

// ListWikiRevisions returns an article's revisions, newest first.
func (s *Store) ListWikiRevisions(ctx context.Context, wikiID string) ([]WikiRevision, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT revision, title, summary, status, content_sha256, source_refs_json, author, note, created_at
		FROM wiki_revisions WHERE wiki_id = ? ORDER BY revision DESC`, wikiID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WikiRevision
	for rows.Next() {
		var r WikiRevision
		var refs string
		if err := rows.Scan(&r.Revision, &r.Title, &r.Summary, &r.Status, &r.ContentSHA256, &refs, &r.Author, &r.Note, &r.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(refs), &r.SourceRefs)
		out = append(out, r)
	}
	return out, rows.Err()
}

// RecentWikiChange is one line of the per-caller change log.
type RecentWikiChange struct {
	Slug      string    `json:"slug"`
	Workspace string    `json:"workspace"`
	Revision  int       `json:"revision"`
	Title     string    `json:"title"`
	Author    string    `json:"author,omitempty"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// RecentWikiChanges lists recent revisions of articles visible under acl.
func (s *Store) RecentWikiChanges(ctx context.Context, acl *ACL, limit int) ([]RecentWikiChange, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT w.slug, w.workspace, r.revision, r.title, r.author, r.note, r.created_at
		FROM wiki_revisions r JOIN wiki_articles w ON w.id = r.wiki_id`
	cond, args := acl.clause("w.workspace", "")
	if cond != "" {
		query += " WHERE " + cond
	}
	query += " ORDER BY r.created_at DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecentWikiChange
	for rows.Next() {
		var c RecentWikiChange
		if err := rows.Scan(&c.Slug, &c.Workspace, &c.Revision, &c.Title, &c.Author, &c.Note, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListIngestSessions lists recent ingest sessions in workspaces visible under acl.
func (s *Store) ListIngestSessions(ctx context.Context, acl *ACL, limit int) ([]IngestSessionRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	query := `SELECT id, agent_name, skill_ids_json, staging_dir, status, created_at, expires_at, workspace, token_id FROM ingest_sessions i`
	var args []any
	if c, a := acl.clause("i.workspace", ""); c != "" {
		query += " WHERE " + c
		args = append(args, a...)
	}
	query += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IngestSessionRow
	for rows.Next() {
		var row IngestSessionRow
		var idsJSON string
		if err := rows.Scan(&row.ID, &row.AgentName, &idsJSON, &row.StagingDir, &row.Status, &row.CreatedAt, &row.ExpiresAt, &row.Workspace, &row.TokenID); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(idsJSON), &row.SkillIDs)
		out = append(out, row)
	}
	return out, rows.Err()
}
