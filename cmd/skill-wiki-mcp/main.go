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
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/cli"
	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/internal/version"
	"github.com/babashunsuke/skill-wiki-mcp/migrations"
)

// shutdownTimeout bounds how long in-flight requests may finish before
// remaining connections (e.g. idle SSE streams) are closed forcibly.
const shutdownTimeout = 5 * time.Second

// graphSyncInterval is how often the whole system part of the knowledge graph
// is rebuilt as a safety net. Changed workspaces are already rebuilt before
// the next graph read (store.RefreshSystemGraph).
const graphSyncInterval = 10 * time.Minute

func main() {
	if len(os.Args) > 1 && os.Args[1] == "bootstrap-skills" {
		if err := runBootstrapSkills(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "bootstrap-skills:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "token" {
		if err := runToken(os.Stdout, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "token:", err)
			os.Exit(2)
		}
		return
	}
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
		if printSetupHint(os.Stderr, err) {
			os.Exit(exitConfig)
		}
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
	showVersion := fs.Bool("version", false, "Print the version and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println(version.String())
		return nil
	}
	if fs.NArg() > 0 {
		if fs.Arg(0) == "push" || fs.Arg(0) == "bootstrap-skills" || fs.Arg(0) == "token" {
			return fmt.Errorf("the %s subcommand must come first: skill-wiki-mcp %s [flags]", fs.Arg(0), fs.Arg(0))
		}
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	cfg, err := config.LoadWithOverrides(*configPath, config.Overrides{
		ListenAddr: *listenAddr,
		DataDir:    *dataDir,
	})
	if err != nil {
		return &setupError{err: fmt.Errorf("load config: %w", err), configPath: *configPath}
	}

	// Validate auth before touching the data directory, so a bad config
	// fails without creating files (possibly as the wrong user).
	authenticator, err := auth.NewAuthenticator(cfg.Auth)
	if err != nil {
		return &setupError{err: fmt.Errorf("initialize authenticator: %w", err), configPath: *configPath}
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

	if err := st.Migrate(context.Background(), migrations.All()...); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	repo, err := storage.NewRepo(cfg.RepoDir(), cfg.Server.GitEnabled, cfg.Server.GitAuthorName, cfg.Server.GitAuthorEmail)
	if err != nil {
		return fmt.Errorf("initialize storage repo: %w", err)
	}

	srv, err := mcpserver.New(cfg, st, repo)
	if err != nil {
		return fmt.Errorf("initialize mcp server: %w", err)
	}
	if !cfg.Server.DisableBootstrapSkills {
		// A failure here must not stop the server: the skills can be installed with the CLI.
		if err := srv.SyncBootstrapSkills(context.Background()); err != nil {
			logger.Warn("failed to sync bootstrap skills", "error", err)
		}
	}

	// Listen before serving so that bind errors (address in use, permission
	// denied) are reported synchronously as a startup failure.
	ln, err := net.Listen("tcp", cfg.Server.ListenAddr)
	if err != nil {
		err = fmt.Errorf("listen on %s: %w", cfg.Server.ListenAddr, err)
		if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EACCES) {
			return &setupError{err: err, configPath: *configPath, listenAddr: cfg.Server.ListenAddr}
		}
		return err
	}

	httpSrv := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           srv.HTTPHandler(authenticator),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	// Mirror skills, wiki articles, and experiences into the knowledge graph now and
	// periodically (graph_sync does the same on demand; graph reads refresh
	// changed workspaces first). Failures are logged only.
	go func() {
		ticker := time.NewTicker(graphSyncInterval)
		defer ticker.Stop()
		for {
			if _, err := st.SyncSystemGraph(ctx, ""); err != nil && ctx.Err() == nil {
				logger.Warn("knowledge graph sync failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("starting skill-wiki-mcp", "version", version.String(), "listen_addr", ln.Addr().String(), "data_dir", cfg.Server.DataDir)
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

// runBootstrapSkills writes the embedded bootstrap skills to a local skills
// directory, so an agent can learn to use this server without first calling it.
func runBootstrapSkills(args []string) error {
	fs := flag.NewFlagSet("bootstrap-skills", flag.ContinueOnError)
	dir := fs.String("dir", ".agents/skills", "Skills directory to write into (e.g. .claude/skills, .kiro/skills, .pi/skills)")
	only := fs.String("only", "", "Comma-separated skill names (default: all)")
	force := fs.Bool("force", false, "Overwrite existing files")
	list := fs.Bool("list", false, "List the bundled skills and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	skills, err := mcpserver.BootstrapFiles()
	if err != nil {
		return err
	}
	names := make([]string, 0, len(skills))
	for n := range skills {
		names = append(names, n)
	}
	sort.Strings(names)
	if *list {
		for _, n := range names {
			fmt.Println(n)
		}
		return nil
	}
	want := map[string]bool{}
	for _, n := range strings.Split(*only, ",") {
		if n = strings.TrimSpace(n); n != "" {
			if _, ok := skills[n]; !ok {
				return fmt.Errorf("unknown skill %q", n)
			}
			want[n] = true
		}
	}
	for _, n := range names {
		if len(want) > 0 && !want[n] {
			continue
		}
		for _, f := range skills[n] {
			dst := filepath.Join(*dir, n, filepath.FromSlash(f.Path))
			if _, err := os.Stat(dst); err == nil && !*force {
				return fmt.Errorf("%s exists (use -force to overwrite)", dst)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(dst, []byte(f.Content), 0o644); err != nil {
				return err
			}
			fmt.Println("wrote", dst)
		}
	}
	return nil
}
