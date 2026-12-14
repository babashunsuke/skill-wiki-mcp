package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
)

func TestAuthenticatorMiddleware(t *testing.T) {
	sum := sha256.Sum256([]byte("secret-editor-token"))
	cfg := config.AuthConfig{
		Tokens: []config.TokenConfig{
			{
				ID:        "tok-1",
				Name:      "editor-bot",
				TokenHash: hex.EncodeToString(sum[:]),
				Role:      "editor",
				Projects:  []string{"alpha"},
			},
		},
	}

	authn, err := NewAuthenticator(cfg)
	if err != nil {
		t.Fatal(err)
	}

	handler := authn.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := FromContext(r.Context())
		if !ok {
			t.Fatal("missing principal in context")
		}
		if p.Role != RoleEditor || !p.CanAccessProject("alpha") || p.CanAccessProject("beta") {
			t.Fatalf("unexpected principal permissions: %+v", p)
		}
		w.WriteHeader(http.StatusOK)
	}))

	// Missing Authorization header -> 401
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Invalid token -> 401
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Valid token -> 200
	req = httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer secret-editor-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}
