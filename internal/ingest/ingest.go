// Package ingest manages transactional Wiki-fication sessions with staging, optimistic locking, and rollback.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/internal/wiki"
)

var (
	// ErrSessionNotActive indicates the ingest session is committed, aborted, or expired.
	ErrSessionNotActive = errors.New("ingest session is not active")
)

// StagedOperation represents a pending wiki_create or wiki_update within an ingest transaction.
type StagedOperation struct {
	Slug             string                `json:"slug"`
	Title            string                `json:"title"`
	Category         string                `json:"category"`
	Status           string                `json:"status"`
	Summary          string                `json:"summary"`
	Content          string                `json:"content"`
	SourceRefs       []store.WikiSourceRef `json:"source_refs"`
	RelatedSlugs     []string              `json:"related_slugs"`
	ExpectedRevision int                   `json:"expected_revision"`
	IsUpdate         bool                  `json:"is_update"`
	Domains          []string              `json:"domains,omitempty"`
	Author           string                `json:"author,omitempty"`
}

// ConflictInput describes a contradiction detected by the AI agent during ingest.
type ConflictInput struct {
	WikiSlug            string   `json:"wiki_slug"`
	Description         string   `json:"description"`
	ConflictingSkillIDs []string `json:"conflicting_skill_ids"`
}

// Manager coordinates active ingest transactions and staging files.
type Manager struct {
	stagingRoot string
	store       *store.Store
	repo        *storage.Repo
	mu          sync.Mutex
	staged      map[string][]StagedOperation
}

// NewManager creates an ingest Manager.
func NewManager(dataDir string, st *store.Store, repo *storage.Repo) (*Manager, error) {
	root := filepath.Join(dataDir, "staging")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create staging dir: %w", err)
	}
	return &Manager{
		stagingRoot: root,
		store:       st,
		repo:        repo,
		staged:      make(map[string][]StagedOperation),
	}, nil
}

// Begin starts a new transactional ingest session and returns its ID, expiry, and SCHEMA.md content.
// All skills must belong to workspace: knowledge is never merged across workspaces.
func (m *Manager) Begin(ctx context.Context, skillIDs []string, agentName string, ttlSeconds int, workspace, tokenID string) (string, time.Time, string, error) {
	if len(skillIDs) == 0 {
		return "", time.Time{}, "", errors.New("skill_ids must not be empty")
	}
	for _, sid := range skillIDs {
		sk, err := m.store.GetSkillByID(ctx, sid)
		if err != nil {
			return "", time.Time{}, "", fmt.Errorf("skill %q: %w", sid, err)
		}
		if sk.Workspace != workspace {
			return "", time.Time{}, "", fmt.Errorf("skill %q is not in workspace %q: an ingest session works inside one workspace", sid, workspace)
		}
	}

	if ttlSeconds <= 0 || ttlSeconds > 86400 {
		ttlSeconds = 1800
	}
	ingestID := uuid.NewString()
	expiresAt := time.Now().UTC().Add(time.Duration(ttlSeconds) * time.Second)
	stagingDir := filepath.Join(m.stagingRoot, ingestID)
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return "", time.Time{}, "", err
	}

	if err := m.store.CreateIngestSession(ctx, ingestID, agentName, skillIDs, stagingDir, expiresAt, workspace, tokenID); err != nil {
		_ = os.RemoveAll(stagingDir)
		return "", time.Time{}, "", err
	}

	m.mu.Lock()
	m.staged[ingestID] = nil
	m.mu.Unlock()

	schemaBytes, err := m.repo.ReadRepoFile("SCHEMA.md")
	if err != nil {
		schemaBytes = []byte(wiki.DefaultSchemaMD)
	}
	return ingestID, expiresAt, string(schemaBytes), nil
}

// ValidateActive verifies that the ingest session exists, is active, and has not expired.
func (m *Manager) ValidateActive(ctx context.Context, ingestID string) (*store.IngestSessionRow, error) {
	sess, err := m.store.GetIngestSession(ctx, ingestID)
	if err != nil {
		return nil, err
	}
	if sess.Status != "active" {
		return nil, fmt.Errorf("%w: status is %s", ErrSessionNotActive, sess.Status)
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		_ = m.store.UpdateIngestSessionStatus(ctx, ingestID, "expired")
		m.cleanupStaging(ingestID, sess.StagingDir)
		return nil, fmt.Errorf("%w: session expired", ErrSessionNotActive)
	}
	return sess, nil
}

// Stage records a pending wiki_create or wiki_update into the ingest session.
func (m *Manager) Stage(ctx context.Context, ingestID string, op StagedOperation) error {
	sess, err := m.ValidateActive(ctx, ingestID)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	ops := m.loadOpsLocked(ingestID, sess.StagingDir)
	replaced := false
	for i := range ops {
		if ops[i].Slug == op.Slug {
			ops[i] = op
			replaced = true
			break
		}
	}
	if !replaced {
		ops = append(ops, op)
	}
	m.staged[ingestID] = ops
	return m.saveOpsLocked(sess.StagingDir, ops)
}

// Commit atomically applies all staged operations, detects revision conflicts, records any reported conflicts,
// updates index.md and changelog.md, and creates a single Git commit.
func (m *Manager) Commit(ctx context.Context, ingestID, commitMsg string, conflicts []ConflictInput) ([]string, string, error) {
	sess, err := m.ValidateActive(ctx, ingestID)
	if err != nil {
		return nil, "", err
	}

	m.mu.Lock()
	ops := m.loadOpsLocked(ingestID, sess.StagingDir)
	m.mu.Unlock()

	if len(ops) == 0 && len(conflicts) == 0 {
		return nil, "", errors.New("no staged wiki operations to commit")
	}

	rawPaths := make(map[string]string)
	batch := make([]store.SaveWikiParams, 0, len(ops))
	slugToWikiID := make(map[string]string, len(ops))

	for _, op := range ops {
		catSlug := security.Slugify(op.Category)
		if catSlug == "" {
			catSlug = "general"
		}
		wikiID := uuid.NewString()
		path := storage.WikiArticleRelPath(sess.Workspace, catSlug, op.Slug)
		if op.IsUpdate {
			existing, _, _, err := m.store.GetWikiArticleBySlug(ctx, sess.Workspace, op.Slug)
			if err != nil {
				return nil, "", fmt.Errorf("lookup wiki %q for update: %w", op.Slug, store.ErrNotFound)
			}
			wikiID = existing.ID
			path = storage.KeepWikiPath(sess.Workspace, existing.StoragePath, existing.Category, catSlug, op.Slug)
		}
		slugToWikiID[op.Slug] = wikiID

		for _, ref := range op.SourceRefs {
			sk, err := m.store.GetSkillByID(ctx, ref.SkillID)
			if err != nil || sk.Workspace != sess.Workspace {
				return nil, "", fmt.Errorf("source skill %q is not in workspace %q", ref.SkillID, sess.Workspace)
			}
			ver, _, err := m.store.GetSkillVersion(ctx, ref.SkillID, ref.SkillVersion)
			if err == nil {
				rawPaths[ref.SkillID+":"+ref.SkillVersion] = ver.StoragePath
			}
		}

		status := op.Status
		if status == "" {
			status = "active"
		}
		batch = append(batch, store.SaveWikiParams{
			Article: store.WikiArticle{
				ID:          wikiID,
				Workspace:   sess.Workspace,
				Slug:        op.Slug,
				Title:       op.Title,
				Category:    catSlug,
				Status:      status,
				StoragePath: path,
				Summary:     op.Summary,
			},
			Content:          op.Content,
			SourceRefs:       op.SourceRefs,
			RelatedSlugs:     op.RelatedSlugs,
			ExpectedRevision: op.ExpectedRevision,
			IsUpdate:         op.IsUpdate,
			Domains:          op.Domains,
			Author:           op.Author,
			Note:             "ingest " + ingestID,
		})
	}

	conflictRows := make([]store.WikiConflict, 0, len(conflicts))
	now := time.Now().UTC()
	for _, c := range conflicts {
		wID, ok := slugToWikiID[c.WikiSlug]
		if !ok {
			existing, _, _, err := m.store.GetWikiArticleBySlug(ctx, sess.Workspace, c.WikiSlug)
			if err != nil {
				return nil, "", fmt.Errorf("conflict references unknown wiki slug %q", c.WikiSlug)
			}
			wID = existing.ID
		}
		conflictRows = append(conflictRows, store.WikiConflict{
			ID:                  uuid.NewString(),
			WikiID:              wID,
			Description:         c.Description,
			ConflictingSkillIDs: c.ConflictingSkillIDs,
			Status:              "open",
			CreatedAt:           now,
		})
	}

	savedArticles, err := m.store.SaveWikiBatch(ctx, batch, conflictRows)
	if err != nil {
		return nil, "", err
	}

	filesToWrite := make(map[string][]byte)
	savedIDs := make([]string, 0, len(savedArticles))
	for i, art := range savedArticles {
		savedIDs = append(savedIDs, art.ID)
		// If a conflict was attached, reflect conflict_review in frontmatter too.
		for _, cr := range conflictRows {
			if cr.WikiID == art.ID {
				art.Status = "conflict_review"
			}
		}
		filesToWrite[art.StoragePath] = wiki.RenderArticleMarkdown(art, ops[i].Content, ops[i].SourceRefs, rawPaths)
	}

	allArticles, err := m.store.ListAllWikiArticles(ctx)
	if err == nil {
		filesToWrite["index.md"] = wiki.RenderIndexMD(allArticles)
	}
	existingChangelog, _ := m.repo.ReadRepoFile("changelog.md")
	if commitMsg == "" {
		commitMsg = fmt.Sprintf("wiki: ingest %d article(s) by %s", len(savedArticles), sess.AgentName)
	}
	filesToWrite["changelog.md"] = wiki.AppendChangelog(existingChangelog, commitMsg)

	commitHash, err := m.repo.WriteAndCommitFiles(ctx, filesToWrite, commitMsg)
	if err != nil {
		return nil, "", fmt.Errorf("write wiki files: %w", err)
	}

	_ = m.store.UpdateIngestSessionStatus(ctx, ingestID, "committed")
	m.cleanupStaging(ingestID, sess.StagingDir)
	return savedIDs, commitHash, nil
}

// StagedOps returns the operations staged so far in an ingest session.
func (m *Manager) StagedOps(ingestID, stagingDir string) []StagedOperation {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]StagedOperation(nil), m.loadOpsLocked(ingestID, stagingDir)...)
}

// Abort cancels an active ingest session and discards all staged changes.
func (m *Manager) Abort(ctx context.Context, ingestID string) error {
	sess, err := m.store.GetIngestSession(ctx, ingestID)
	if err != nil {
		return err
	}
	if sess.Status != "active" {
		return fmt.Errorf("%w: status is %s", ErrSessionNotActive, sess.Status)
	}
	if err := m.store.UpdateIngestSessionStatus(ctx, ingestID, "aborted"); err != nil {
		return err
	}
	m.cleanupStaging(ingestID, sess.StagingDir)
	return nil
}

func (m *Manager) loadOpsLocked(ingestID, stagingDir string) []StagedOperation {
	if ops, ok := m.staged[ingestID]; ok && ops != nil {
		return ops
	}
	data, err := os.ReadFile(filepath.Join(stagingDir, "ops.json"))
	if err != nil {
		return nil
	}
	var ops []StagedOperation
	_ = json.Unmarshal(data, &ops)
	m.staged[ingestID] = ops
	return ops
}

func (m *Manager) saveOpsLocked(stagingDir string, ops []StagedOperation) error {
	data, err := json.MarshalIndent(ops, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stagingDir, "ops.json"), data, 0o644)
}

func (m *Manager) cleanupStaging(ingestID, stagingDir string) {
	m.mu.Lock()
	delete(m.staged, ingestID)
	m.mu.Unlock()
	if stagingDir != "" {
		_ = os.RemoveAll(stagingDir)
	}
}
