package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Experience kinds.
var ExperienceKinds = []string{
	"success", "failure", "fix", "test-result", "config", "parameter",
	"hardware-note", "version-issue", "tool-usage", "improvement",
}

// ValidExperienceKind reports whether k is a known experience kind.
func ValidExperienceKind(k string) bool {
	for _, v := range ExperienceKinds {
		if v == k {
			return true
		}
	}
	return false
}

// Experience is something an agent learned while working. It is not
// official knowledge until reviewed (status verified) and incorporated.
type Experience struct {
	ID               string            `json:"experience_id"`
	Workspace        string            `json:"workspace"`
	Project          string            `json:"project,omitempty"`
	Agent            string            `json:"agent,omitempty"`
	Kind             string            `json:"kind"`
	Title            string            `json:"title"`
	Summary          string            `json:"summary,omitempty"`
	Content          string            `json:"content,omitempty"`
	Environment      map[string]string `json:"environment,omitempty"`
	Evidence         string            `json:"evidence,omitempty"`
	Domains          []string          `json:"domains,omitempty"`
	Tags             []string          `json:"tags,omitempty"`
	RelatedSkillIDs  []string          `json:"related_skill_ids,omitempty"`
	RelatedWikiSlugs []string          `json:"related_wiki_slugs,omitempty"`
	Status           string            `json:"status"`
	CreatedBy        string            `json:"created_by,omitempty"`
	ReviewedBy       string            `json:"reviewed_by,omitempty"`
	ReviewNote       string            `json:"review_note,omitempty"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

const experienceCols = `id, workspace, project, agent, kind, title, summary, content, environment_json, evidence,
	domains_json, tags_json, related_skill_ids_json, related_wiki_slugs_json, status, created_by, reviewed_by,
	review_note, created_at, updated_at`

func scanExperience(row rowScanner) (*Experience, error) {
	var e Experience
	var env, doms, tags, skills, wikis string
	err := row.Scan(&e.ID, &e.Workspace, &e.Project, &e.Agent, &e.Kind, &e.Title, &e.Summary, &e.Content, &env, &e.Evidence,
		&doms, &tags, &skills, &wikis, &e.Status, &e.CreatedBy, &e.ReviewedBy, &e.ReviewNote, &e.CreatedAt, &e.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(env), &e.Environment)
	_ = json.Unmarshal([]byte(doms), &e.Domains)
	_ = json.Unmarshal([]byte(tags), &e.Tags)
	_ = json.Unmarshal([]byte(skills), &e.RelatedSkillIDs)
	_ = json.Unmarshal([]byte(wikis), &e.RelatedWikiSlugs)
	return &e, nil
}

// CreateExperience stores a new (unverified) experience and indexes it.
func (s *Store) CreateExperience(ctx context.Context, e Experience) error {
	if e.Status == "" {
		e.Status = "unverified"
	}
	env, _ := marshalJSON(e.Environment)
	if e.Environment == nil {
		env = "{}"
	}
	doms, _ := marshalJSON(nonNilSlice(e.Domains))
	tags, _ := marshalJSON(nonNilSlice(e.Tags))
	skills, _ := marshalJSON(nonNilSlice(e.RelatedSkillIDs))
	wikis, _ := marshalJSON(nonNilSlice(e.RelatedWikiSlugs))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO experiences (`+experienceCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.Workspace, e.Project, e.Agent, e.Kind, e.Title, e.Summary, e.Content, env, e.Evidence,
		doms, tags, skills, wikis, e.Status, e.CreatedBy, e.ReviewedBy, e.ReviewNote, e.CreatedAt.UTC(), e.UpdatedAt.UTC()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO experiences_fts (experience_id, title, summary, content, tags) VALUES (?, ?, ?, ?, ?)`,
		e.ID, e.Title, e.Summary, e.Content, strings.Join(e.Tags, " ")); err != nil {
		return err
	}
	return tx.Commit()
}

// GetExperience loads one experience.
func (s *Store) GetExperience(ctx context.Context, id string) (*Experience, error) {
	return scanExperience(s.db.QueryRowContext(ctx, `SELECT `+experienceCols+` FROM experiences WHERE id = ?`, id))
}

// ExperienceFilter holds search parameters.
type ExperienceFilter struct {
	Query     string
	Workspace string
	Project   string
	Kind      string
	Statuses  []string
	Domains   []string // expanded domain IDs; matches any
	SkillID   string
	ACL       *ACL
	Limit     int
}

// SearchExperiences returns experiences matching the filter, best matches first.
func (s *Store) SearchExperiences(ctx context.Context, f ExperienceFilter) ([]Experience, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	var conds []string
	var args []any
	eq := func(c, v string) {
		if v != "" {
			conds = append(conds, c+" = ?")
			args = append(args, v)
		}
	}
	eq("e.workspace", f.Workspace)
	eq("e.project", f.Project)
	eq("e.kind", f.Kind)
	if len(f.Statuses) > 0 {
		conds = append(conds, "e.status IN ("+placeholders(len(f.Statuses))+")")
		for _, st := range f.Statuses {
			args = append(args, st)
		}
	}
	if len(f.Domains) > 0 {
		conds = append(conds, "EXISTS (SELECT 1 FROM json_each(e.domains_json) WHERE value IN ("+placeholders(len(f.Domains))+"))")
		for _, d := range f.Domains {
			args = append(args, d)
		}
	}
	if f.SkillID != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM json_each(e.related_skill_ids_json) WHERE value = ?)")
		args = append(args, f.SkillID)
	}
	if c, a := f.ACL.clause("e.workspace", "e.project"); c != "" {
		// Workspace-level experiences (empty project) follow workspace access.
		c2, a2 := f.ACL.clause("e.workspace", "")
		conds = append(conds, "(("+c+") OR (e.project = '' AND "+c2+"))")
		args = append(args, a...)
		args = append(args, a2...)
	}

	terms := ExtractTerms(f.Query)
	q := strings.TrimSpace(f.Query)
	var termOrs []string
	switch {
	case len(terms) == 1 && utf8.RuneCountInString(q) >= 3 && strings.ToLower(q) == terms[0].Text:
		conds = append(conds, "e.id IN (SELECT experience_id FROM experiences_fts WHERE experiences_fts MATCH ?)")
		args = append(args, `"`+strings.ReplaceAll(q, `"`, `""`)+`"`)
	case len(terms) > 0:
		for _, t := range terms {
			p := "%" + escapeLike(t.Text) + "%"
			termOrs = append(termOrs, `(lower(e.title) LIKE ? ESCAPE '\' OR lower(e.summary) LIKE ? ESCAPE '\' OR lower(e.content) LIKE ? ESCAPE '\' OR lower(e.tags_json) LIKE ? ESCAPE '\' OR lower(e.domains_json) LIKE ? ESCAPE '\')`)
			args = append(args, p, p, p, p, p)
		}
		conds = append(conds, "("+strings.Join(termOrs, " OR ")+")")
	}

	query := `SELECT ` + prefixCols("e", experienceCols) + ` FROM experiences e`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY e.updated_at DESC LIMIT 500"
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type scored struct {
		e     Experience
		score int
	}
	var list []scored
	for rows.Next() {
		e, err := scanExperience(rows)
		if err != nil {
			return nil, err
		}
		score := 0
		hay := strings.ToLower(e.Title + " " + e.Summary + " " + strings.Join(e.Tags, " ") + " " + strings.Join(e.Domains, " "))
		body := strings.ToLower(e.Content)
		for _, t := range terms {
			if strings.Contains(hay, t.Text) {
				score += 3
			}
			if strings.Contains(body, t.Text) {
				score++
			}
		}
		list = append(list, scored{*e, score})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Stable: keep recency order among equal scores.
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].score > list[j-1].score; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	out := make([]Experience, 0, f.Limit)
	for _, it := range list {
		if len(out) >= f.Limit {
			break
		}
		out = append(out, it.e)
	}
	return out, nil
}

func prefixCols(prefix, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = prefix + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

// ReviewExperience sets an experience's status after review.
func (s *Store) ReviewExperience(ctx context.Context, id, status, reviewer, note string) (*Experience, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE experiences SET status = ?, reviewed_by = ?, review_note = ?, updated_at = ? WHERE id = ?`,
		status, reviewer, note, time.Now().UTC(), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetExperience(ctx, id)
}

// CountExperiences counts experiences by status visible under acl in a workspace.
func (s *Store) CountExperiences(ctx context.Context, workspace, status string, acl *ACL) (int, error) {
	query := `SELECT COUNT(*) FROM experiences e WHERE e.workspace = ? AND e.status = ?`
	args := []any{workspace, status}
	if c, a := acl.clause("e.workspace", ""); c != "" {
		query += " AND " + c
		args = append(args, a...)
	}
	var n int
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&n)
	return n, err
}
