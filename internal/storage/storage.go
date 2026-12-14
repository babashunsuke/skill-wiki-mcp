// Package storage manages the on-disk Raw, Wiki, and Published directories and Git history.
package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
)

// Repo manages file storage and Git commits inside RepoDir.
type Repo struct {
	rootDir     string
	gitEnabled  bool
	authorName  string
	authorEmail string
	mu          sync.Mutex
}

// FilePayload represents a decoded file ready to be written to raw storage.
type FilePayload struct {
	RelPath   string
	Content   []byte
	SHA256    string
	SizeBytes int64
	MimeType  string
}

// NewRepo initializes the repository directory structure and Git repository if enabled.
func NewRepo(rootDir string, gitEnabled bool, authorName, authorEmail string) (*Repo, error) {
	r := &Repo{
		rootDir:     rootDir,
		gitEnabled:  gitEnabled,
		authorName:  authorName,
		authorEmail: authorEmail,
	}

	dirs := []string{
		r.rootDir,
		filepath.Join(r.rootDir, "raw", "skills"),
		filepath.Join(r.rootDir, "wiki"),
		filepath.Join(r.rootDir, "published", "skills"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, fmt.Errorf("create repo dir %s: %w", d, err)
		}
	}

	if r.gitEnabled {
		if err := r.ensureGitInit(context.Background()); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *Repo) ensureGitInit(ctx context.Context) error {
	gitDir := filepath.Join(r.rootDir, ".git")
	if _, err := os.Stat(gitDir); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}

	if _, err := r.runGit(ctx, "init"); err != nil {
		return fmt.Errorf("git init: %w", err)
	}
	if _, err := r.runGit(ctx, "config", "user.name", r.authorName); err != nil {
		return fmt.Errorf("git config user.name: %w", err)
	}
	if _, err := r.runGit(ctx, "config", "user.email", r.authorEmail); err != nil {
		return fmt.Errorf("git config user.email: %w", err)
	}
	return nil
}

// RawSkillRelDir returns the relative directory path for a specific raw skill version.
func RawSkillRelDir(projectSlug, skillSlug, version string) string {
	return filepath.ToSlash(filepath.Join("raw", "skills", projectSlug, skillSlug, "v"+version))
}

// WriteRawSkill writes immutable skill files to raw/skills/<project>/<skill>/v<version>/ and commits to Git.
func (r *Repo) WriteRawSkill(ctx context.Context, relDir string, files []FilePayload, commitMsg string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := security.EnsureNoSymlink(r.rootDir, relDir); err != nil {
		return err
	}

	absTargetDir := filepath.Join(r.rootDir, filepath.FromSlash(relDir))
	if _, err := os.Stat(absTargetDir); err == nil {
		return fmt.Errorf("raw skill directory already exists: %s", relDir)
	}

	if err := os.MkdirAll(absTargetDir, 0o755); err != nil {
		return fmt.Errorf("create raw skill dir: %w", err)
	}

	for _, f := range files {
		cleanRel, err := security.ValidateRelativePath(f.RelPath)
		if err != nil {
			return err
		}
		if err := security.EnsureNoSymlink(absTargetDir, cleanRel); err != nil {
			return err
		}
		destPath := filepath.Join(absTargetDir, filepath.FromSlash(cleanRel))
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return fmt.Errorf("create parent dir for %s: %w", cleanRel, err)
		}
		if err := os.WriteFile(destPath, f.Content, 0o644); err != nil {
			return fmt.Errorf("write file %s: %w", cleanRel, err)
		}
	}

	if r.gitEnabled {
		if _, err := r.commitPaths(ctx, []string{relDir}, commitMsg); err != nil {
			return err
		}
	}
	return nil
}

// RemoveRawSkillDir removes a newly written raw skill directory (e.g., to roll back after a DB failure).
func (r *Repo) RemoveRawSkillDir(relDir string) error {
	cleanRel, err := security.ValidateRelativePath(relDir)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return os.RemoveAll(filepath.Join(r.rootDir, filepath.FromSlash(cleanRel)))
}

// ReadSkillFile safely reads a file from a skill version directory, preventing traversal and symlink escapes.
func (r *Repo) ReadSkillFile(storageRelDir, fileRelPath string) ([]byte, error) {
	cleanDir, err := security.ValidateRelativePath(storageRelDir)
	if err != nil {
		return nil, err
	}
	cleanFile, err := security.ValidateRelativePath(fileRelPath)
	if err != nil {
		return nil, err
	}
	joinedRel := cleanDir + "/" + cleanFile
	if err := security.EnsureNoSymlink(r.rootDir, joinedRel); err != nil {
		return nil, err
	}

	absPath := filepath.Join(r.rootDir, filepath.FromSlash(joinedRel))
	info, err := os.Lstat(absPath)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, security.ErrSymlinkForbidden
	}
	if info.IsDir() {
		return nil, errors.New("target path is a directory")
	}
	return os.ReadFile(absPath)
}

// LatestCommit returns the short HEAD commit hash, or empty string if no commits exist yet.
func (r *Repo) LatestCommit(ctx context.Context) string {
	if !r.gitEnabled {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out, err := r.runGit(ctx, "rev-parse", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (r *Repo) commitPaths(ctx context.Context, relPaths []string, message string) (string, error) {
	addArgs := append([]string{"add", "--"}, relPaths...)
	if _, err := r.runGit(ctx, addArgs...); err != nil {
		return "", fmt.Errorf("git add: %w", err)
	}
	statusOut, err := r.runGit(ctx, "status", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("git status: %w", err)
	}
	if strings.TrimSpace(statusOut) == "" {
		return r.LatestCommitUnlocked(ctx), nil
	}
	if _, err := r.runGit(ctx, "commit", "-m", message); err != nil {
		return "", fmt.Errorf("git commit: %w", err)
	}
	return r.LatestCommitUnlocked(ctx), nil
}

// LatestCommitUnlocked returns the short HEAD commit hash without acquiring r.mu.
func (r *Repo) LatestCommitUnlocked(ctx context.Context) string {
	out, err := r.runGit(ctx, "rev-parse", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (r *Repo) runGit(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = r.rootDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// ComputeSHA256 returns the lowercase hex SHA-256 digest of data.
func ComputeSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// DetectMimeType infers a MIME type from file extension and content.
func DetectMimeType(relPath string, data []byte) string {
	switch strings.ToLower(filepath.Ext(relPath)) {
	case ".md", ".markdown":
		return "text/markdown"
	case ".json":
		return "application/json"
	case ".yaml", ".yml":
		return "application/yaml"
	case ".sh":
		return "text/x-shellscript"
	case ".py":
		return "text/x-python"
	case ".go":
		return "text/x-go"
	case ".txt":
		return "text/plain"
	default:
		return http.DetectContentType(data)
	}
}
