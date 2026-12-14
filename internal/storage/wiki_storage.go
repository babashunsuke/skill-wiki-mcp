package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
)

// WikiArticleRelPath returns the relative path inside RepoDir for a new Wiki
// article. Slugs are unique per workspace, so articles outside the default
// workspace live under workspaces/<workspace>/ to keep files apart; the
// default workspace keeps the original wiki/<category>/<slug>.md layout.
// Existing articles keep their stored path (see KeepWikiPath).
func WikiArticleRelPath(workspace, categorySlug, articleSlug string) string {
	if workspace == "" || workspace == "default" {
		return filepath.ToSlash(filepath.Join("wiki", categorySlug, articleSlug+".md"))
	}
	return filepath.ToSlash(filepath.Join("workspaces", workspace, "wiki", categorySlug, articleSlug+".md"))
}

// KeepWikiPath returns the path to store an updated article at: its current
// path while the category is unchanged (articles created before per-workspace
// paths stay where they are), otherwise the path for the new category.
func KeepWikiPath(workspace, currentPath, currentCategory, newCategory, articleSlug string) string {
	if currentPath != "" && currentCategory == newCategory {
		return currentPath
	}
	return WikiArticleRelPath(workspace, newCategory, articleSlug)
}

// WriteRepoFile writes a single file inside RepoDir (e.g., SCHEMA.md, index.md, wiki/...) without committing.
func (r *Repo) WriteRepoFile(relPath string, data []byte) error {
	cleanRel, err := security.ValidateRelativePath(relPath)
	if err != nil {
		return err
	}
	if err := security.EnsureNoSymlink(r.rootDir, cleanRel); err != nil {
		return err
	}
	absPath := filepath.Join(r.rootDir, filepath.FromSlash(cleanRel))
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return fmt.Errorf("create parent dir: %w", err)
	}
	return os.WriteFile(absPath, data, 0o644)
}

// ReadRepoFile reads a file inside RepoDir safely.
func (r *Repo) ReadRepoFile(relPath string) ([]byte, error) {
	cleanRel, err := security.ValidateRelativePath(relPath)
	if err != nil {
		return nil, err
	}
	if err := security.EnsureNoSymlink(r.rootDir, cleanRel); err != nil {
		return nil, err
	}
	absPath := filepath.Join(r.rootDir, filepath.FromSlash(cleanRel))
	return os.ReadFile(absPath)
}

// RepoFileExists reports whether a relative path exists inside RepoDir.
func (r *Repo) RepoFileExists(relPath string) bool {
	cleanRel, err := security.ValidateRelativePath(relPath)
	if err != nil {
		return false
	}
	_, err = os.Lstat(filepath.Join(r.rootDir, filepath.FromSlash(cleanRel)))
	return err == nil
}

// WriteAndCommitFiles writes multiple relative paths inside RepoDir and commits them in a single Git commit.
func (r *Repo) WriteAndCommitFiles(ctx context.Context, files map[string][]byte, commitMsg string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	relPaths := make([]string, 0, len(files))
	for rel, data := range files {
		if err := r.WriteRepoFile(rel, data); err != nil {
			return "", err
		}
		relPaths = append(relPaths, rel)
	}

	if !r.gitEnabled || len(relPaths) == 0 {
		return "", nil
	}
	return r.commitPaths(ctx, relPaths, commitMsg)
}
