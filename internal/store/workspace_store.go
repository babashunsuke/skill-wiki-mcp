package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Workspace is an independent access-control unit (e.g. personal, corporate).
type Workspace struct {
	Name                string    `json:"name"`
	Description         string    `json:"description,omitempty"`
	RequireTrustedAgent bool      `json:"require_trusted_agent"`
	ProjectCount        int       `json:"project_count"`
	SkillCount          int       `json:"skill_count"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// ListWorkspaces returns workspaces visible under acl.
func (s *Store) ListWorkspaces(ctx context.Context, acl *ACL) ([]Workspace, error) {
	query := `SELECT w.name, w.description, w.require_trusted_agent, w.created_at, w.updated_at,
		(SELECT COUNT(*) FROM projects p WHERE p.workspace = w.name),
		(SELECT COUNT(*) FROM skills s WHERE s.workspace = w.name)
		FROM workspaces w`
	cond, args := acl.clause("w.name", "")
	if cond != "" {
		query += " WHERE " + cond
	}
	query += " ORDER BY w.name"
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Workspace
	for rows.Next() {
		var w Workspace
		var trusted int
		if err := rows.Scan(&w.Name, &w.Description, &trusted, &w.CreatedAt, &w.UpdatedAt, &w.ProjectCount, &w.SkillCount); err != nil {
			return nil, err
		}
		w.RequireTrustedAgent = trusted != 0
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetWorkspace returns one workspace.
func (s *Store) GetWorkspace(ctx context.Context, name string) (*Workspace, error) {
	all, err := s.ListWorkspaces(ctx, &ACL{Scopes: []ACLScope{{Workspace: name, Projects: []string{"*"}}}})
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, ErrNotFound
	}
	return &all[0], nil
}

// TrustedOnlyWorkspaces returns workspaces that require a trusted agent environment.
func (s *Store) TrustedOnlyWorkspaces(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM workspaces WHERE require_trusted_agent = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// WorkspaceInput holds fields for creating or updating a workspace.
type WorkspaceInput struct {
	Name                string
	Description         *string
	RequireTrustedAgent *bool
}

// CreateWorkspace inserts a workspace.
func (s *Store) CreateWorkspace(ctx context.Context, in WorkspaceInput) (*Workspace, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("workspace name is required")
	}
	desc := ""
	if in.Description != nil {
		desc = *in.Description
	}
	trusted := in.RequireTrustedAgent != nil && *in.RequireTrustedAgent
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `INSERT INTO workspaces (name, description, require_trusted_agent, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		name, desc, boolInt(trusted), now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, fmt.Errorf("%w: workspace %q already exists", ErrConflict, name)
		}
		return nil, err
	}
	return s.GetWorkspace(ctx, name)
}

// UpdateWorkspace changes a workspace's description or trust requirement.
func (s *Store) UpdateWorkspace(ctx context.Context, in WorkspaceInput) (*Workspace, error) {
	if _, err := s.GetWorkspace(ctx, in.Name); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if in.Description != nil {
		if _, err := s.db.ExecContext(ctx, `UPDATE workspaces SET description = ?, updated_at = ? WHERE name = ?`, *in.Description, now, in.Name); err != nil {
			return nil, err
		}
	}
	if in.RequireTrustedAgent != nil {
		if _, err := s.db.ExecContext(ctx, `UPDATE workspaces SET require_trusted_agent = ?, updated_at = ? WHERE name = ?`, boolInt(*in.RequireTrustedAgent), now, in.Name); err != nil {
			return nil, err
		}
	}
	return s.GetWorkspace(ctx, in.Name)
}

// CreateProject registers a project in a workspace.
func (s *Store) CreateProject(ctx context.Context, project, workspace string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := ensureProjectTx(ctx, tx, project, workspace); err != nil {
		return err
	}
	return tx.Commit()
}

// SkillMetadataUpdate changes management metadata of a skill. Nil fields are unchanged.
// It never touches SKILL.md or stored files.
type SkillMetadataUpdate struct {
	SkillID          string
	ExpectedRevision int
	SkillType        *string
	Priority         *int
	Required         *bool
	AppliesTo        *AppliesTo
	RequiredEnv      []string
	EffectiveAt      *time.Time
	ExpiresAt        *time.Time
	ClearEffective   bool
	ClearExpires     bool
	Domains          []string // replaces domains when non-nil
	ResetApproval    bool     // set approval_status back to pending (e.g. policy changed)
}

// UpdateSkillMetadata applies a metadata change with optimistic locking.
func (s *Store) UpdateSkillMetadata(ctx context.Context, u SkillMetadataUpdate) (*Skill, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var rev int
	err = tx.QueryRowContext(ctx, `SELECT revision FROM skills WHERE id = ?`, u.SkillID).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if u.ExpectedRevision > 0 && rev != u.ExpectedRevision {
		return nil, fmt.Errorf("%w: skill revision mismatch (expected %d, current %d)", ErrConflict, u.ExpectedRevision, rev)
	}
	set := []string{"revision = revision + 1", "updated_at = ?"}
	args := []any{time.Now().UTC()}
	if u.SkillType != nil {
		set = append(set, "skill_type = ?")
		args = append(args, *u.SkillType)
	}
	if u.Priority != nil {
		set = append(set, "priority = ?")
		args = append(args, *u.Priority)
	}
	if u.Required != nil {
		set = append(set, "required = ?")
		args = append(args, boolInt(*u.Required))
	}
	if u.AppliesTo != nil {
		b, _ := marshalJSON(*u.AppliesTo)
		set = append(set, "applies_to_json = ?")
		args = append(args, b)
	}
	if u.RequiredEnv != nil {
		b, _ := marshalJSON(u.RequiredEnv)
		set = append(set, "required_env_json = ?")
		args = append(args, b)
	}
	if u.EffectiveAt != nil || u.ClearEffective {
		set = append(set, "effective_at = ?")
		args = append(args, u.EffectiveAt)
	}
	if u.ExpiresAt != nil || u.ClearExpires {
		set = append(set, "expires_at = ?")
		args = append(args, u.ExpiresAt)
	}
	if u.ResetApproval {
		set = append(set, "approval_status = 'pending'", "approved_by = ''", "approved_at = NULL")
	}
	args = append(args, u.SkillID)
	if _, err := tx.ExecContext(ctx, `UPDATE skills SET `+strings.Join(set, ", ")+` WHERE id = ?`, args...); err != nil {
		return nil, err
	}
	if u.Domains != nil {
		if err := setSkillDomainsTx(ctx, tx, u.SkillID, u.Domains); err != nil {
			return nil, err
		}
	}
	sk, err := scanSkill(tx.QueryRowContext(ctx, `SELECT `+skillColumns("")+` FROM skills WHERE id = ?`, u.SkillID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return sk, nil
}

// SetSkillApproval records a review decision (approved | rejected | pending).
func (s *Store) SetSkillApproval(ctx context.Context, skillID, status, reviewer string) (*Skill, error) {
	var approvedAt any
	if status == "approved" {
		approvedAt = time.Now().UTC()
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE skills SET approval_status = ?, approved_by = ?, approved_at = ?, revision = revision + 1, updated_at = ? WHERE id = ?`,
		status, reviewer, approvedAt, time.Now().UTC(), skillID); err != nil {
		return nil, err
	}
	return s.GetSkillByID(ctx, skillID)
}
