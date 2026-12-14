package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
)

// PublishedSkillRelDir returns the relative directory path for a published skill.
func PublishedSkillRelDir(projectSlug, skillSlug string) string {
	return filepath.ToSlash(filepath.Join("published", "skills", projectSlug, skillSlug))
}

// PublishSkill copies the approved skill version files into published/skills/<project>/<slug>/ and commits to Git.
func (r *Repo) PublishSkill(ctx context.Context, rawRelDir, projectSlug, skillSlug, version string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	pubRelDir := PublishedSkillRelDir(projectSlug, skillSlug)
	if err := security.EnsureNoSymlink(r.rootDir, pubRelDir); err != nil {
		return "", err
	}
	srcAbs := filepath.Join(r.rootDir, filepath.FromSlash(rawRelDir))
	dstAbs := filepath.Join(r.rootDir, filepath.FromSlash(pubRelDir))

	_ = os.RemoveAll(dstAbs)
	if err := os.MkdirAll(dstAbs, 0o755); err != nil {
		return "", fmt.Errorf("create published dir: %w", err)
	}

	err := filepath.WalkDir(srcAbs, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcAbs, p)
		if err != nil || rel == "." {
			return err
		}
		target := filepath.Join(dstAbs, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		return "", err
	}

	if r.gitEnabled {
		if _, err := r.commitPaths(ctx, []string{pubRelDir}, fmt.Sprintf("skill: publish %s v%s", skillSlug, version)); err != nil {
			return "", err
		}
	}
	return pubRelDir, nil
}

// UnpublishSkill removes a skill from published/skills/<project>/<slug>/ and commits the removal to Git.
func (r *Repo) UnpublishSkill(ctx context.Context, projectSlug, skillSlug, status string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	pubRelDir := PublishedSkillRelDir(projectSlug, skillSlug)
	dstAbs := filepath.Join(r.rootDir, filepath.FromSlash(pubRelDir))
	if _, err := os.Stat(dstAbs); os.IsNotExist(err) {
		return nil
	}
	if err := os.RemoveAll(dstAbs); err != nil {
		return err
	}
	if r.gitEnabled {
		_, err := r.commitPaths(ctx, []string{pubRelDir}, fmt.Sprintf("skill: set %s status to %s", skillSlug, status))
		return err
	}
	return nil
}
