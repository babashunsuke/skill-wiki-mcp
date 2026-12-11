// Command skill-wiki-mcp runs the Skill Wiki MCP server over Streamable HTTP.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/syun/skill-wiki-mcp/internal/auth"
	"github.com/syun/skill-wiki-mcp/internal/cli"
	"github.com/syun/skill-wiki-mcp/internal/config"
	"github.com/syun/skill-wiki-mcp/internal/mcpserver"
	"github.com/syun/skill-wiki-mcp/internal/storage"
	"github.com/syun/skill-wiki-mcp/internal/store"
	"github.com/syun/skill-wiki-mcp/migrations"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "push" {
		if err := cli.RunPush(os.Args[2:]); err != nil {
			slog.Error("push failed", "error", err)
			os.Exit(1)
		}
		return
	}

	configPath := flag.String("config", os.Getenv("SKILL_WIKI_CONFIG"), "Path to YAML config file")
	listenAddr := flag.String("listen", "", "Override server.listen_addr")
	dataDir := flag.String("data-dir", "", "Override server.data_dir")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("failed to load config", "error", err)
		os.Exit(1)
	}
	if *listenAddr != "" {
		cfg.Server.ListenAddr = *listenAddr
	}
	if *dataDir != "" {
		cfg.Server.DataDir = *dataDir
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		logger.Error("failed to open sqlite store", "error", err)
		os.Exit(1)
	}
	defer func() { _ = st.Close() }()

	if err := st.Migrate(context.Background(), migrations.InitSQL, migrations.EmbeddingsSQL); err != nil {
		logger.Error("failed to migrate database", "error", err)
		os.Exit(1)
	}

	repo, err := storage.NewRepo(cfg.RepoDir(), cfg.Server.GitEnabled, cfg.Server.GitAuthorName, cfg.Server.GitAuthorEmail)
	if err != nil {
		logger.Error("failed to initialize storage repo", "error", err)
		os.Exit(1)
	}

	authenticator, err := auth.NewAuthenticator(cfg.Auth)
	if err != nil {
		logger.Error("failed to initialize authenticator", "error", err)
		os.Exit(1)
	}

	srv, err := mcpserver.New(cfg, st, repo)
	if err != nil {
		logger.Error("failed to initialize mcp server", "error", err)
		os.Exit(1)
	}
	httpSrv := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           srv.HTTPHandler(authenticator),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("starting skill-wiki-mcp", "listen_addr", cfg.Server.ListenAddr, "data_dir", cfg.Server.DataDir)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down skill-wiki-mcp")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
	}
}
