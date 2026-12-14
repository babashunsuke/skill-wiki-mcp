// Package auth implements Bearer token authentication, RBAC, and project-level ACLs.
package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
)

// Role represents an authorization role.
type Role string

// Roles from lowest to highest privilege. RoleReadOnly is the legacy name of RoleReader.
const (
	RoleReadOnly    Role = "readonly"
	RoleReader      Role = "reader"
	RoleContributor Role = "contributor"
	RoleEditor      Role = "editor"
	RoleReviewer    Role = "reviewer"
	RolePublisher   Role = "publisher"
	RoleAdmin       Role = "admin"
)

// Capability is an operation class that a role may be allowed to perform.
// Each role allows its own capability and every capability below it.
type Capability int

const (
	// CapRead: search and read skills, wiki, policies, experiences.
	CapRead Capability = iota + 1
	// CapContribute: register skills and experiences.
	CapContribute
	// CapEdit: edit wiki articles, classify skills, manage domains.
	CapEdit
	// CapReview: approve or reject policies, drafts, and experiences.
	CapReview
	// CapPublish: publish, unpublish, and roll back skills.
	CapPublish
	// CapAdmin: manage workspaces and server maintenance.
	CapAdmin
)

// Level returns the privilege level of the role (0 for unknown roles).
func (r Role) Level() int {
	switch r {
	case RoleReadOnly, RoleReader:
		return int(CapRead)
	case RoleContributor:
		return int(CapContribute)
	case RoleEditor:
		return int(CapEdit)
	case RoleReviewer:
		return int(CapReview)
	case RolePublisher:
		return int(CapPublish)
	case RoleAdmin:
		return int(CapAdmin)
	}
	return 0
}

// Allows reports whether the role grants capability c.
func (r Role) Allows(c Capability) bool { return r.Level() >= int(c) }

// CanRead reports whether the role permits read operations.
func (r Role) CanRead() bool { return r.Allows(CapRead) }

// CanWrite reports whether the role permits creating or updating skills and wiki articles.
func (r Role) CanWrite() bool { return r.Allows(CapEdit) }

// IsAdmin reports whether the role permits administrative operations.
func (r Role) IsAdmin() bool { return r.Allows(CapAdmin) }

// Grant gives a role within one workspace ("*" = all), limited to projects ("*" = all).
type Grant struct {
	Workspace string
	Role      Role
	Projects  []string
}

// Scope is a workspace and the projects in it that a principal may access.
// Projects containing "*" means every project in the workspace.
type Scope struct {
	Workspace string
	Projects  []string
}

// Principal represents an authenticated caller and its permissions.
type Principal struct {
	TokenID string
	Name    string
	// Role is the highest role across all grants (used to choose the tool set).
	Role Role
	// Projects is kept for backward compatibility; prefer Can / Scopes.
	Projects []string
	Grants   []Grant
	// Trusted marks an approved agent/LLM environment (trusted_environment).
	Trusted bool
}

func matchesAny(list []string, v string) bool {
	return slices.Contains(list, "*") || slices.Contains(list, v)
}

// Can reports whether some grant allows capability c in workspace and project.
// An empty project means a workspace-level operation (e.g. wiki articles).
func (p *Principal) Can(c Capability, workspace, project string) bool {
	if p == nil {
		return false
	}
	for _, g := range p.Grants {
		if (g.Workspace == "*" || g.Workspace == workspace) && g.Role.Allows(c) &&
			(project == "" || matchesAny(g.Projects, project)) {
			return true
		}
	}
	return false
}

// CanAny reports whether capability c is allowed in at least one workspace.
func (p *Principal) CanAny(c Capability) bool {
	if p == nil {
		return false
	}
	for _, g := range p.Grants {
		if g.Role.Allows(c) {
			return true
		}
	}
	return false
}

// Scopes returns the workspaces and projects where capability c is allowed.
func (p *Principal) Scopes(c Capability) []Scope {
	if p == nil {
		return nil
	}
	var out []Scope
	for _, g := range p.Grants {
		if g.Role.Allows(c) {
			out = append(out, Scope{Workspace: g.Workspace, Projects: g.Projects})
		}
	}
	return out
}

// CanAccessProject reports whether the principal can read the given project in any workspace.
// Deprecated: use Can, which also checks the workspace.
func (p *Principal) CanAccessProject(project string) bool {
	if p == nil {
		return false
	}
	for _, g := range p.Grants {
		if g.Role.Allows(CapRead) && matchesAny(g.Projects, project) {
			return true
		}
	}
	return false
}

func buildGrants(role Role, workspaces, projects []string, extra []config.GrantConfig) ([]Grant, Role) {
	if len(workspaces) == 0 {
		workspaces = []string{"default"}
	}
	if len(projects) == 0 {
		projects = []string{"*"}
	}
	grants := make([]Grant, 0, len(workspaces)+len(extra))
	for _, ws := range workspaces {
		grants = append(grants, Grant{Workspace: ws, Role: role, Projects: projects})
	}
	maxRole := role
	for _, g := range extra {
		gp := g.Projects
		if len(gp) == 0 {
			gp = []string{"*"}
		}
		grants = append(grants, Grant{Workspace: g.Workspace, Role: Role(g.Role), Projects: gp})
		if Role(g.Role).Level() > maxRole.Level() {
			maxRole = Role(g.Role)
		}
	}
	return grants, maxRole
}

type contextKey struct{}

// WithPrincipal attaches a Principal to the context.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}

// FromContext retrieves the Principal from the context.
func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(contextKey{}).(*Principal)
	return p, ok
}

type tokenEntry struct {
	id        string
	name      string
	hashBytes []byte
	role      Role
	projects  []string
	grants    []Grant
	trusted   bool
}

func (e tokenEntry) principal() *Principal {
	return &Principal{
		TokenID:  e.id,
		Name:     e.name,
		Role:     e.role,
		Projects: e.projects,
		Grants:   e.grants,
		Trusted:  e.trusted,
	}
}

// AnonymousPrincipal is used when allow_anonymous_readonly is enabled:
// read-only access to the default workspace.
func AnonymousPrincipal() *Principal {
	grants, _ := buildGrants(RoleReader, []string{"default"}, []string{"*"}, nil)
	return &Principal{TokenID: "anonymous", Name: "anonymous", Role: RoleReader, Projects: []string{"*"}, Grants: grants}
}

// Authenticator validates HTTP Bearer tokens against configured token hashes.
type Authenticator struct {
	allowAnonymousReadonly bool
	tokens                 []tokenEntry
}

// NewAuthenticator constructs an Authenticator from AuthConfig.
func NewAuthenticator(cfg config.AuthConfig) (*Authenticator, error) {
	entries := make([]tokenEntry, 0, len(cfg.Tokens))
	for _, t := range cfg.Tokens {
		hb, err := hex.DecodeString(strings.TrimSpace(t.TokenHash))
		if err != nil {
			return nil, err
		}
		grants, maxRole := buildGrants(Role(t.Role), t.Workspaces, t.Projects, t.Grants)
		entries = append(entries, tokenEntry{
			id:        t.ID,
			name:      t.Name,
			hashBytes: hb,
			role:      maxRole,
			projects:  t.Projects,
			grants:    grants,
			trusted:   t.TrustedEnvironment,
		})
	}
	return &Authenticator{
		allowAnonymousReadonly: cfg.AllowAnonymousReadonly,
		tokens:                 entries,
	}, nil
}

// AuthenticateToken verifies a raw Bearer token string and returns the matching Principal.
func (a *Authenticator) AuthenticateToken(rawToken string) (*Principal, bool) {
	sum := sha256.Sum256([]byte(rawToken))
	for _, entry := range a.tokens {
		if len(entry.hashBytes) == len(sum) && subtle.ConstantTimeCompare(entry.hashBytes, sum[:]) == 1 {
			return entry.principal(), true
		}
	}
	return nil, false
}

// Middleware wraps an http.Handler with Bearer token authentication.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			if a.allowAnonymousReadonly {
				p := AnonymousPrincipal()
				next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
				return
			}
			http.Error(w, "missing Authorization header", http.StatusUnauthorized)
			return
		}

		const prefix = "Bearer "
		if !strings.HasPrefix(authHeader, prefix) {
			http.Error(w, "invalid Authorization scheme", http.StatusUnauthorized)
			return
		}
		rawToken := strings.TrimSpace(strings.TrimPrefix(authHeader, prefix))
		if rawToken == "" {
			http.Error(w, "empty Bearer token", http.StatusUnauthorized)
			return
		}

		p, ok := a.AuthenticateToken(rawToken)
		if !ok {
			http.Error(w, "invalid Bearer token", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}
