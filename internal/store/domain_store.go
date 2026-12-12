package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// DefaultWorkspace holds all data created before workspaces existed.
const DefaultWorkspace = "default"

// Domain is a node in the knowledge-domain tree. Domains classify content;
// they never grant or restrict access.
type Domain struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	LabelEN     string    `json:"label_en,omitempty"` // skos:prefLabel@en (name is used when empty)
	LabelJA     string    `json:"label_ja,omitempty"` // skos:prefLabel@ja
	ParentID    string    `json:"parent_id,omitempty"`
	Description string    `json:"description,omitempty"`
	Aliases     []string  `json:"aliases,omitempty"`
	Related     []string  `json:"related,omitempty"`
	SkillCount  int       `json:"skill_count"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ensureProjectTx creates the project in the workspace, or verifies that an
// existing project already belongs to that workspace.
func ensureProjectTx(ctx context.Context, tx *sql.Tx, project, workspace string) error {
	var ws string
	err := tx.QueryRowContext(ctx, `SELECT workspace FROM projects WHERE name = ?`, project).Scan(&ws)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspaces WHERE name = ?`, workspace).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("%w: workspace %q", ErrNotFound, workspace)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO projects (name, workspace, created_at) VALUES (?, ?, ?)`, project, workspace, time.Now().UTC())
		return err
	}
	if err != nil {
		return err
	}
	if ws != workspace {
		return fmt.Errorf("%w: project %q belongs to another workspace", ErrConflict, project)
	}
	return nil
}

// ProjectWorkspace returns the workspace of a project, or ErrNotFound.
func (s *Store) ProjectWorkspace(ctx context.Context, project string) (string, error) {
	var ws string
	err := s.db.QueryRowContext(ctx, `SELECT workspace FROM projects WHERE name = ?`, project).Scan(&ws)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return ws, err
}

// ResolveDomainID maps a domain ID or alias to its canonical ID ("" if unknown).
func (s *Store) ResolveDomainID(ctx context.Context, idOrAlias string) (string, error) {
	return resolveDomainID(ctx, s.db, idOrAlias)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func resolveDomainID(ctx context.Context, q queryer, idOrAlias string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(idOrAlias))
	if key == "" {
		return "", nil
	}
	var id string
	err := q.QueryRowContext(ctx, `SELECT id FROM domains WHERE id = ?`, key).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	err = q.QueryRowContext(ctx, `SELECT domain_id FROM domain_aliases WHERE alias = ?`, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// setSkillDomainsTx replaces a skill's domains. Unknown IDs (after alias
// resolution) are created as top-level domains.
func setSkillDomainsTx(ctx context.Context, tx *sql.Tx, skillID string, domains []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM skill_domains WHERE skill_id = ?`, skillID); err != nil {
		return err
	}
	for _, d := range domains {
		id, err := ensureDomainTx(ctx, tx, d)
		if err != nil {
			return err
		}
		if id == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO skill_domains (skill_id, domain_id) VALUES (?, ?)`, skillID, id); err != nil {
			return err
		}
	}
	return nil
}

func ensureDomainTx(ctx context.Context, tx *sql.Tx, idOrAlias string) (string, error) {
	id, err := resolveDomainID(ctx, tx, idOrAlias)
	if err != nil || id != "" {
		return id, err
	}
	id = strings.ToLower(strings.TrimSpace(idOrAlias))
	if id == "" {
		return "", nil
	}
	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO domains (id, name, created_at, updated_at) VALUES (?, ?, ?, ?)`, id, id, now, now)
	return id, err
}

// SetSkillDomains replaces the domains of a skill.
func (s *Store) SetSkillDomains(ctx context.Context, skillID string, domains []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := setSkillDomainsTx(ctx, tx, skillID, domains); err != nil {
		return err
	}
	return tx.Commit()
}

// SetWikiDomains replaces the domains of a wiki article.
func (s *Store) SetWikiDomains(ctx context.Context, wikiID string, domains []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM wiki_domains WHERE wiki_id = ?`, wikiID); err != nil {
		return err
	}
	for _, d := range domains {
		id, err := ensureDomainTx(ctx, tx, d)
		if err != nil {
			return err
		}
		if id != "" {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO wiki_domains (wiki_id, domain_id) VALUES (?, ?)`, wikiID, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// SkillDomainsMap returns domain IDs per skill.
func (s *Store) SkillDomainsMap(ctx context.Context, skillIDs []string) (map[string][]string, error) {
	return s.domainsMap(ctx, "skill_domains", "skill_id", skillIDs)
}

// WikiDomainsMap returns domain IDs per wiki article.
func (s *Store) WikiDomainsMap(ctx context.Context, wikiIDs []string) (map[string][]string, error) {
	return s.domainsMap(ctx, "wiki_domains", "wiki_id", wikiIDs)
}

func (s *Store) domainsMap(ctx context.Context, table, col string, ids []string) (map[string][]string, error) {
	out := make(map[string][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s, domain_id FROM %s WHERE %s IN (%s) ORDER BY domain_id`, col, table, col, placeholders(len(ids))), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, d string
		if err := rows.Scan(&id, &d); err != nil {
			return nil, err
		}
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}

// ExpandDomains resolves aliases and adds every descendant of each domain,
// so that selecting "video-processing" also matches "gstreamer".
func (s *Store) ExpandDomains(ctx context.Context, domains []string) ([]string, error) {
	seen := map[string]struct{}{}
	var queue []string
	for _, d := range domains {
		id, err := s.ResolveDomainID(ctx, d)
		if err != nil {
			return nil, err
		}
		if id == "" {
			// Keep unknown names so that filters on them match nothing rather than everything.
			id = strings.ToLower(strings.TrimSpace(d))
		}
		if _, ok := seen[id]; !ok && id != "" {
			seen[id] = struct{}{}
			queue = append(queue, id)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		rows, err := s.db.QueryContext(ctx, `SELECT id FROM domains WHERE parent_id = ?`, cur)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var child string
			if err := rows.Scan(&child); err == nil {
				if _, ok := seen[child]; !ok {
					seen[child] = struct{}{}
					queue = append(queue, child)
				}
			}
		}
		_ = rows.Close()
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

// ListDomains returns all domains with aliases, related domains, and the
// number of skills visible under acl.
func (s *Store) ListDomains(ctx context.Context, acl *ACL) ([]Domain, error) {
	cond, cargs := acl.clause("s.workspace", "s.project")
	countSQL := `SELECT COUNT(*) FROM skill_domains sd JOIN skills s ON s.id = sd.skill_id WHERE sd.domain_id = d.id`
	if cond != "" {
		countSQL += " AND " + cond
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.id, d.name, d.label_en, d.label_ja, COALESCE(d.parent_id, ''), d.description, d.created_at, d.updated_at, (`+countSQL+`)
		FROM domains d ORDER BY COALESCE(d.parent_id, d.id), d.parent_id IS NOT NULL, d.id`, cargs...)
	if err != nil {
		return nil, err
	}
	var out []Domain
	for rows.Next() {
		var d Domain
		if err := rows.Scan(&d.ID, &d.Name, &d.LabelEN, &d.LabelJA, &d.ParentID, &d.Description, &d.CreatedAt, &d.UpdatedAt, &d.SkillCount); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	aliases, err := s.allAliases(ctx)
	if err != nil {
		return nil, err
	}
	related, err := s.allDomainRelations(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Aliases = aliases[out[i].ID]
		out[i].Related = related[out[i].ID]
	}
	return out, nil
}

func (s *Store) allAliases(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT domain_id, alias FROM domain_aliases ORDER BY alias`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var d, a string
		if err := rows.Scan(&d, &a); err != nil {
			return nil, err
		}
		out[d] = append(out[d], a)
	}
	return out, rows.Err()
}

func (s *Store) allDomainRelations(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT from_domain, to_domain FROM domain_relations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		out[a] = append(out[a], b)
		out[b] = append(out[b], a)
	}
	return out, rows.Err()
}

// GetDomain returns one domain (by ID or alias) with its children.
func (s *Store) GetDomain(ctx context.Context, idOrAlias string, acl *ACL) (*Domain, []Domain, error) {
	id, err := s.ResolveDomainID(ctx, idOrAlias)
	if err != nil {
		return nil, nil, err
	}
	if id == "" {
		return nil, nil, ErrNotFound
	}
	all, err := s.ListDomains(ctx, acl)
	if err != nil {
		return nil, nil, err
	}
	var self *Domain
	var children []Domain
	for i := range all {
		if all[i].ID == id {
			self = &all[i]
		}
		if all[i].ParentID == id {
			children = append(children, all[i])
		}
	}
	if self == nil {
		return nil, nil, ErrNotFound
	}
	return self, children, nil
}

// DomainInput holds fields for creating or updating a domain.
type DomainInput struct {
	ID          string
	Name        string
	ParentID    *string // nil = unchanged; "" = make top-level
	Description *string
	LabelEN     *string  // skos:prefLabel@en; nil = unchanged
	LabelJA     *string  // skos:prefLabel@ja; nil = unchanged
	Aliases     []string // replaces the alias list when non-nil
	Related     []string // replaces related domains when non-nil
}

// CreateDomain inserts a new domain.
func (s *Store) CreateDomain(ctx context.Context, in DomainInput) (*Domain, error) {
	id := strings.ToLower(strings.TrimSpace(in.ID))
	if id == "" {
		return nil, errors.New("domain id is required")
	}
	if existing, err := s.ResolveDomainID(ctx, id); err != nil {
		return nil, err
	} else if existing != "" {
		return nil, fmt.Errorf("%w: domain or alias %q already exists", ErrConflict, id)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = id
	}
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO domains (id, name, created_at, updated_at) VALUES (?, ?, ?, ?)`, id, name, now, now); err != nil {
		return nil, err
	}
	if err := applyDomainInputTx(ctx, tx, id, in); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	d, _, err := s.GetDomain(ctx, id, nil)
	return d, err
}

// UpdateDomain changes name, parent, description, aliases, or relations.
func (s *Store) UpdateDomain(ctx context.Context, in DomainInput) (*Domain, error) {
	id, err := s.ResolveDomainID(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if strings.TrimSpace(in.Name) != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE domains SET name = ? WHERE id = ?`, strings.TrimSpace(in.Name), id); err != nil {
			return nil, err
		}
	}
	if err := applyDomainInputTx(ctx, tx, id, in); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE domains SET updated_at = ? WHERE id = ?`, time.Now().UTC(), id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	d, _, err := s.GetDomain(ctx, id, nil)
	return d, err
}

func applyDomainInputTx(ctx context.Context, tx *sql.Tx, id string, in DomainInput) error {
	if in.LabelEN != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE domains SET label_en = ? WHERE id = ?`, strings.TrimSpace(*in.LabelEN), id); err != nil {
			return err
		}
	}
	if in.LabelJA != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE domains SET label_ja = ? WHERE id = ?`, strings.TrimSpace(*in.LabelJA), id); err != nil {
			return err
		}
	}
	if in.ParentID != nil {
		parent := strings.ToLower(strings.TrimSpace(*in.ParentID))
		if parent == "" {
			if _, err := tx.ExecContext(ctx, `UPDATE domains SET parent_id = NULL WHERE id = ?`, id); err != nil {
				return err
			}
		} else {
			pid, err := resolveDomainID(ctx, tx, parent)
			if err != nil {
				return err
			}
			if pid == "" {
				return fmt.Errorf("%w: parent domain %q", ErrNotFound, parent)
			}
			// Reject cycles: the new parent must not be the domain or one of its descendants.
			for cur := pid; cur != ""; {
				if cur == id {
					return fmt.Errorf("%w: parent %q would create a cycle", ErrConflict, pid)
				}
				var next sql.NullString
				if err := tx.QueryRowContext(ctx, `SELECT parent_id FROM domains WHERE id = ?`, cur).Scan(&next); err != nil {
					return err
				}
				cur = next.String
			}
			if _, err := tx.ExecContext(ctx, `UPDATE domains SET parent_id = ? WHERE id = ?`, pid, id); err != nil {
				return err
			}
		}
	}
	if in.Description != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE domains SET description = ? WHERE id = ?`, *in.Description, id); err != nil {
			return err
		}
	}
	if in.Aliases != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM domain_aliases WHERE domain_id = ?`, id); err != nil {
			return err
		}
		for _, a := range in.Aliases {
			a = strings.ToLower(strings.TrimSpace(a))
			if a == "" || a == id {
				continue
			}
			var clash int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM domains WHERE id = ?`, a).Scan(&clash); err != nil {
				return err
			}
			if clash > 0 {
				return fmt.Errorf("%w: alias %q is already a domain id (use domain_merge)", ErrConflict, a)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO domain_aliases (alias, domain_id) VALUES (?, ?)
				ON CONFLICT(alias) DO UPDATE SET domain_id = excluded.domain_id`, a, id); err != nil {
				return err
			}
		}
	}
	if in.Related != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM domain_relations WHERE from_domain = ? OR to_domain = ?`, id, id); err != nil {
			return err
		}
		for _, r := range in.Related {
			rid, err := resolveDomainID(ctx, tx, r)
			if err != nil {
				return err
			}
			if rid == "" || rid == id {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO domain_relations (from_domain, to_domain) VALUES (?, ?)`, id, rid); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteDomain removes a domain. Its children move to its parent; skills and
// wiki articles simply lose the classification (files are untouched).
func (s *Store) DeleteDomain(ctx context.Context, idOrAlias string) error {
	id, err := s.ResolveDomainID(ctx, idOrAlias)
	if err != nil {
		return err
	}
	if id == "" {
		return ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE domains SET parent_id = (SELECT parent_id FROM domains WHERE id = ?) WHERE parent_id = ?`, id, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM domains WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// MergeDomains moves every skill, wiki article, child, alias, and relation
// from source into target, records source as an alias of target, and
// deletes source. Nothing is duplicated.
func (s *Store) MergeDomains(ctx context.Context, sourceID, targetID string) (*Domain, error) {
	src, err := s.ResolveDomainID(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	dst, err := s.ResolveDomainID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if src == "" || dst == "" {
		return nil, ErrNotFound
	}
	if src == dst {
		return nil, errors.New("source and target are the same domain")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	stmts := []string{
		`INSERT OR IGNORE INTO skill_domains (skill_id, domain_id) SELECT skill_id, ? FROM skill_domains WHERE domain_id = ?`,
		`INSERT OR IGNORE INTO wiki_domains (wiki_id, domain_id) SELECT wiki_id, ? FROM wiki_domains WHERE domain_id = ?`,
		`UPDATE domains SET parent_id = ? WHERE parent_id = ?`,
		`UPDATE domain_aliases SET domain_id = ? WHERE domain_id = ?`,
		`INSERT OR IGNORE INTO domain_relations (from_domain, to_domain) SELECT ?, to_domain FROM domain_relations WHERE from_domain = ?`,
	}
	for _, q := range stmts {
		if _, err := tx.ExecContext(ctx, q, dst, src); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO domain_relations (from_domain, to_domain) SELECT from_domain, ? FROM domain_relations WHERE to_domain = ?`, dst, src); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM domain_relations WHERE from_domain = to_domain`); err != nil {
		return nil, err
	}
	// If target was a descendant of source, lift it so the tree stays acyclic.
	if _, err := tx.ExecContext(ctx, `UPDATE domains SET parent_id = (SELECT parent_id FROM domains WHERE id = ?) WHERE id = ? AND parent_id = ?`, src, dst, dst); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM domains WHERE id = ?`, src); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO domain_aliases (alias, domain_id) VALUES (?, ?)`, src, dst); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	d, _, err := s.GetDomain(ctx, dst, nil)
	return d, err
}
