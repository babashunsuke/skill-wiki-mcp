package web

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/internal/wiki"
)

func (h *Handler) registerMaintenanceRoutes(mux *http.ServeMux, wrap func(http.Handler) http.Handler) {
	mux.Handle("/ui/maintenance", wrap(http.HandlerFunc(h.handleMaintenance)))
	mux.Handle("/ui/maintenance/integrity", wrap(http.HandlerFunc(h.handleMaintenanceIntegrity)))
	mux.Handle("/ui/maintenance/optimize", wrap(http.HandlerFunc(h.handleMaintenanceOptimize)))
	mux.Handle("/ui/maintenance/reindex", wrap(http.HandlerFunc(h.handleMaintenanceReindex)))
	mux.Handle("/ui/maintenance/export/db", wrap(http.HandlerFunc(h.handleExportDB)))
	mux.Handle("/ui/maintenance/export/repo", wrap(http.HandlerFunc(h.handleExportRepo)))
	mux.Handle("/ui/maintenance/import", wrap(http.HandlerFunc(h.handleImportSkill)))
	mux.Handle("/ui/wiki-merge", wrap(http.HandlerFunc(h.handleWikiMerge)))
}

func (h *Handler) requireAdminUI(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	p, _ := auth.FromContext(r.Context())
	if p == nil || !p.Role.IsAdmin() {
		http.Error(w, "admin role required", http.StatusForbidden)
		return nil, false
	}
	return p, true
}

func (h *Handler) handleMaintenance(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdminUI(w, r); !ok {
		return
	}
	var csrfToken string
	if c, err := r.Cookie(auth.CSRFCookieName); err == nil {
		csrfToken = c.Value
	}
	h.render(w, "maintenance", map[string]any{
		"Title":           "Maintenance",
		"Message":         r.URL.Query().Get("msg"),
		"Error":           r.URL.Query().Get("err"),
		"SemanticEnabled": h.embedder != nil,
		"CSRFToken":       csrfToken,
	})
}

func (h *Handler) handleMaintenanceIntegrity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p, ok := h.requireAdminUI(w, r)
	if !ok {
		return
	}
	res, err := h.store.IntegrityCheck(r.Context())
	if err != nil {
		redirectMaintenanceErr(w, r, err.Error())
		return
	}
	_ = h.store.RecordAudit(r.Context(), p.TokenID, string(p.Role), "ui_db_integrity", "db", "sqlite", "ok", map[string]string{"result": res})
	http.Redirect(w, r, "/ui/maintenance?msg="+url.QueryEscape("integrity_check: "+res), http.StatusSeeOther)
}

func (h *Handler) handleMaintenanceOptimize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p, ok := h.requireAdminUI(w, r)
	if !ok {
		return
	}
	if err := h.store.OptimizeAndVacuum(r.Context()); err != nil {
		redirectMaintenanceErr(w, r, err.Error())
		return
	}
	_ = h.store.RecordAudit(r.Context(), p.TokenID, string(p.Role), "ui_db_optimize", "db", "sqlite", "ok", nil)
	http.Redirect(w, r, "/ui/maintenance?msg=FTS5+optimize+and+VACUUM+completed", http.StatusSeeOther)
}

func (h *Handler) handleMaintenanceReindex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p, ok := h.requireAdminUI(w, r)
	if !ok {
		return
	}
	if h.embedder == nil {
		http.Redirect(w, r, "/ui/maintenance?err=semantic+embedding+is+disabled", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	skills, _ := h.store.ListSkills(ctx, store.ListSkillsFilter{Limit: 200})
	count := 0
	for _, sk := range skills {
		ver, _, err := h.store.GetSkillVersion(ctx, sk.ID, sk.ActiveVersion)
		if err != nil {
			continue
		}
		if vec, err := h.embedder.Embed(ctx, sk.Name+"\n"+sk.Description+"\n"+ver.SkillMDContent); err == nil {
			if h.store.UpsertEmbedding(ctx, "skill", sk.ID, h.embedder.Name(), vec) == nil {
				count++
			}
		}
	}
	articles, _ := h.store.ListAllWikiArticles(ctx)
	for _, art := range articles {
		if art.Status == "archived" {
			continue
		}
		if data, err := h.repo.ReadRepoFile(art.StoragePath); err == nil {
			if vec, err := h.embedder.Embed(ctx, art.Title+"\n"+art.Summary+"\n"+string(data)); err == nil {
				if h.store.UpsertEmbedding(ctx, "wiki", art.ID, h.embedder.Name(), vec) == nil {
					count++
				}
			}
		}
	}
	_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_reindex_embeddings", "db", "embeddings", "ok", map[string]int{"indexed": count})
	http.Redirect(w, r, fmt.Sprintf("/ui/maintenance?msg=Reindexed+%d+items", count), http.StatusSeeOther)
}

func (h *Handler) handleExportDB(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdminUI(w, r)
	if !ok {
		return
	}
	tmpFile := filepath.Join(os.TempDir(), "skill-wiki-backup-"+uuid.NewString()+".db")
	defer func() { _ = os.Remove(tmpFile) }()

	if err := h.store.BackupToFile(r.Context(), tmpFile); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	f, err := os.Open(tmpFile)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer func() { _ = f.Close() }()
	_ = h.store.RecordAudit(r.Context(), p.TokenID, string(p.Role), "ui_export_db", "db", "sqlite", "ok", nil)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="skill-wiki.db"`)
	_, _ = io.Copy(w, f)
}

func (h *Handler) handleExportRepo(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdminUI(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="skill-wiki-repo.tar.gz"`)
	if err := h.repo.ExportRepoTarGz(w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = h.store.RecordAudit(r.Context(), p.TokenID, string(p.Role), "ui_export_repo", "repo", "git", "ok", nil)
}

func (h *Handler) handleImportSkill(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p, ok := h.requireAdminUI(w, r)
	if !ok {
		return
	}
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		http.Redirect(w, r, "/ui/maintenance?err=invalid+upload+form", http.StatusSeeOther)
		return
	}

	project := strings.TrimSpace(r.FormValue("project"))
	name := strings.TrimSpace(r.FormValue("name"))
	category := strings.TrimSpace(r.FormValue("category"))
	if category == "" {
		category = "general"
	}
	version := strings.TrimSpace(r.FormValue("version"))
	if version == "" {
		version = "1.0.0"
	}
	if project == "" || name == "" {
		http.Redirect(w, r, "/ui/maintenance?err=project+and+name+are+required", http.StatusSeeOther)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		http.Redirect(w, r, "/ui/maintenance?err=file+is+required", http.StatusSeeOther)
		return
	}
	defer func() { _ = file.Close() }()

	rawBytes, err := io.ReadAll(io.LimitReader(file, 10<<20))
	if err != nil {
		http.Redirect(w, r, "/ui/maintenance?err=failed+to+read+upload", http.StatusSeeOther)
		return
	}

	var payloads []storage.FilePayload
	if strings.HasSuffix(strings.ToLower(header.Filename), ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(rawBytes), int64(len(rawBytes)))
		if err != nil {
			http.Redirect(w, r, "/ui/maintenance?err=invalid+zip+archive", http.StatusSeeOther)
			return
		}
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() || zf.Mode()&os.ModeSymlink != 0 {
				continue
			}
			cleanRel, err := security.ValidateRelativePath(zf.Name)
			if err != nil {
				http.Redirect(w, r, "/ui/maintenance?err=invalid+path+in+zip", http.StatusSeeOther)
				return
			}
			rc, err := zf.Open()
			if err != nil {
				http.Redirect(w, r, "/ui/maintenance?err=zip+read+error", http.StatusSeeOther)
				return
			}
			data, err := io.ReadAll(io.LimitReader(rc, 2<<20))
			_ = rc.Close()
			if err != nil {
				http.Redirect(w, r, "/ui/maintenance?err=zip+entry+read+error", http.StatusSeeOther)
				return
			}
			if err := security.ScanSecrets(data, cleanRel); err != nil {
				http.Redirect(w, r, "/ui/maintenance?err=secret+detected+in+upload", http.StatusSeeOther)
				return
			}
			payloads = append(payloads, storage.FilePayload{
				RelPath:   cleanRel,
				Content:   data,
				SHA256:    storage.ComputeSHA256(data),
				SizeBytes: int64(len(data)),
				MimeType:  storage.DetectMimeType(cleanRel, data),
			})
		}
	} else {
		if err := security.ScanSecrets(rawBytes, "SKILL.md"); err != nil {
			http.Redirect(w, r, "/ui/maintenance?err=secret+detected+in+SKILL.md", http.StatusSeeOther)
			return
		}
		payloads = append(payloads, storage.FilePayload{
			RelPath:   "SKILL.md",
			Content:   rawBytes,
			SHA256:    storage.ComputeSHA256(rawBytes),
			SizeBytes: int64(len(rawBytes)),
			MimeType:  "text/markdown",
		})
	}

	var skillMD string
	hasSkillMD := false
	sort.Slice(payloads, func(i, j int) bool { return payloads[i].RelPath < payloads[j].RelPath })
	bh := sha256.New()
	for _, pl := range payloads {
		if pl.RelPath == "SKILL.md" {
			hasSkillMD = true
			skillMD = string(pl.Content)
		}
		_, _ = fmt.Fprintf(bh, "%s:%s\n", pl.RelPath, pl.SHA256)
	}
	if !hasSkillMD {
		http.Redirect(w, r, "/ui/maintenance?err=SKILL.md+must+be+included", http.StatusSeeOther)
		return
	}
	bundleSHA := hex.EncodeToString(bh.Sum(nil))

	projectSlug := security.Slugify(project)
	skillSlug := security.Slugify(name)
	storageRelDir := storage.RawSkillRelDir(projectSlug, skillSlug, version)
	if err := h.repo.WriteRawSkill(r.Context(), storageRelDir, payloads, fmt.Sprintf("skill: ui import %s/%s v%s", projectSlug, skillSlug, version)); err != nil {
		redirectMaintenanceErr(w, r, err.Error())
		return
	}

	now := time.Now().UTC()
	skillID := uuid.NewString()
	versionID := uuid.NewString()
	var fileRecords []store.SkillFile
	for _, pl := range payloads {
		fileRecords = append(fileRecords, store.SkillFile{
			ID:             uuid.NewString(),
			SkillVersionID: versionID,
			RelPath:        pl.RelPath,
			SHA256:         pl.SHA256,
			SizeBytes:      pl.SizeBytes,
			MimeType:       pl.MimeType,
		})
	}
	err = h.store.RegisterSkill(r.Context(), store.RegisterSkillParams{
		Skill: store.Skill{
			ID:            skillID,
			Project:       project,
			Name:          name,
			Slug:          skillSlug,
			Category:      category,
			Description:   "Imported via Web UI",
			SourceAgent:   "web-ui",
			OriginType:    "raw",
			PublishStatus: "private",
			ActiveVersion: version,
			Revision:      1,
			CreatedAt:     now,
			UpdatedAt:     now,
		},
		Version: store.SkillVersion{
			ID:             versionID,
			SkillID:        skillID,
			Version:        version,
			SHA256:         bundleSHA,
			StoragePath:    storageRelDir,
			SkillMDContent: skillMD,
			Changelog:      "Imported via Web UI",
			CreatedBy:      p.Name,
			CreatedAt:      now,
		},
		Files: fileRecords,
	})
	if err != nil {
		_ = h.repo.RemoveRawSkillDir(storageRelDir)
		redirectMaintenanceErr(w, r, err.Error())
		return
	}
	_ = h.store.RecordAudit(r.Context(), p.TokenID, string(p.Role), "ui_import_skill", "skill", skillID, "ok", map[string]string{"project": project, "slug": skillSlug})
	http.Redirect(w, r, "/ui/skills/"+skillID, http.StatusSeeOther)
}

func (h *Handler) handleWikiMerge(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdminUI(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodPost {
		workspace := strings.TrimSpace(r.FormValue("workspace"))
		if workspace == "" {
			workspace = store.DefaultWorkspace
		}
		targetSlug := security.Slugify(r.FormValue("target_slug"))
		sourceSlug := security.Slugify(r.FormValue("source_slug"))
		mergedTitle := strings.TrimSpace(r.FormValue("title"))
		mergedSummary := strings.TrimSpace(r.FormValue("summary"))
		mergedContent := strings.TrimSpace(r.FormValue("content"))
		if targetSlug == "" || sourceSlug == "" || mergedTitle == "" || mergedContent == "" {
			http.Error(w, "target_slug, source_slug, title, and content are required", http.StatusBadRequest)
			return
		}
		art, refs, err := h.store.MergeWikiArticles(ctx, workspace, targetSlug, sourceSlug, mergedTitle, mergedSummary, mergedContent)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		rawPaths := make(map[string]string, len(refs))
		for _, ref := range refs {
			if ver, _, vErr := h.store.GetSkillVersion(ctx, ref.SkillID, ref.SkillVersion); vErr == nil {
				rawPaths[ref.SkillID+":"+ref.SkillVersion] = ver.StoragePath
			}
		}
		files := map[string][]byte{
			art.StoragePath: wiki.RenderArticleMarkdown(*art, mergedContent, refs, rawPaths),
		}
		if all, aErr := h.store.ListAllWikiArticles(ctx); aErr == nil {
			files["index.md"] = wiki.RenderIndexMD(all)
		}
		existingCL, _ := h.repo.ReadRepoFile("changelog.md")
		msg := fmt.Sprintf("wiki: merge %s into %s", sourceSlug, targetSlug)
		files["changelog.md"] = wiki.AppendChangelog(existingCL, msg)
		if _, err := h.repo.WriteAndCommitFiles(ctx, files, msg); err != nil {
			_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_wiki_merge", "wiki", art.ID, "error", map[string]string{"error": err.Error()})
			http.Error(w, "write merged wiki files: "+err.Error(), http.StatusInternalServerError)
			return
		}

		_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_wiki_merge", "wiki", art.ID, "ok", map[string]string{"target": targetSlug, "source": sourceSlug})
		http.Redirect(w, r, wikiPageURL(art.Workspace, art.Slug), http.StatusSeeOther)
		return
	}

	articles, _ := h.store.ListAllWikiArticles(ctx)
	// Options are "<workspace>:<slug>": slugs are unique per workspace only.
	parse := func(v string) (string, string) {
		ws, slug, ok := strings.Cut(v, ":")
		if !ok {
			return store.DefaultWorkspace, security.Slugify(v)
		}
		return ws, security.Slugify(slug)
	}
	targetWS, targetSlug := parse(r.URL.Query().Get("target"))
	sourceWS, sourceSlug := parse(r.URL.Query().Get("source"))
	var targetArt, sourceArt *store.WikiArticle
	var targetContent, sourceContent string
	if targetSlug != "" {
		if a, _, _, err := h.store.GetWikiArticleBySlug(ctx, targetWS, targetSlug); err == nil {
			targetArt = a
			if b, rErr := h.repo.ReadRepoFile(a.StoragePath); rErr == nil {
				targetContent = string(b)
			}
		}
	}
	if sourceSlug != "" {
		if a, _, _, err := h.store.GetWikiArticleBySlug(ctx, sourceWS, sourceSlug); err == nil {
			sourceArt = a
			if b, rErr := h.repo.ReadRepoFile(a.StoragePath); rErr == nil {
				sourceContent = string(b)
			}
		}
	}
	var csrfToken string
	if c, err := r.Cookie(auth.CSRFCookieName); err == nil {
		csrfToken = c.Value
	}
	h.render(w, "wiki_merge", map[string]any{
		"Title":         "Wiki Merge",
		"Articles":      articles,
		"Target":        targetArt,
		"Source":        sourceArt,
		"TargetContent": targetContent,
		"SourceContent": sourceContent,
		"CSRFToken":     csrfToken,
	})
}

func redirectMaintenanceErr(w http.ResponseWriter, r *http.Request, errMsg string) {
	http.Redirect(w, r, "/ui/maintenance?err="+url.QueryEscape(errMsg), http.StatusSeeOther)
}

var _ = context.Background

const maintenanceHTML = `{{define "maintenance"}}
<h1>Database Maintenance &amp; Import / Export</h1>
{{if .Message}}<p style="color:#16a34a;font-weight:600;">{{.Message}}</p>{{end}}
{{if .Error}}<p style="color:#dc2626;font-weight:600;">{{.Error}}</p>{{end}}

<h2>SQLite Maintenance</h2>
<div style="display:flex;gap:0.75rem;flex-wrap:wrap;">
  <form method="post" action="/ui/maintenance/integrity">
    <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
    <button type="submit">Run Integrity Check</button>
  </form>
  <form method="post" action="/ui/maintenance/optimize">
    <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
    <button type="submit">Optimize FTS5 &amp; VACUUM</button>
  </form>
  {{if .SemanticEnabled}}
  <form method="post" action="/ui/maintenance/reindex">
    <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
    <button type="submit">Reindex Embeddings</button>
  </form>
  {{end}}
</div>

<h2>Export (Backup)</h2>
<ul>
  <li><a href="/ui/maintenance/export/db">Download SQLite Online Backup (skill-wiki.db)</a></li>
  <li><a href="/ui/maintenance/export/repo">Download Git Repository Archive (skill-wiki-repo.tar.gz)</a></li>
</ul>

<h2>Import Skill (.zip or SKILL.md)</h2>
<form method="post" action="/ui/maintenance/import" enctype="multipart/form-data">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  <p><label>Project: <input type="text" name="project" required></label></p>
  <p><label>Skill Name: <input type="text" name="name" required></label></p>
  <p><label>Category: <input type="text" name="category" value="general"></label></p>
  <p><label>Version: <input type="text" name="version" value="1.0.0"></label></p>
  <p><label>File (.zip or SKILL.md): <input type="file" name="file" required></label></p>
  <button type="submit">Import Skill</button>
</form>

<h2>Wiki Manual Merge</h2>
<p><a href="/ui/wiki-merge">Open Wiki Merge Tool</a></p>
{{end}}`

const wikiMergeHTML = `{{define "wiki_merge"}}
<h1>Merge Wiki Articles</h1>
<form method="get" action="/ui/wiki-merge">
  <label>Target (keep):
    <select name="target">
      {{range .Articles}}<option value="{{.Workspace}}:{{.Slug}}" {{if and $.Target (eq $.Target.ID .ID)}}selected{{end}}>{{.Workspace}} / {{.Slug}} ({{.Title}})</option>{{end}}
    </select>
  </label>
  <label>Source (archive after merge):
    <select name="source">
      {{range .Articles}}<option value="{{.Workspace}}:{{.Slug}}" {{if and $.Source (eq $.Source.ID .ID)}}selected{{end}}>{{.Workspace}} / {{.Slug}} ({{.Title}})</option>{{end}}
    </select>
  </label>
  <button type="submit">Load Articles</button>
</form>

{{if and .Target .Source}}
<div style="display:grid;grid-template-columns:1fr 1fr;gap:1rem;margin-top:1rem;">
  <div><h3>Target: {{.Target.Title}}</h3><pre>{{.TargetContent}}</pre></div>
  <div><h3>Source: {{.Source.Title}}</h3><pre>{{.SourceContent}}</pre></div>
</div>
<form method="post" action="/ui/wiki-merge" style="margin-top:1rem;">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  <input type="hidden" name="workspace" value="{{.Target.Workspace}}">
  <input type="hidden" name="target_slug" value="{{.Target.Slug}}">
  <input type="hidden" name="source_slug" value="{{.Source.Slug}}">
  <p><label>Merged Title: <input type="text" name="title" value="{{.Target.Title}}" style="width:28rem;" required></label></p>
  <p><label>Merged Summary: <input type="text" name="summary" value="{{.Target.Summary}}" style="width:28rem;"></label></p>
  <p><label>Merged Markdown Body:<br><textarea name="content" rows="12" style="width:100%;" required>{{.TargetContent}}</textarea></label></p>
  <button type="submit">Merge &amp; Archive Source</button>
</form>
{{end}}
{{end}}`
