// Command skill-wiki-mcp runs the Skill Wiki MCP server over Streamable HTTP.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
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

// shutdownTimeout bounds how long in-flight requests may finish before
// remaining connections (e.g. idle SSE streams) are closed forcibly.
const shutdownTimeout = 5 * time.Second

func main() {
	if len(os.Args) > 1 && os.Args[1] == "push" {
		if err := cli.RunPush(os.Args[2:]); err != nil {
			slog.Error("push failed", "error", err)
			os.Exit(1)
		}
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if err := run(logger, os.Args[1:]); err != nil {
		logger.Error("skill-wiki-mcp failed", "error", err)
		os.Exit(1)
	}
}

// run starts the server and blocks until it is stopped by a signal or fails.
// It returns an error for any startup or serve failure so that main can exit
// non-zero, and so that deferred cleanup (closing the store) always runs.
func run(logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("skill-wiki-mcp", flag.ContinueOnError)
	configPath := fs.String("config", os.Getenv("SKILL_WIKI_CONFIG"), "Path to YAML config file")
	listenAddr := fs.String("listen", "", "Override server.listen_addr")
	dataDir := fs.String("data-dir", "", "Override server.data_dir")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		if fs.Arg(0) == "push" {
			return errors.New("the push subcommand must come first: skill-wiki-mcp push [push flags]")
		}
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	cfg, err := config.LoadWithOverrides(*configPath, config.Overrides{
		ListenAddr: *listenAddr,
		DataDir:    *dataDir,
	})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return fmt.Errorf("open sqlite store: %w", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Error("failed to close sqlite store", "error", err)
		}
	}()

	if err := st.Migrate(context.Background(), migrations.InitSQL, migrations.EmbeddingsSQL); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	repo, err := storage.NewRepo(cfg.RepoDir(), cfg.Server.GitEnabled, cfg.Server.GitAuthorName, cfg.Server.GitAuthorEmail)
	if err != nil {
		return fmt.Errorf("initialize storage repo: %w", err)
	}

	authenticator, err := auth.NewAuthenticator(cfg.Auth)
	if err != nil {
		return fmt.Errorf("initialize authenticator: %w", err)
	}

	srv, err := mcpserver.New(cfg, st, repo)
	if err != nil {
		return fmt.Errorf("initialize mcp server: %w", err)
	}

	// Listen before serving so that bind errors (address in use, permission
	// denied) are reported synchronously as a startup failure.
	ln, err := net.Listen("tcp", cfg.Server.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Server.ListenAddr, err)
	}

	httpSrv := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           srv.HTTPHandler(authenticator),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("starting skill-wiki-mcp", "listen_addr", ln.Addr().String(), "data_dir", cfg.Server.DataDir)
		serveErr <- httpSrv.Serve(ln)
	}()

	var runErr error
	select {
	case <-ctx.Done():
		logger.Info("shutting down skill-wiki-mcp")
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("http server: %w", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		// Long-lived Streamable HTTP (SSE) streams never go idle, so Shutdown
		// can time out while clients are connected. Force-close them.
		logger.Warn("graceful shutdown timed out; closing remaining connections", "error", err)
		if err := httpSrv.Close(); err != nil {
			logger.Error("failed to close http server", "error", err)
		}
	}
	return runErr
}
