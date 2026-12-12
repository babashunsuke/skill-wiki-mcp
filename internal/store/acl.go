package store

import (
	"fmt"
	"slices"
	"strings"
)

// ACLScope is a workspace ("*" = all) and the projects in it ("*" = all) a caller may access.
type ACLScope struct {
	Workspace string
	Projects  []string
}

// ACL restricts queries to rows the caller may see. A nil *ACL means no
// restriction (internal use only). An ACL with no scopes matches nothing.
type ACL struct {
	Scopes []ACLScope
	// ExcludeWorkspaces are never visible, even through a "*" scope
	// (e.g. workspaces that require a trusted agent environment).
	ExcludeWorkspaces []string
}

// AllowsWorkspace reports whether any scope covers the workspace.
func (a *ACL) AllowsWorkspace(ws string) bool {
	if a == nil {
		return true
	}
	if slices.Contains(a.ExcludeWorkspaces, ws) {
		return false
	}
	for _, sc := range a.Scopes {
		if sc.Workspace == "*" || sc.Workspace == ws {
			return true
		}
	}
	return false
}

// Allows reports whether the workspace/project pair is visible.
// An empty project checks workspace-level access only.
func (a *ACL) Allows(ws, project string) bool {
	if a == nil {
		return true
	}
	if slices.Contains(a.ExcludeWorkspaces, ws) {
		return false
	}
	for _, sc := range a.Scopes {
		if sc.Workspace != "*" && sc.Workspace != ws {
			continue
		}
		if project == "" || slices.Contains(sc.Projects, "*") || slices.Contains(sc.Projects, project) {
			return true
		}
	}
	return false
}

// clause returns a SQL condition (and args) restricting wsCol/projCol.
// projCol may be empty for workspace-level entities (wiki, policies).
func (a *ACL) clause(wsCol, projCol string) (string, []any) {
	if a == nil {
		return "", nil
	}
	var args []any
	var ors []string
	for _, sc := range a.Scopes {
		var ands []string
		if sc.Workspace != "*" {
			ands = append(ands, wsCol+" = ?")
			args = append(args, sc.Workspace)
		}
		if projCol != "" && !slices.Contains(sc.Projects, "*") && len(sc.Projects) > 0 {
			ands = append(ands, fmt.Sprintf("%s IN (%s)", projCol, placeholders(len(sc.Projects))))
			for _, p := range sc.Projects {
				args = append(args, p)
			}
		}
		if len(ands) == 0 {
			ors = append(ors, "1=1")
		} else {
			ors = append(ors, "("+strings.Join(ands, " AND ")+")")
		}
	}
	if len(ors) == 0 {
		return "0=1", nil
	}
	cond := "(" + strings.Join(ors, " OR ") + ")"
	if len(a.ExcludeWorkspaces) > 0 {
		cond += fmt.Sprintf(" AND %s NOT IN (%s)", wsCol, placeholders(len(a.ExcludeWorkspaces)))
		for _, w := range a.ExcludeWorkspaces {
			args = append(args, w)
		}
	}
	return cond, args
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
