// Package access turns an authenticated principal into data-access filters.
// Every read path (MCP tools, resources, Skills Extension, Web UI) goes
// through it so that workspaces never leak into each other.
package access

import (
	"context"
	"log/slog"
	"slices"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// ACL returns the filter for capability c. Workspaces that require a
// trusted agent environment are excluded unless the principal is trusted.
func ACL(ctx context.Context, st *store.Store, p *auth.Principal, c auth.Capability) *store.ACL {
	acl := &store.ACL{}
	if p == nil {
		return acl
	}
	for _, sc := range p.Scopes(c) {
		acl.Scopes = append(acl.Scopes, store.ACLScope{Workspace: sc.Workspace, Projects: sc.Projects})
	}
	if !p.Trusted {
		ws, err := st.TrustedOnlyWorkspaces(ctx)
		if err != nil {
			// Fail closed: hide everything rather than risk exposing restricted data.
			slog.Error("load trusted-only workspaces", "error", err)
			return &store.ACL{}
		}
		acl.ExcludeWorkspaces = ws
	}
	return acl
}

// Allowed reports whether capability c is allowed for a workspace/project.
// An empty project checks workspace-level access.
func Allowed(ctx context.Context, st *store.Store, p *auth.Principal, c auth.Capability, workspace, project string) bool {
	if p == nil || !p.Can(c, workspace, project) {
		return false
	}
	if p.Trusted {
		return true
	}
	ws, err := st.TrustedOnlyWorkspaces(ctx)
	if err != nil {
		slog.Error("load trusted-only workspaces", "error", err)
		return false
	}
	return !slices.Contains(ws, workspace)
}

// DefaultWorkspace picks the workspace to use when a request names none:
// the first concrete workspace the principal can read, else "default".
func DefaultWorkspace(p *auth.Principal) string {
	if p == nil {
		return store.DefaultWorkspace
	}
	for _, g := range p.Grants {
		if g.Workspace == store.DefaultWorkspace && g.Role.Allows(auth.CapRead) {
			return store.DefaultWorkspace
		}
	}
	for _, g := range p.Grants {
		if g.Workspace != "*" && g.Role.Allows(auth.CapRead) {
			return g.Workspace
		}
	}
	return store.DefaultWorkspace
}
