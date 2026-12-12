package store

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"
)

// SkillFilter holds structured filters shared by ListSkills and SearchSkills.
type SkillFilter struct {
	Workspace string
	Project   string
	Category  string
	// Domains are domain IDs; a skill matches if it belongs to any of them.
	// Callers expand descendants and aliases first (see ExpandDomains).
	Domains         []string
	Types           []string
	ExcludeTypes    []string
	Tags            []string
	RequiredTool    string
	MCPServer       string // skills bound to this MCP server (tool_bindings, glob patterns)
	RelatedSkillID  string // skills linked to this skill in either direction
	RelatedWikiSlug string // skills cited by this wiki article
	PublishStatus   string
	Version         string // skills whose active version equals this
	ACL             *ACL
	Limit           int
	Offset          int
}

// ListSkillsFilter is kept as an alias for existing callers.
type ListSkillsFilter = SkillFilter

// SearchSkillsFilter adds a query to SkillFilter.
type SearchSkillsFilter struct {
	SkillFilter
	Query string
}

func (f *SkillFilter) conds(alias string) ([]string, []any) {
	col := func(c string) string { return alias + "." + c }
	var conds []string
	var args []any
	eq := func(c, v string) {
		if v != "" {
			conds = append(conds, col(c)+" = ?")
			args = append(args, v)
		}
	}
	eq("workspace", f.Workspace)
	eq("project", f.Project)
	eq("category", f.Category)
	eq("publish_status", f.PublishStatus)
	eq("active_version", f.Version)
	if len(f.Types) > 0 {
		conds = append(conds, col("skill_type")+" IN ("+placeholders(len(f.Types))+")")
		for _, t := range f.Types {
			args = append(args, t)
		}
	}
	if len(f.ExcludeTypes) > 0 {
		conds = append(conds, col("skill_type")+" NOT IN ("+placeholders(len(f.ExcludeTypes))+")")
		for _, t := range f.ExcludeTypes {
			args = append(args, t)
		}
	}
	if len(f.Domains) > 0 {
		conds = append(conds, "EXISTS (SELECT 1 FROM skill_domains sd WHERE sd.skill_id = "+col("id")+" AND sd.domain_id IN ("+placeholders(len(f.Domains))+"))")
		for _, d := range f.Domains {
			args = append(args, d)
		}
	}
	if f.RequiredTool != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM skill_versions v2, json_each(v2.required_tools_json) WHERE v2.skill_id = "+col("id")+" AND v2.version = "+col("active_version")+" AND value = ?)")
		args = append(args, f.RequiredTool)
	}
	for _, tag := range f.Tags {
		if tag != "" {
			conds = append(conds, "EXISTS (SELECT 1 FROM skill_versions v3, json_each(v3.tags_json) WHERE v3.skill_id = "+col("id")+" AND v3.version = "+col("active_version")+" AND value = ?)")
			args = append(args, tag)
		}
	}
	if f.MCPServer != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM tool_bindings tb WHERE tb.skill_id = "+col("id")+" AND ? GLOB tb.server)")
		args = append(args, strings.ToLower(f.MCPServer))
	}
	if f.RelatedSkillID != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM skill_relations sr WHERE (sr.skill_id = "+col("id")+" AND sr.target_skill_id = ?) OR (sr.target_skill_id = "+col("id")+" AND sr.skill_id = ?))")
		args = append(args, f.RelatedSkillID, f.RelatedSkillID)
	}
	if f.RelatedWikiSlug != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM wiki_sources ws JOIN wiki_articles w ON w.id = ws.wiki_id WHERE ws.skill_id = "+col("id")+" AND w.slug = ? AND w.workspace = "+col("workspace")+")")
		args = append(args, f.RelatedWikiSlug)
	}
	if c, a := f.ACL.clause(col("workspace"), col("project")); c != "" {
		conds = append(conds, c)
		args = append(args, a...)
	}
	return conds, args
}

// ListSkills returns paginated skill metadata matching the filter.
func (s *Store) ListSkills(ctx context.Context, f SkillFilter) ([]Skill, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	conds, args := f.conds("s")
	query := `SELECT ` + skillColumns("s") + ` FROM skills s`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY s.updated_at DESC LIMIT ? OFFSET ?"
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

// SearchSkills searches skills with structured filters and a query.
// A single-term query uses FTS5 trigram (LIKE for <3 runes). A multi-term
// or natural-language query (e.g. a task description in Japanese) is split
// into terms, and skills are ranked by weighted term matches across name,
// tags, description, domains, and SKILL.md content.
func (s *Store) SearchSkills(ctx context.Context, f SearchSkillsFilter) ([]SkillSearchResult, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	q := strings.TrimSpace(f.Query)
	terms := ExtractTerms(q)

	var results []SkillSearchResult
	var err error
	switch {
	case q == "":
		results, err = s.searchSkillsSQL(ctx, f, "", nil)
	case len(terms) > 1:
		results, err = s.searchSkillsByTerms(ctx, f, terms)
	default:
		results, err = s.searchSkillsPhrase(ctx, f, q)
		if err == nil && len(results) == 0 && len(terms) == 1 && terms[0].Text != strings.ToLower(q) {
			results, err = s.searchSkillsByTerms(ctx, f, terms)
		}
	}
	if err != nil {
		return nil, err
	}
	return s.decorateResults(ctx, results)
}

const searchSelect = `SELECT %s, sv.required_tools_json, sv.tags_json
	FROM skills s
	JOIN skill_versions sv ON sv.skill_id = s.id AND sv.version = s.active_version`

func (s *Store) searchSkillsPhrase(ctx context.Context, f SearchSkillsFilter, q string) ([]SkillSearchResult, error) {
	if utf8.RuneCountInString(q) >= 3 {
		ftsQuery := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
		conds, args := f.SkillFilter.conds("s")
		conds = append([]string{"skills_fts MATCH ?"}, conds...)
		args = append([]any{ftsQuery}, args...)
		query := `SELECT ` + skillColumns("s") + `, sv.required_tools_json, sv.tags_json
			FROM skills_fts fts
			JOIN skills s ON s.id = fts.skill_id
			JOIN skill_versions sv ON sv.skill_id = s.id AND sv.version = s.active_version
			WHERE ` + strings.Join(conds, " AND ") + `
			ORDER BY bm25(skills_fts), s.updated_at DESC LIMIT ? OFFSET ?`
		args = append(args, f.Limit, f.Offset)
		return s.scanSearchRows(ctx, query, args)
	}
	likePat := "%" + escapeLike(q) + "%"
	cond := "(s.name LIKE ? ESCAPE '\\' OR s.description LIKE ? ESCAPE '\\' OR s.category LIKE ? ESCAPE '\\' OR sv.tags_json LIKE ? ESCAPE '\\' OR sv.required_tools_json LIKE ? ESCAPE '\\' OR sv.skill_md_content LIKE ? ESCAPE '\\')"
	return s.searchSkillsSQL(ctx, f, cond, []any{likePat, likePat, likePat, likePat, likePat, likePat})
}

func (s *Store) searchSkillsSQL(ctx context.Context, f SearchSkillsFilter, extraCond string, extraArgs []any) ([]SkillSearchResult, error) {
	conds, args := f.conds("s")
	if extraCond != "" {
		conds = append(conds, extraCond)
		args = append(args, extraArgs...)
	}
	query := strings.Replace(searchSelect, "%s", skillColumns("s"), 1)
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY s.updated_at DESC LIMIT ? OFFSET ?"
	args = append(args, f.Limit, f.Offset)
	return s.scanSearchRows(ctx, query, args)
}

func (s *Store) scanSearchRows(ctx context.Context, query string, args []any) ([]SkillSearchResult, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SkillSearchResult
	for rows.Next() {
		var reqToolsJSON, tagsJSON string
		sk, err := scanSkill(rows, &reqToolsJSON, &tagsJSON)
		if err != nil {
			return nil, err
		}
		r := SkillSearchResult{Skill: *sk}
		_ = json.Unmarshal([]byte(reqToolsJSON), &r.RequiredTools)
		_ = json.Unmarshal([]byte(tagsJSON), &r.Tags)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Field weights for term scoring.
const (
	weightName    = 5.0
	weightTags    = 3.0
	weightDesc    = 3.0
	weightDomain  = 2.0
	weightContent = 1.0
)

func (s *Store) searchSkillsByTerms(ctx context.Context, f SearchSkillsFilter, terms []Term) ([]SkillSearchResult, error) {
	// Candidate set: any term appears in any searchable field.
	var ors []string
	var targs []any
	for _, t := range terms {
		p := "%" + escapeLike(t.Text) + "%"
		ors = append(ors, `(lower(s.name) LIKE ? ESCAPE '\' OR lower(s.description) LIKE ? ESCAPE '\' OR lower(sv.tags_json) LIKE ? ESCAPE '\' OR lower(sv.required_tools_json) LIKE ? ESCAPE '\' OR lower(sv.skill_md_content) LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM skill_domains sd JOIN domains d ON d.id = sd.domain_id WHERE sd.skill_id = s.id AND (lower(d.id) LIKE ? ESCAPE '\' OR lower(d.name) LIKE ? ESCAPE '\')))`)
		targs = append(targs, p, p, p, p, p, p, p)
	}
	conds, args := f.conds("s")
	conds = append(conds, "("+strings.Join(ors, " OR ")+")")
	args = append(args, targs...)

	query := strings.Replace(searchSelect, "%s", skillColumns("s")+", sv.skill_md_content", 1)
	query += " WHERE " + strings.Join(conds, " AND ") + " LIMIT 1000"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	type cand struct {
		r       SkillSearchResult
		content string
	}
	var cands []cand
	for rows.Next() {
		var reqToolsJSON, tagsJSON, content string
		sk, err := scanSkill(rows, &content, &reqToolsJSON, &tagsJSON)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		r := SkillSearchResult{Skill: *sk}
		_ = json.Unmarshal([]byte(reqToolsJSON), &r.RequiredTools)
		_ = json.Unmarshal([]byte(tagsJSON), &r.Tags)
		cands = append(cands, cand{r: r, content: strings.ToLower(content)})
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ids := make([]string, len(cands))
	for i := range cands {
		ids[i] = cands[i].r.Skill.ID
	}
	domainText, err := s.skillDomainText(ctx, ids)
	if err != nil {
		return nil, err
	}

	var totalWeight float64
	for _, t := range terms {
		totalWeight += t.Weight
	}
	out := make([]SkillSearchResult, 0, len(cands))
	for _, c := range cands {
		name := strings.ToLower(c.r.Skill.Name + " " + c.r.Skill.Slug)
		desc := strings.ToLower(c.r.Skill.Description)
		tags := strings.ToLower(strings.Join(c.r.Tags, " ") + " " + strings.Join(c.r.RequiredTools, " "))
		dom := domainText[c.r.Skill.ID]
		var score, matchedWeight float64
		var matched []string
		for _, t := range terms {
			var ts float64
			if strings.Contains(name, t.Text) {
				ts += weightName
			}
			if strings.Contains(tags, t.Text) {
				ts += weightTags
			}
			if strings.Contains(desc, t.Text) {
				ts += weightDesc
			}
			if strings.Contains(dom, t.Text) {
				ts += weightDomain
			}
			if strings.Contains(c.content, t.Text) {
				ts += weightContent
			}
			if ts > 0 {
				score += ts * t.Weight
				matchedWeight += t.Weight
				matched = append(matched, t.Text)
			}
		}
		if score == 0 {
			continue
		}
		// Reward covering more of the query, not just repeating one term.
		score *= 0.5 + matchedWeight/totalWeight
		c.r.Score = float64(int(score*100)) / 100
		c.r.MatchedTerms = matched
		out = append(out, c.r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Skill.UpdatedAt.After(out[j].Skill.UpdatedAt)
	})
	if f.Offset > 0 {
		if f.Offset >= len(out) {
			return nil, nil
		}
		out = out[f.Offset:]
	}
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

// skillDomainText returns, per skill, its domain IDs and names (lowercased) for scoring.
func (s *Store) skillDomainText(ctx context.Context, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT sd.skill_id, d.id, d.name FROM skill_domains sd JOIN domains d ON d.id = sd.domain_id
		WHERE sd.skill_id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sid, did, name string
		if err := rows.Scan(&sid, &did, &name); err != nil {
			return nil, err
		}
		out[sid] += " " + strings.ToLower(did+" "+name)
	}
	return out, rows.Err()
}

func (s *Store) decorateResults(ctx context.Context, results []SkillSearchResult) ([]SkillSearchResult, error) {
	ids := make([]string, len(results))
	for i := range results {
		ids[i] = results[i].Skill.ID
	}
	doms, err := s.SkillDomainsMap(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range results {
		results[i].Domains = doms[results[i].Skill.ID]
		if refs, err := s.GetRelatedWikiForSkill(ctx, results[i].Skill.ID); err == nil {
			results[i].RelatedWiki = refs
		}
	}
	return results, nil
}
