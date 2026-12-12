package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

func marshalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// Skill relation types.
const (
	RelDependsOn     = "depends_on"
	RelRelated       = "related"
	RelConflictsWith = "conflicts_with"
	RelSupersedes    = "supersedes"
)

// ValidRelation reports whether r is a known skill relation type.
func ValidRelation(r string) bool {
	switch r {
	case RelDependsOn, RelRelated, RelConflictsWith, RelSupersedes:
		return true
	}
	return false
}

// SkillRelation links two skills.
type SkillRelation struct {
	SkillID       string `json:"skill_id"`
	TargetSkillID string `json:"target_skill_id"`
	Relation      string `json:"relation"`
	Note          string `json:"note,omitempty"`
}

// SetSkillRelations replaces the outgoing relations of a skill of the given types.
// Adding a depends_on edge that would create a cycle is rejected.
func (s *Store) SetSkillRelations(ctx context.Context, skillID string, rels []SkillRelation, types []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, t := range types {
		if _, err := tx.ExecContext(ctx, `DELETE FROM skill_relations WHERE skill_id = ? AND relation = ?`, skillID, t); err != nil {
			return err
		}
	}
	for _, r := range rels {
		if r.TargetSkillID == skillID {
			return fmt.Errorf("%w: a skill cannot relate to itself", ErrConflict)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO skill_relations (skill_id, target_skill_id, relation, note) VALUES (?, ?, ?, ?)`,
			skillID, r.TargetSkillID, r.Relation, r.Note); err != nil {
			if strings.Contains(err.Error(), "FOREIGN KEY") {
				return fmt.Errorf("%w: related skill %s", ErrNotFound, r.TargetSkillID)
			}
			return err
		}
	}
	// Cycle check on the dependency graph reachable from skillID.
	if cycle, err := dependencyCycleTx(ctx, tx, skillID); err != nil {
		return err
	} else if len(cycle) > 0 {
		return fmt.Errorf("%w: circular dependency %s", ErrConflict, strings.Join(cycle, " -> "))
	}
	return tx.Commit()
}

func dependencyCycleTx(ctx context.Context, tx *sql.Tx, start string) ([]string, error) {
	var stack []string
	onStack := map[string]bool{}
	done := map[string]bool{}
	var visit func(id string) ([]string, error)
	visit = func(id string) ([]string, error) {
		if onStack[id] {
			for i, v := range stack {
				if v == id {
					return append(append([]string{}, stack[i:]...), id), nil
				}
			}
		}
		if done[id] {
			return nil, nil
		}
		onStack[id] = true
		stack = append(stack, id)
		rows, err := tx.QueryContext(ctx, `SELECT target_skill_id FROM skill_relations WHERE skill_id = ? AND relation = 'depends_on'`, id)
		if err != nil {
			return nil, err
		}
		var next []string
		for rows.Next() {
			var t string
			if err := rows.Scan(&t); err == nil {
				next = append(next, t)
			}
		}
		_ = rows.Close()
		for _, n := range next {
			if c, err := visit(n); err != nil || c != nil {
				return c, err
			}
		}
		stack = stack[:len(stack)-1]
		onStack[id] = false
		done[id] = true
		return nil, nil
	}
	return visit(start)
}

// ListSkillRelations returns relations where the skill is either side.
func (s *Store) ListSkillRelations(ctx context.Context, skillID string) ([]SkillRelation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT skill_id, target_skill_id, relation, note FROM skill_relations WHERE skill_id = ? OR target_skill_id = ? ORDER BY relation`, skillID, skillID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SkillRelation
	for rows.Next() {
		var r SkillRelation
		if err := rows.Scan(&r.SkillID, &r.TargetSkillID, &r.Relation, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DependencyNode is one skill in a resolved dependency tree.
type DependencyNode struct {
	SkillID string `json:"skill_id"`
	Depth   int    `json:"depth"`
	Via     string `json:"via,omitempty"` // the skill that depends on this one
}

// ResolveDependencies walks depends_on edges breadth-first from the given
// skills. It returns every transitive dependency once, and any cycles found
// (as ID paths) instead of looping.
func (s *Store) ResolveDependencies(ctx context.Context, roots []string, maxDepth int) ([]DependencyNode, [][]string, error) {
	if maxDepth <= 0 {
		maxDepth = 10
	}
	edges := map[string][]string{}
	rows, err := s.db.QueryContext(ctx, `SELECT skill_id, target_skill_id FROM skill_relations WHERE relation = 'depends_on'`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err == nil {
			edges[a] = append(edges[a], b)
		}
	}
	_ = rows.Close()

	rootSet := map[string]bool{}
	for _, r := range roots {
		rootSet[r] = true
	}
	seen := map[string]bool{}
	var out []DependencyNode
	type item struct {
		id, via string
		depth   int
	}
	var queue []item
	for _, r := range roots {
		for _, d := range edges[r] {
			queue = append(queue, item{d, r, 1})
		}
	}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		if seen[it.id] || rootSet[it.id] || it.depth > maxDepth {
			continue
		}
		seen[it.id] = true
		out = append(out, DependencyNode{SkillID: it.id, Depth: it.depth, Via: it.via})
		for _, d := range edges[it.id] {
			queue = append(queue, item{d, it.id, it.depth + 1})
		}
	}

	// Cycle detection across the reachable subgraph.
	var cycles [][]string
	state := map[string]int{} // 0 new, 1 on stack, 2 done
	var stack []string
	var dfs func(string)
	dfs = func(id string) {
		state[id] = 1
		stack = append(stack, id)
		for _, n := range edges[id] {
			switch state[n] {
			case 0:
				dfs(n)
			case 1:
				for i, v := range stack {
					if v == n {
						cycles = append(cycles, append(append([]string{}, stack[i:]...), n))
						break
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = 2
	}
	for _, r := range roots {
		if state[r] == 0 {
			dfs(r)
		}
	}
	return out, cycles, nil
}

// ToolBinding associates a skill with an MCP server/tool (service-specific metadata).
type ToolBinding struct {
	ID        string `json:"id,omitempty"`
	SkillID   string `json:"skill_id,omitempty"`
	Server    string `json:"server"`
	Tool      string `json:"tool,omitempty"`
	Operation string `json:"operation,omitempty"` // read | write | delete | *
}

// SetToolBindings replaces the tool bindings of a skill.
func (s *Store) SetToolBindings(ctx context.Context, skillID string, bindings []ToolBinding, newID func() string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM tool_bindings WHERE skill_id = ?`, skillID); err != nil {
		return err
	}
	for _, b := range bindings {
		server := strings.ToLower(strings.TrimSpace(b.Server))
		if server == "" {
			return errors.New("tool binding server is required (use \"*\" for any)")
		}
		tool := strings.TrimSpace(b.Tool)
		if tool == "" {
			tool = "*"
		}
		op := strings.ToLower(strings.TrimSpace(b.Operation))
		switch op {
		case "":
			op = "*"
		case "*", "read", "write", "delete":
		default:
			return fmt.Errorf("invalid operation %q (read, write, delete, or *)", b.Operation)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tool_bindings (id, skill_id, server, tool, operation) VALUES (?, ?, ?, ?, ?)`,
			newID(), skillID, server, tool, op); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListToolBindings returns bindings for the given skills (all skills if ids is empty).
func (s *Store) ListToolBindings(ctx context.Context, skillIDs []string) ([]ToolBinding, error) {
	query := `SELECT id, skill_id, server, tool, operation FROM tool_bindings`
	var args []any
	if len(skillIDs) > 0 {
		query += ` WHERE skill_id IN (` + placeholders(len(skillIDs)) + `)`
		for _, id := range skillIDs {
			args = append(args, id)
		}
	}
	query += ` ORDER BY server, tool`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ToolBinding
	for rows.Next() {
		var b ToolBinding
		if err := rows.Scan(&b.ID, &b.SkillID, &b.Server, &b.Tool, &b.Operation); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Matches reports whether the binding applies to a server/tool/operation.
// Patterns use shell-style globs ("*", "prefix*"). An empty operation
// matches any binding operation.
func (b ToolBinding) Matches(server, tool, operation string) bool {
	if ok, _ := path.Match(b.Server, strings.ToLower(server)); !ok && b.Server != "*" {
		return false
	}
	if tool != "" {
		if ok, _ := path.Match(b.Tool, tool); !ok && b.Tool != "*" {
			return false
		}
	}
	if operation != "" && b.Operation != "*" && b.Operation != strings.ToLower(operation) {
		return false
	}
	return true
}

// Context is a per-agent working context (never global server state).
type Context struct {
	ID        string    `json:"context_id"`
	TokenID   string    `json:"-"`
	Agent     string    `json:"agent,omitempty"`
	Workspace string    `json:"workspace"`
	Project   string    `json:"project,omitempty"`
	Task      string    `json:"task,omitempty"`
	Domains   []string  `json:"domains"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SaveContext inserts or updates a context.
func (s *Store) SaveContext(ctx context.Context, c Context) error {
	doms, _ := marshalJSON(nonNilSlice(c.Domains))
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO contexts (id, token_id, agent, workspace, project, task, domains_json, created_at, updated_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET agent = excluded.agent, workspace = excluded.workspace, project = excluded.project,
			task = excluded.task, domains_json = excluded.domains_json, updated_at = excluded.updated_at, expires_at = excluded.expires_at`,
		c.ID, c.TokenID, c.Agent, c.Workspace, c.Project, c.Task, doms, c.CreatedAt.UTC(), c.UpdatedAt.UTC(), c.ExpiresAt.UTC())
	return err
}

// GetContext loads a context that has not expired.
func (s *Store) GetContext(ctx context.Context, id string) (*Context, error) {
	var c Context
	var doms string
	err := s.db.QueryRowContext(ctx, `SELECT id, token_id, agent, workspace, project, task, domains_json, created_at, updated_at, expires_at FROM contexts WHERE id = ? AND expires_at > ?`,
		id, time.Now().UTC()).Scan(&c.ID, &c.TokenID, &c.Agent, &c.Workspace, &c.Project, &c.Task, &doms, &c.CreatedAt, &c.UpdatedAt, &c.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(doms), &c.Domains)
	return &c, nil
}

// PurgeExpiredContexts deletes expired contexts (and their acks).
func (s *Store) PurgeExpiredContexts(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM contexts WHERE expires_at <= ?`, time.Now().UTC())
	return err
}

// PrerequisiteAck records that a prerequisite was retrieved or completed in a context.
type PrerequisiteAck struct {
	ContextID    string    `json:"context_id"`
	SkillID      string    `json:"skill_id"`
	SkillVersion string    `json:"skill_version"`
	Status       string    `json:"status"` // retrieved | completed
	Evidence     string    `json:"evidence,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// SaveAck upserts an acknowledgement. "completed" is never downgraded to "retrieved".
func (s *Store) SaveAck(ctx context.Context, a PrerequisiteAck, tokenID string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO prerequisite_acks (context_id, skill_id, skill_version, status, evidence, token_id, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(context_id, skill_id) DO UPDATE SET
			skill_version = excluded.skill_version,
			status = CASE WHEN prerequisite_acks.status = 'completed' AND excluded.status = 'retrieved' AND prerequisite_acks.skill_version = excluded.skill_version
				THEN 'completed' ELSE excluded.status END,
			evidence = CASE WHEN excluded.evidence != '' THEN excluded.evidence ELSE prerequisite_acks.evidence END,
			token_id = excluded.token_id, updated_at = excluded.updated_at`,
		a.ContextID, a.SkillID, a.SkillVersion, a.Status, a.Evidence, tokenID, time.Now().UTC())
	return err
}

// ListAcks returns acknowledgements in a context keyed by skill ID.
func (s *Store) ListAcks(ctx context.Context, contextID string) (map[string]PrerequisiteAck, error) {
	out := map[string]PrerequisiteAck{}
	if contextID == "" {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT context_id, skill_id, skill_version, status, evidence, updated_at FROM prerequisite_acks WHERE context_id = ?`, contextID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a PrerequisiteAck
		if err := rows.Scan(&a.ContextID, &a.SkillID, &a.SkillVersion, &a.Status, &a.Evidence, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out[a.SkillID] = a
	}
	return out, rows.Err()
}
