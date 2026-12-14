// Package web implements a minimal-dependency Web management UI using Go html/template and HTMX.
package web

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/access"
	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/search"
	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
	"github.com/babashunsuke/skill-wiki-mcp/internal/skillmd"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// Handler serves the Web management UI under /ui.
type Handler struct {
	store     *store.Store
	repo      *storage.Repo
	sessions  *auth.SessionManager
	embedder  search.EmbeddingProvider
	startedAt time.Time
	tmpl      *template.Template
}

// NewHandler constructs the Web UI handler with parsed HTML templates.
func NewHandler(st *store.Store, repo *storage.Repo, sessions *auth.SessionManager, embedder search.EmbeddingProvider, startedAt time.Time) *Handler {
	funcs := template.FuncMap{
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"list":     func(v ...string) []string { return v },
		"contains": func(list []string, v string) bool { return slices.Contains(list, v) },
		"wikiURL":  wikiPageURL,
	}
	tmpl := template.Must(template.New("layout").Funcs(funcs).Parse(baseLayoutHTML))
	template.Must(tmpl.New("login").Parse(loginHTML))
	template.Must(tmpl.New("dashboard").Parse(dashboardHTML))
	template.Must(tmpl.New("skills").Parse(skillsHTML))
	template.Must(tmpl.New("skill_detail").Parse(skillDetailHTML))
	template.Must(tmpl.New("wiki_list").Parse(wikiListHTML))
	template.Must(tmpl.New("wiki_detail").Parse(wikiDetailHTML))
	template.Must(tmpl.New("conflicts").Parse(conflictsHTML))
	template.Must(tmpl.New("audit").Parse(auditHTML))
	template.Must(tmpl.New("maintenance").Parse(maintenanceHTML))
	template.Must(tmpl.New("wiki_merge").Parse(wikiMergeHTML))
	template.Must(tmpl.New("domains").Parse(domainsHTML))
	template.Must(tmpl.New("policies").Parse(policiesHTML))
	template.Must(tmpl.New("experiences").Parse(experiencesHTML))
	template.Must(tmpl.New("ingests").Parse(ingestsHTML))
	template.Must(tmpl.New("ontology").Parse(ontologyHTML))
	template.Must(tmpl.New("graph").Parse(graphHTML))
	template.Must(tmpl.New("graph_entity").Parse(graphEntityHTML))
	template.Must(tmpl.New("graph_fact").Parse(graphFactHTML))
	template.Must(tmpl.New("graph_review").Parse(graphReviewHTML))

	return &Handler{
		store:     st,
		repo:      repo,
		sessions:  sessions,
		embedder:  embedder,
		startedAt: startedAt,
		tmpl:      tmpl,
	}
}

// RegisterRoutes mounts all Web UI routes onto mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	wrap := h.sessions.UIMiddleware
	mux.HandleFunc("/ui/login", h.handleLogin)
	mux.HandleFunc("/ui/logout", h.handleLogout)
	mux.Handle("/ui", wrap(http.HandlerFunc(h.handleDashboard)))
	mux.Handle("/ui/skills", wrap(http.HandlerFunc(h.handleSkills)))
	mux.Handle("/ui/skills/", wrap(http.HandlerFunc(h.handleSkillDetailOrAction)))
	mux.Handle("/ui/wiki", wrap(http.HandlerFunc(h.handleWikiList)))
	mux.Handle("/ui/wiki/", wrap(http.HandlerFunc(h.handleWikiDetail)))
	mux.Handle("/ui/conflicts", wrap(http.HandlerFunc(h.handleConflicts)))
	mux.Handle("/ui/conflicts/", wrap(http.HandlerFunc(h.handleConflictAction)))
	mux.Handle("/ui/audit", wrap(http.HandlerFunc(h.handleAudit)))
	h.registerMaintenanceRoutes(mux, wrap)
	h.registerKnowledgeRoutes(mux, wrap)
	h.registerGraphRoutes(mux, wrap)
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		h.render(w, "login", map[string]any{"Title": "Login", "Error": ""})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := strings.TrimSpace(r.FormValue("token"))
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	sessCookie, csrfCookie, ok := h.sessions.CreateSessionCookies(token, secure)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		h.render(w, "login", map[string]any{"Title": "Login", "Error": "Invalid Bearer token"})
		return
	}
	http.SetCookie(w, sessCookie)
	http.SetCookie(w, csrfCookie)
	http.Redirect(w, r, "/ui", http.StatusSeeOther)
}

func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookieName, Value: "", Path: "/ui", MaxAge: -1, HttpOnly: true})
	http.SetCookie(w, &http.Cookie{Name: auth.CSRFCookieName, Value: "", Path: "/ui", MaxAge: -1})
	http.Redirect(w, r, "/ui/login", http.StatusSeeOther)
}

func (h *Handler) handleDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	counts, _ := h.store.GetServerCounts(ctx, acl)
	projects, _ := h.store.ListProjects(ctx, acl)
	categories, _ := h.store.ListCategories(ctx, acl)
	drafts, _ := h.store.ListSkills(ctx, store.ListSkillsFilter{
		PublishStatus: "draft",
		ACL:           acl,
		Limit:         20,
	})
	pending, _ := h.store.ListSkills(ctx, store.SkillFilter{
		Types: []string{store.TypePolicy, store.TypePrerequisite},
		ACL:   acl,
		Limit: 200,
	})
	var awaiting []store.Skill
	for _, sk := range pending {
		if sk.ApprovalStatus == "pending" {
			awaiting = append(awaiting, sk)
		}
	}
	workspaces, _ := h.store.ListWorkspaces(ctx, acl)

	h.render(w, "dashboard", map[string]any{
		"Title":      "Dashboard",
		"Counts":     counts,
		"Uptime":     time.Since(h.startedAt).Round(time.Second).String(),
		"GitCommit":  h.repo.LatestCommit(ctx),
		"Projects":   projects,
		"Categories": categories,
		"Drafts":     drafts,
		"Awaiting":   awaiting,
		"Workspaces": workspaces,
	})
}

func (h *Handler) handleSkills(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	project := strings.TrimSpace(r.URL.Query().Get("project"))
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	workspace := strings.TrimSpace(r.URL.Query().Get("workspace"))
	skillType := strings.TrimSpace(r.URL.Query().Get("type"))
	selectedDomains := r.URL.Query()["domain"]
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	if mode == "" {
		mode = "hybrid"
	}
	var types []string
	if skillType != "" {
		types = []string{skillType}
	}
	domains, _ := h.store.ExpandDomains(ctx, selectedDomains)
	if len(selectedDomains) > 0 && len(domains) == 0 {
		domains = []string{"\x00none"}
	}
	base := store.SkillFilter{Workspace: workspace, Project: project, Category: category, Types: types, Domains: domains, ACL: acl}

	var skills []store.Skill
	if q != "" {
		seen := make(map[string]struct{})
		if mode != "semantic" || h.embedder == nil {
			f := base
			f.Limit = 50
			hits, err := h.store.SearchSkills(ctx, store.SearchSkillsFilter{Query: q, SkillFilter: f})
			if err == nil {
				for _, hit := range hits {
					skills = append(skills, hit.Skill)
					seen[hit.Skill.ID] = struct{}{}
				}
			}
		}
		if (mode == "hybrid" || mode == "semantic") && h.embedder != nil {
			if qVec, err := h.embedder.Embed(ctx, q); err == nil {
				if semHits, err := h.store.SearchSemantic(ctx, "skill", h.embedder.Name(), qVec, 20); err == nil {
					for _, sh := range semHits {
						if _, ok := seen[sh.ID]; ok {
							continue
						}
						sk, err := h.store.GetSkillByID(ctx, sh.ID)
						if err != nil || !acl.Allows(sk.Workspace, sk.Project) {
							continue
						}
						if project != "" && sk.Project != project {
							continue
						}
						if category != "" && sk.Category != category {
							continue
						}
						if (workspace != "" && sk.Workspace != workspace) || (skillType != "" && sk.SkillType != skillType) {
							continue
						}
						if len(domains) > 0 {
							dm, _ := h.store.SkillDomainsMap(ctx, []string{sk.ID})
							if !slices.ContainsFunc(dm[sk.ID], func(d string) bool { return slices.Contains(domains, d) }) {
								continue
							}
						}
						skills = append(skills, *sk)
						seen[sk.ID] = struct{}{}
					}
				}
			}
		}
	} else {
		f := base
		f.Limit = 200
		skills, _ = h.store.ListSkills(ctx, f)
	}

	projects, _ := h.store.ListProjects(ctx, acl)
	categories, _ := h.store.ListCategories(ctx, acl)
	workspaces, _ := h.store.ListWorkspaces(ctx, acl)
	allDomains, _ := h.store.ListDomains(ctx, acl)
	ids := make([]string, 0, len(skills))
	for _, sk := range skills {
		ids = append(ids, sk.ID)
	}
	skillDomains, _ := h.store.SkillDomainsMap(ctx, ids)

	h.render(w, "skills", map[string]any{
		"Title":           "Skills",
		"Skills":          skills,
		"Query":           q,
		"Project":         project,
		"Category":        category,
		"Mode":            mode,
		"SemanticEnabled": h.embedder != nil,
		"Projects":        projects,
		"Categories":      categories,
		"Workspace":       workspace,
		"Workspaces":      workspaces,
		"Type":            skillType,
		"Types":           store.SkillTypes,
		"DomainTree":      domainTree(allDomains),
		"SelectedDomains": selectedDomains,
		"SkillDomains":    skillDomains,
	})
}

func (h *Handler) handleSkillDetailOrAction(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/ui/skills/")
	if strings.HasSuffix(trimmed, "/publish") && r.Method == http.MethodPost {
		skillID := strings.TrimSuffix(trimmed, "/publish")
		h.handlePublishToggle(w, r, skillID)
		return
	}
	if strings.HasSuffix(trimmed, "/review") && r.Method == http.MethodPost {
		h.handleSkillReview(w, r, strings.TrimSuffix(trimmed, "/review"))
		return
	}

	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	sk, err := h.store.GetSkillByID(ctx, trimmed)
	if err != nil {
		http.Error(w, "skill not found", http.StatusNotFound)
		return
	}
	if !access.Allowed(ctx, h.store, p, auth.CapRead, sk.Workspace, sk.Project) {
		http.Error(w, "skill not found", http.StatusNotFound)
		return
	}
	ver, files, err := h.store.GetSkillVersion(ctx, sk.ID, "")
	if err != nil {
		http.Error(w, "version not found", http.StatusNotFound)
		return
	}
	history, _ := h.store.ListSkillHistory(ctx, sk.ID)
	relatedWiki, _ := h.store.GetRelatedWikiForSkill(ctx, sk.ID)

	var csrfToken string
	if c, err := r.Cookie(auth.CSRFCookieName); err == nil {
		csrfToken = c.Value
	}

	var visibleWiki []store.RelatedWikiRef
	for _, rw := range relatedWiki {
		if a, _, _, err := h.store.GetWikiArticleByID(ctx, rw.WikiID); err == nil && access.Allowed(ctx, h.store, p, auth.CapRead, a.Workspace, "") {
			rw.Workspace = a.Workspace
			visibleWiki = append(visibleWiki, rw)
		}
	}
	data := map[string]any{
		"Title":       sk.Name,
		"Skill":       sk,
		"Version":     ver,
		"Files":       files,
		"History":     history,
		"RelatedWiki": visibleWiki,
		"IsAdmin":     access.Allowed(ctx, h.store, p, auth.CapPublish, sk.Workspace, sk.Project),
		"CSRFToken":   csrfToken,
	}
	for k, v := range h.skillDetailExtras(r, p, sk) {
		data[k] = v
	}
	h.render(w, "skill_detail", data)
}

func (h *Handler) handlePublishToggle(w http.ResponseWriter, r *http.Request, skillID string) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	targetStatus := r.FormValue("target_status")
	switch targetStatus {
	case "published", "private", "draft", "review", "archived":
	default:
		http.Error(w, "invalid target_status", http.StatusBadRequest)
		return
	}
	sk, err := h.store.GetSkillByID(ctx, skillID)
	if err != nil || !access.Allowed(ctx, h.store, p, auth.CapRead, sk.Workspace, sk.Project) {
		http.Error(w, "skill not found", http.StatusNotFound)
		return
	}
	if !access.Allowed(ctx, h.store, p, auth.CapPublish, sk.Workspace, sk.Project) {
		http.Error(w, "publisher role required", http.StatusForbidden)
		return
	}
	ver, _, err := h.store.GetSkillVersion(ctx, sk.ID, "")
	if err != nil {
		http.Error(w, "version not found", http.StatusNotFound)
		return
	}
	projectSlug := security.Slugify(sk.Project)
	if targetStatus == "published" {
		if err := skillmd.Check(ver.SkillMDContent, sk.Slug); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		if (sk.SkillType == store.TypePolicy || sk.SkillType == store.TypePrerequisite) && sk.ApprovalStatus != "approved" {
			http.Error(w, "a policy or prerequisite must be approved before it is published", http.StatusUnprocessableEntity)
			return
		}
		if _, err := h.repo.PublishSkill(ctx, ver.StoragePath, projectSlug, sk.Slug, ver.Version); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	} else if sk.PublishStatus == "published" {
		if err := h.repo.UnpublishSkill(ctx, projectSlug, sk.Slug, targetStatus); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if _, err := h.store.SetSkillPublishStatusVersion(ctx, sk.ID, targetStatus, ver.Version); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_skill_publish", "skill", sk.ID, "ok", map[string]string{"target_status": targetStatus})
	http.Redirect(w, r, "/ui/skills/"+sk.ID, http.StatusSeeOther)
}

func (h *Handler) handleWikiList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	if mode == "" {
		mode = "hybrid"
	}

	var results []store.WikiSearchResult
	seen := make(map[string]struct{})
	if q == "" || mode != "semantic" || h.embedder == nil {
		results, _ = h.store.SearchWiki(ctx, store.SearchWikiFilter{Query: q, ACL: acl, Limit: 100})
		for _, res := range results {
			seen[res.Article.ID] = struct{}{}
		}
	}
	if q != "" && (mode == "hybrid" || mode == "semantic") && h.embedder != nil {
		if qVec, err := h.embedder.Embed(ctx, q); err == nil {
			if semHits, err := h.store.SearchSemantic(ctx, "wiki", h.embedder.Name(), qVec, 20); err == nil {
				for _, sh := range semHits {
					if _, ok := seen[sh.ID]; ok {
						continue
					}
					art, refs, _, err := h.store.GetWikiArticleByID(ctx, sh.ID)
					if err != nil || !acl.AllowsWorkspace(art.Workspace) {
						continue
					}
					srcIDs := make([]string, 0, len(refs))
					for _, ref := range refs {
						srcIDs = append(srcIDs, ref.SkillID)
					}
					results = append(results, store.WikiSearchResult{Article: *art, SourceSkillIDs: srcIDs})
					seen[art.ID] = struct{}{}
				}
			}
		}
	}
	h.render(w, "wiki_list", map[string]any{
		"Title":           "Wiki",
		"Results":         results,
		"Query":           q,
		"Mode":            mode,
		"SemanticEnabled": h.embedder != nil,
	})
}

// wikiPageURL links to a wiki article page. Slugs are unique per workspace,
// so articles outside the default workspace carry ?workspace=.
func wikiPageURL(workspace, slug string) string {
	u := "/ui/wiki/" + url.PathEscape(slug)
	if workspace != "" && workspace != store.DefaultWorkspace {
		u += "?workspace=" + url.QueryEscape(workspace)
	}
	return u
}

func (h *Handler) handleWikiDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := strings.TrimPrefix(r.URL.Path, "/ui/wiki/")
	p, _ := auth.FromContext(ctx)
	ws := r.URL.Query().Get("workspace")
	if ws == "" {
		// Resolve among the workspaces the user can read.
		wss, err := h.store.WikiSlugWorkspaces(ctx, slug, access.ACL(ctx, h.store, p, auth.CapRead))
		if err != nil || len(wss) == 0 {
			http.Error(w, "wiki article not found", http.StatusNotFound)
			return
		}
		if len(wss) > 1 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusMultipleChoices)
			fmt.Fprintf(w, "<p>%s exists in several workspaces:</p><ul>", template.HTMLEscapeString(slug))
			for _, x := range wss {
				// Always explicit, even for the default workspace.
				link := "/ui/wiki/" + url.PathEscape(slug) + "?workspace=" + url.QueryEscape(x)
				fmt.Fprintf(w, `<li><a href="%s">%s</a></li>`, template.HTMLEscapeString(link), template.HTMLEscapeString(x))
			}
			fmt.Fprint(w, "</ul>")
			return
		}
		ws = wss[0]
	}
	art, refs, related, err := h.store.GetWikiArticleBySlug(ctx, ws, slug)
	if err != nil || !access.Allowed(ctx, h.store, p, auth.CapRead, art.Workspace, "") {
		http.Error(w, "wiki article not found", http.StatusNotFound)
		return
	}
	data, _ := h.repo.ReadRepoFile(art.StoragePath)
	revisions, _ := h.store.ListWikiRevisions(ctx, art.ID)
	var visibleRefs []store.WikiSourceRef
	for _, ref := range refs {
		if sk, err := h.store.GetSkillByID(ctx, ref.SkillID); err == nil && access.Allowed(ctx, h.store, p, auth.CapRead, sk.Workspace, sk.Project) {
			visibleRefs = append(visibleRefs, ref)
		}
	}
	h.render(w, "wiki_detail", map[string]any{
		"Title":        art.Title,
		"Article":      art,
		"Content":      string(data),
		"SourceRefs":   visibleRefs,
		"RelatedSlugs": related,
		"Revisions":    revisions,
	})
}

func (h *Handler) handleConflicts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	issues, _ := h.store.LintWiki(ctx, "all", acl)
	all, _ := h.store.ListOpenConflicts(ctx)
	var conflicts []store.WikiConflictView
	for _, c := range all {
		if art, _, _, err := h.store.GetWikiArticleByID(ctx, c.WikiID); err == nil && acl.AllowsWorkspace(art.Workspace) {
			conflicts = append(conflicts, c)
		}
	}
	var csrfToken string
	if c, err := r.Cookie(auth.CSRFCookieName); err == nil {
		csrfToken = c.Value
	}
	h.render(w, "conflicts", map[string]any{
		"Title":     "Conflicts & Lint",
		"Issues":    issues,
		"Conflicts": conflicts,
		"IsAdmin":   p != nil && p.Role.IsAdmin(),
		"CSRFToken": csrfToken,
	})
}

func (h *Handler) handleConflictAction(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/ui/conflicts/")
	if !strings.HasSuffix(trimmed, "/resolve") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	if p == nil || !p.Role.IsAdmin() {
		http.Error(w, "admin role required", http.StatusForbidden)
		return
	}
	conflictID := strings.TrimSuffix(trimmed, "/resolve")
	resolution := r.FormValue("resolution")
	if err := h.store.ResolveConflict(ctx, conflictID, resolution); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_conflict_resolve", "conflict", conflictID, "ok", map[string]string{"resolution": resolution})
	http.Redirect(w, r, "/ui/conflicts", http.StatusSeeOther)
}

func (h *Handler) handleAudit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	if p == nil || !p.Role.IsAdmin() {
		http.Error(w, "admin role required", http.StatusForbidden)
		return
	}
	logs, _ := h.store.ListAuditLogs(ctx, 100)
	h.render(w, "audit", map[string]any{
		"Title": "Audit Logs",
		"Logs":  logs,
	})
}

func (h *Handler) render(w http.ResponseWriter, page string, data map[string]any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	data["Page"] = page
	if err := h.tmpl.ExecuteTemplate(w, "layout", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// Keep context import used cleanly across handlers.
var _ = context.Background

const baseLayoutHTML = `{{define "layout"}}<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>{{.Title}} - skill-wiki-mcp</title>
  <script src="https://unpkg.com/htmx.org@2.0.4"></script>
  <style>
    body { font-family: system-ui, sans-serif; max-width: 1040px; margin: 2rem auto; padding: 0 1rem; color: #1f2937; }
    nav { display: flex; gap: 1rem; border-bottom: 1px solid #e5e7eb; padding-bottom: 0.75rem; margin-bottom: 1.5rem; }
    nav a { text-decoration: none; color: #2563eb; font-weight: 600; }
    table { width: 100%; border-collapse: collapse; margin-top: 1rem; }
    th, td { border: 1px solid #e5e7eb; padding: 0.5rem; text-align: left; }
    pre { background: #f3f4f6; padding: 1rem; overflow-x: auto; border-radius: 6px; }
    .badge { display: inline-block; padding: 0.15rem 0.5rem; border-radius: 4px; background: #e5e7eb; font-size: 0.85rem; }
  </style>
</head>
<body>
  <nav>
    <a href="/ui">Dashboard</a>
    <a href="/ui/skills">Skills</a>
    <a href="/ui/domains">Domains</a>
    <a href="/ui/ontology">Ontology</a>
    <a href="/ui/graph">Graph</a>
    <a href="/ui/policies">Policies</a>
    <a href="/ui/wiki">Wiki</a>
    <a href="/ui/ingests">Ingests</a>
    <a href="/ui/experiences">Experiences</a>
    <a href="/ui/conflicts">Conflicts &amp; Lint</a>
    <a href="/ui/audit">Audit</a>
    <a href="/ui/maintenance">Maintenance</a>
    <a href="/ui/logout" style="margin-left:auto;">Logout</a>
  </nav>
  {{if eq .Page "login"}}{{template "login" .}}
  {{else if eq .Page "dashboard"}}{{template "dashboard" .}}
  {{else if eq .Page "skills"}}{{template "skills" .}}
  {{else if eq .Page "skill_detail"}}{{template "skill_detail" .}}
  {{else if eq .Page "wiki_list"}}{{template "wiki_list" .}}
  {{else if eq .Page "wiki_detail"}}{{template "wiki_detail" .}}
  {{else if eq .Page "conflicts"}}{{template "conflicts" .}}
  {{else if eq .Page "audit"}}{{template "audit" .}}
  {{else if eq .Page "maintenance"}}{{template "maintenance" .}}
  {{else if eq .Page "wiki_merge"}}{{template "wiki_merge" .}}
  {{else if eq .Page "domains"}}{{template "domains" .}}
  {{else if eq .Page "policies"}}{{template "policies" .}}
  {{else if eq .Page "experiences"}}{{template "experiences" .}}
  {{else if eq .Page "ingests"}}{{template "ingests" .}}
  {{else if eq .Page "ontology"}}{{template "ontology" .}}
  {{else if eq .Page "graph"}}{{template "graph" .}}
  {{else if eq .Page "graph_entity"}}{{template "graph_entity" .}}
  {{else if eq .Page "graph_fact"}}{{template "graph_fact" .}}
  {{else if eq .Page "graph_review"}}{{template "graph_review" .}}
  {{end}}
</body>
</html>{{end}}`

const loginHTML = `{{define "login"}}
<h1>Login</h1>
{{if .Error}}<p style="color:#dc2626;">{{.Error}}</p>{{end}}
<form method="post" action="/ui/login">
  <label>Bearer Token: <input type="password" name="token" required style="width:24rem;"></label>
  <button type="submit">Sign In</button>
</form>
{{end}}`

const dashboardHTML = `{{define "dashboard"}}
<h1>skill-wiki-mcp Status</h1>
<ul>
  <li>Uptime: {{.Uptime}}</li>
  <li>Git HEAD: <code>{{.GitCommit}}</code></li>
  <li>Skills: {{.Counts.SkillCount}} (Versions: {{.Counts.SkillVersionCount}})</li>
  <li>Wiki Articles: {{.Counts.WikiArticleCount}}</li>
  <li>Active Ingests: {{.Counts.ActiveIngestCount}}</li>
  <li>Open Conflicts: {{.Counts.OpenConflictCount}}</li>
</ul>
<h2>Workspaces</h2>
<ul>{{range .Workspaces}}<li><a href="/ui/skills?workspace={{.Name}}">{{.Name}}</a>{{if .RequireTrustedAgent}} <span class="badge">trusted agents only</span>{{end}}</li>{{end}}</ul>
<h2>Projects</h2>
<ul>{{range .Projects}}<li><a href="/ui/skills?workspace={{.Workspace}}&project={{.Project}}">{{.Workspace}}/{{.Project}}</a> ({{.Count}})</li>{{end}}</ul>
<h2>Categories</h2>
<ul>{{range .Categories}}<li><a href="/ui/skills?category={{.Category}}">{{.Category}}</a> ({{.Count}})</li>{{end}}</ul>
{{if .Awaiting}}
<h2>Policies / Prerequisites Awaiting Approval</h2>
<ul>{{range .Awaiting}}<li><a href="/ui/skills/{{.ID}}">{{.Workspace}}/{{.Project}}/{{.Name}}</a> ({{.SkillType}})</li>{{end}}</ul>
{{end}}
{{if .Drafts}}
<h2>Drafts Pending Review</h2>
<ul>{{range .Drafts}}<li><a href="/ui/skills/{{.ID}}">{{.Project}}/{{.Name}}</a> ({{.PublishStatus}})</li>{{end}}</ul>
{{end}}
{{end}}`

const skillsHTML = `{{define "skills"}}
<h1>Skills</h1>
<form method="get" action="/ui/skills" hx-get="/ui/skills" hx-target="body">
  <input type="text" name="q" value="{{.Query}}" placeholder="Search skills (日本語 / English)...">
  <select name="workspace"><option value="">all workspaces</option>
  {{range .Workspaces}}<option value="{{.Name}}" {{if eq .Name $.Workspace}}selected{{end}}>{{.Name}}</option>{{end}}
  </select>
  <select name="type"><option value="">all types</option>
  {{range .Types}}<option value="{{.}}" {{if eq . $.Type}}selected{{end}}>{{.}}</option>{{end}}
  </select>
  <input type="text" name="project" value="{{.Project}}" placeholder="Project">
  <input type="text" name="category" value="{{.Category}}" placeholder="Category">
  {{if .SemanticEnabled}}
  <select name="mode">
    <option value="hybrid" {{if eq .Mode "hybrid"}}selected{{end}}>hybrid</option>
    <option value="keyword" {{if eq .Mode "keyword"}}selected{{end}}>keyword</option>
    <option value="semantic" {{if eq .Mode "semantic"}}selected{{end}}>semantic</option>
  </select>
  {{end}}
  <button type="submit">Filter / Search</button>
  {{if .DomainTree}}
  <details {{if .SelectedDomains}}open{{end}}><summary>Knowledge domains (multiple; sub-domains included)</summary>
  {{range .DomainTree}}<label style="display:block;">{{.Indent}}<input type="checkbox" name="domain" value="{{.ID}}" {{if contains $.SelectedDomains .ID}}checked{{end}}> {{.Name}} ({{.SkillCount}})</label>{{end}}
  </details>
  {{end}}
</form>
<table>
  <thead><tr><th>Workspace / Project</th><th>Name</th><th>Type</th><th>Domains</th><th>Status</th><th>Active Version</th></tr></thead>
  <tbody>
  {{range .Skills}}
    <tr>
      <td>{{.Workspace}} / {{.Project}}</td>
      <td><a href="/ui/skills/{{.ID}}">{{.Name}}</a></td>
      <td>{{.SkillType}}</td>
      <td>{{range index $.SkillDomains .ID}}<a href="/ui/skills?domain={{.}}"><span class="badge">{{.}}</span></a> {{end}}</td>
      <td><span class="badge">{{.PublishStatus}}</span></td>
      <td>v{{.ActiveVersion}}</td>
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}`

const skillDetailHTML = `{{define "skill_detail"}}
<h1>{{.Skill.Workspace}} / {{.Skill.Project}} / {{.Skill.Name}}</h1>
<p><a href="/ui/graph/entity?id={{.Skill.Workspace}}:skill/{{.Skill.ID}}">Knowledge graph</a></p>
<p>{{.Skill.Description}}</p>
<ul>
  <li>Skill ID: <code>{{.Skill.ID}}</code></li>
  <li>Type: <span class="badge">{{.Skill.SkillType}}</span>{{if .Skill.Required}} <span class="badge">required</span>{{end}} Priority: {{.Skill.Priority}}</li>
  <li>Domains: {{range .Domains}}<a href="/ui/skills?domain={{.}}"><span class="badge">{{.}}</span></a> {{end}}</li>
  {{if .Governed}}<li>Approval: <span class="badge">{{.Skill.ApprovalStatus}}</span>{{if .Skill.ApprovedBy}} by {{.Skill.ApprovedBy}}{{end}}</li>
  <li>Applies to: {{with .Skill.AppliesTo}}{{range .Projects}}project:{{.}} {{end}}{{range .Domains}}domain:{{.}} {{end}}{{range .Keywords}}keyword:{{.}} {{end}}{{range .Agents}}agent:{{.}} {{end}}{{end}}</li>{{end}}
  {{if .Skill.PublishedVersion}}<li>Published version (served to standard clients): v{{.Skill.PublishedVersion}}</li>{{end}}
  <li>Origin: {{.Skill.OriginType}} (Agent: {{.Skill.SourceAgent}}, Path: {{.Skill.SourcePath}})</li>
  <li>Status: <span class="badge">{{.Skill.PublishStatus}}</span> | Active Version: v{{.Version.Version}} (rev {{.Skill.Revision}})</li>
</ul>
{{if .IsAdmin}}
<form method="post" action="/ui/skills/{{.Skill.ID}}/publish">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  <select name="target_status">
    <option value="published">published</option>
    <option value="review">review</option>
    <option value="draft">draft</option>
    <option value="private">private</option>
    <option value="archived">archived</option>
  </select>
  <button type="submit">Update Publish Status</button>
</form>
{{end}}
{{if and .Governed .CanReview}}
<form method="post" action="/ui/skills/{{.Skill.ID}}/review">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  <select name="decision"><option value="approved">approve</option><option value="rejected">reject</option><option value="pending">back to pending</option></select>
  <button type="submit">Review v{{.Skill.ActiveVersion}}</button>
</form>
{{end}}
<h2>SKILL.md</h2>
<pre>{{.Version.SkillMDContent}}</pre>
<h2>Files</h2>
<ul>{{range .Files}}<li><code>{{.RelPath}}</code> ({{.SizeBytes}} bytes, {{.MimeType}})</li>{{end}}</ul>
{{if .Bindings}}<h2>MCP Tool Bindings</h2>
<ul>{{range .Bindings}}<li><code>{{.Server}}/{{.Tool}}</code> operation: {{.Operation}}</li>{{end}}</ul>{{end}}
{{if .Relations}}<h2>Relations</h2>
<ul>{{range .Relations}}<li>{{if .Incoming}}&larr; {{end}}{{.Relation}}: <a href="/ui/skills/{{.Skill.ID}}">{{.Skill.Name}}</a></li>{{end}}</ul>{{end}}
{{if .Deps}}<h2>Dependencies</h2>
<ul>{{range .Deps}}<li>depth {{.Depth}}: <a href="/ui/skills/{{.Skill.ID}}">{{.Skill.Name}}</a> v{{.Skill.ActiveVersion}}</li>{{end}}</ul>{{end}}
{{if .Cycles}}<p style="color:#dc2626;">Circular dependency detected.</p>{{end}}
<h2>Related Wiki Articles</h2>
<ul>{{range .RelatedWiki}}<li><a href="{{wikiURL .Workspace .Slug}}">{{.Title}}</a></li>{{end}}</ul>
<h2>Version History</h2>
<table>
  <thead><tr><th>Version</th><th>Active</th><th>SHA-256</th><th>Changelog</th><th>Created At</th></tr></thead>
  <tbody>
  {{range .History}}
    <tr><td>v{{.Version}}</td><td>{{.IsActive}}</td><td><code>{{.SHA256}}</code></td><td>{{.Changelog}}</td><td>{{.CreatedAt}}</td></tr>
  {{end}}
  </tbody>
</table>
{{end}}`

const wikiListHTML = `{{define "wiki_list"}}
<h1>Wiki Articles</h1>
<form method="get" action="/ui/wiki">
  <input type="text" name="q" value="{{.Query}}" placeholder="Search Wiki...">
  {{if .SemanticEnabled}}
  <select name="mode">
    <option value="hybrid" {{if eq .Mode "hybrid"}}selected{{end}}>hybrid</option>
    <option value="keyword" {{if eq .Mode "keyword"}}selected{{end}}>keyword</option>
    <option value="semantic" {{if eq .Mode "semantic"}}selected{{end}}>semantic</option>
  </select>
  {{end}}
  <button type="submit">Search</button>
</form>
<table>
  <thead><tr><th>Category</th><th>Title</th><th>Status</th><th>Rev</th></tr></thead>
  <tbody>
  {{range .Results}}
    <tr>
      <td>{{.Article.Category}}</td>
      <td><a href="{{wikiURL .Article.Workspace .Article.Slug}}">{{.Article.Title}}</a></td>
      <td><span class="badge">{{.Article.Status}}</span></td>
      <td>{{.Article.Revision}}</td>
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}`

const wikiDetailHTML = `{{define "wiki_detail"}}
<h1>{{.Article.Title}}</h1>
<p><a href="/ui/graph/entity?id={{.Article.Workspace}}:wiki/{{.Article.Slug}}">Knowledge graph</a></p>
<p>Workspace: {{.Article.Workspace}} | Category: {{.Article.Category}} | Domains: {{range .Article.Domains}}<span class="badge">{{.}}</span> {{end}}| Status: <span class="badge">{{.Article.Status}}</span> | Revision: {{.Article.Revision}}</p>
<h2>Content</h2>
<pre>{{.Content}}</pre>
<h2>Source Skills</h2>
<ul>{{range .SourceRefs}}<li><a href="/ui/skills/{{.SkillID}}">{{.SkillID}}</a> (v{{.SkillVersion}})</li>{{end}}</ul>
<h2>Related Wiki Articles</h2>
<ul>{{range .RelatedSlugs}}<li><a href="{{wikiURL $.Article.Workspace .}}">{{.}}</a></li>{{end}}</ul>
<h2>Revision History</h2>
<table>
  <thead><tr><th>Rev</th><th>Time</th><th>Author</th><th>Note</th><th>SHA-256</th></tr></thead>
  <tbody>{{range .Revisions}}<tr><td>{{.Revision}}</td><td>{{.CreatedAt.Format "2006-01-02 15:04"}}</td><td>{{.Author}}</td><td>{{.Note}}</td><td><code>{{.ContentSHA256}}</code></td></tr>{{end}}</tbody>
</table>
{{end}}`

const conflictsHTML = `{{define "conflicts"}}
<h1>Open Conflicts</h1>
<table>
  <thead><tr><th>Wiki</th><th>Description</th><th>Skills</th><th>Created</th><th>Action</th></tr></thead>
  <tbody>
  {{range .Conflicts}}
    <tr>
      <td><a href="{{wikiURL .Workspace .WikiSlug}}">{{.WikiTitle}}</a></td>
      <td>{{.Description}}</td>
      <td>{{range .ConflictingSkillIDs}}<code>{{.}}</code> {{end}}</td>
      <td>{{.CreatedAt}}</td>
      <td>
        {{if $.IsAdmin}}
        <form method="post" action="/ui/conflicts/{{.ID}}/resolve" style="display:inline;">
          <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}">
          <input type="hidden" name="resolution" value="resolved">
          <button type="submit">Resolve</button>
        </form>
        {{end}}
      </td>
    </tr>
  {{end}}
  </tbody>
</table>
<h1>Lint Issues</h1>
<table>
  <thead><tr><th>Type</th><th>Severity</th><th>Wiki Slug</th><th>Description</th><th>Suggestion</th></tr></thead>
  <tbody>
  {{range .Issues}}
    <tr>
      <td>{{.Type}}</td>
      <td><span class="badge">{{.Severity}}</span></td>
      <td>{{if .WikiSlug}}<a href="{{wikiURL .Workspace .WikiSlug}}">{{.WikiSlug}}</a>{{end}}</td>
      <td>{{.Description}}</td>
      <td>{{.Suggestion}}</td>
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}`

const auditHTML = `{{define "audit"}}
<h1>Audit Logs</h1>
<table>
  <thead><tr><th>Time</th><th>Token</th><th>Role</th><th>Action</th><th>Target</th><th>Status</th><th>Detail</th></tr></thead>
  <tbody>
  {{range .Logs}}
    <tr>
      <td>{{.Timestamp}}</td>
      <td><code>{{.TokenID}}</code></td>
      <td>{{.Role}}</td>
      <td>{{.Action}}</td>
      <td>{{.TargetType}} <code>{{.TargetID}}</code></td>
      <td><span class="badge">{{.Status}}</span></td>
      <td><code>{{.DetailJSON}}</code></td>
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}`
