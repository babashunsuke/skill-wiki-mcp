// Package mcpserver implements the MCP server, tools, and resources for skill-wiki-mcp.
package mcpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/syun/skill-wiki-mcp/internal/auth"
	"github.com/syun/skill-wiki-mcp/internal/config"
	"github.com/syun/skill-wiki-mcp/internal/ingest"
	"github.com/syun/skill-wiki-mcp/internal/search"
	"github.com/syun/skill-wiki-mcp/internal/storage"
	"github.com/syun/skill-wiki-mcp/internal/store"
	"github.com/syun/skill-wiki-mcp/internal/web"
	"github.com/syun/skill-wiki-mcp/internal/wiki"
)

const serverVersion = "0.5.0"

// Server bundles the MCP server with backing store, storage, and config.
type Server struct {
	mcpServer *mcp.Server
	cfg       *config.Config
	store     *store.Store
	repo      *storage.Repo
	ingestMgr *ingest.Manager
	embedder  search.EmbeddingProvider
	startedAt time.Time
}

// New creates and configures the skill-wiki-mcp Server with all tools and resources.
func New(cfg *config.Config, st *store.Store, repo *storage.Repo) (*Server, error) {
	if err := wiki.EnsureInitialized(context.Background(), repo); err != nil {
		return nil, err
	}
	ingestMgr, err := ingest.NewManager(cfg.Server.DataDir, st, repo)
	if err != nil {
		return nil, err
	}

	var embedder search.EmbeddingProvider
	if cfg.Embedding.Enabled && cfg.Embedding.Endpoint != "" {
		emb, err := search.NewOpenAIEmbedder(
			cfg.Embedding.Endpoint,
			cfg.Embedding.APIKey,
			cfg.Embedding.Model,
			time.Duration(cfg.Embedding.TimeoutSeconds)*time.Second,
		)
		if err != nil {
			return nil, err
		}
		embedder = emb
	}

	s := &Server{
		cfg:       cfg,
		store:     st,
		repo:      repo,
		ingestMgr: ingestMgr,
		embedder:  embedder,
		startedAt: time.Now().UTC(),
	}

	caps := &mcp.ServerCapabilities{}
	caps.AddExtension(sep2640ExtensionID, nil)

	mcpSrv := mcp.NewServer(&mcp.Implementation{
		Name:    "skill-wiki-mcp",
		Version: serverVersion,
	}, &mcp.ServerOptions{
		Capabilities: caps,
	})

	s.mcpServer = mcpSrv
	s.registerSkillTools()
	s.registerSkillLifecycleTools()
	s.registerWikiTools()
	s.registerIngestTools()
	s.registerAdminTools()
	s.registerResources()

	return s, nil
}

// MCPServer returns the underlying go-sdk *mcp.Server.
func (s *Server) MCPServer() *mcp.Server {
	return s.mcpServer
}

// HTTPHandler returns an authenticated Streamable HTTP handler mounted at /mcp.
func (s *Server) HTTPHandler(authenticator *auth.Authenticator) http.Handler {
	streamHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return s.mcpServer
	}, nil)

	mux := http.NewServeMux()
	mux.Handle("/mcp", authenticator.Middleware(s.sep2640HTTPMiddleware(streamHandler)))
	sessions := auth.NewSessionManager(authenticator, s.cfg.Auth.SessionSecret)
	webHandler := web.NewHandler(s.store, s.repo, sessions, s.embedder, s.startedAt)
	webHandler.RegisterRoutes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/ui", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	return mux
}

func (s *Server) indexEmbedding(ctx context.Context, entityType, entityID, text string) {
	if s.embedder == nil || text == "" {
		return
	}
	vec, err := s.embedder.Embed(ctx, text)
	if err != nil {
		slog.Warn("embedding generation failed", "entity_type", entityType, "entity_id", entityID, "error", err)
		return
	}
	if err := s.store.UpsertEmbedding(ctx, entityType, entityID, s.embedder.Name(), vec); err != nil {
		slog.Warn("embedding persistence failed", "entity_type", entityType, "entity_id", entityID, "error", err)
	}
}

func requirePrincipal(ctx context.Context) (*auth.Principal, error) {
	p, ok := auth.FromContext(ctx)
	if !ok || p == nil {
		return nil, errors.New("unauthenticated: missing principal in context")
	}
	return p, nil
}

func requireRead(ctx context.Context) (*auth.Principal, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if !p.Role.CanRead() {
		return nil, errors.New("permission denied: read access required")
	}
	return p, nil
}

func requireWrite(ctx context.Context, project string) (*auth.Principal, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if !p.Role.CanWrite() {
		return nil, errors.New("permission denied: editor or admin role required")
	}
	if project != "" && !p.CanAccessProject(project) {
		return nil, errors.New("permission denied: project access restricted")
	}
	return p, nil
}
