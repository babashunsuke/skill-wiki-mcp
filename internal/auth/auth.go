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

	"github.com/syun/skill-wiki-mcp/internal/config"
)

// Role represents an authorization role.
type Role string

const (
	RoleReadOnly Role = "readonly"
	RoleEditor   Role = "editor"
	RoleAdmin    Role = "admin"
)

// CanRead reports whether the role permits read operations.
func (r Role) CanRead() bool {
	return r == RoleReadOnly || r == RoleEditor || r == RoleAdmin
}

// CanWrite reports whether the role permits creating or updating skills and wiki articles.
func (r Role) CanWrite() bool {
	return r == RoleEditor || r == RoleAdmin
}

// IsAdmin reports whether the role permits administrative operations (publish, rollback, config).
func (r Role) IsAdmin() bool {
	return r == RoleAdmin
}

// Principal represents an authenticated caller and its permissions.
type Principal struct {
	TokenID  string
	Name     string
	Role     Role
	Projects []string
}

// CanAccessProject reports whether the principal is allowed to access the given project.
func (p *Principal) CanAccessProject(project string) bool {
	if p == nil {
		return false
	}
	if slices.Contains(p.Projects, "*") {
		return true
	}
	return slices.Contains(p.Projects, project)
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
		entries = append(entries, tokenEntry{
			id:        t.ID,
			name:      t.Name,
			hashBytes: hb,
			role:      Role(t.Role),
			projects:  t.Projects,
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
			return &Principal{
				TokenID:  entry.id,
				Name:     entry.name,
				Role:     entry.role,
				Projects: entry.projects,
			}, true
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
				p := &Principal{
					TokenID:  "anonymous",
					Name:     "anonymous",
					Role:     RoleReadOnly,
					Projects: []string{"*"},
				}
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
