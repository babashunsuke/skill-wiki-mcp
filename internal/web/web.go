// Package web implements a minimal-dependency Web management UI using Go html/template and HTMX.
package web

import (
	"context"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/syun/skill-wiki-mcp/internal/auth"
	"github.com/syun/skill-wiki-mcp/internal/security"
	"github.com/syun/skill-wiki-mcp/internal/storage"
	"github.com/syun/skill-wiki-mcp/internal/store"
)

// Handler serves the Web management UI under /ui.
type Handler struct {
	store     *store.Store
	repo      *storage.Repo
	sessions  *auth.SessionManager
	startedAt time.Time
	tmpl      *template.Template
}

// NewHandler constructs the Web UI handler with parsed HTML templates.
func NewHandler(st *store.Store, repo *storage.Repo, sessions *auth.SessionManager, startedAt time.Time) *Handler {
	tmpl := template.Must(template.New("layout").Parse(baseLayoutHTML))
	template.Must(tmpl.New("login").Parse(loginHTML))
	template.Must(tmpl.New("dashboard").Parse(dashboardHTML))
	template.Must(tmpl.New("skills").Parse(skillsHTML))
	template.Must(tmpl.New("skill_detail").Parse(skillDetailHTML))
	template.Must(tmpl.New("wiki_list").Parse(wikiListHTML))
	template.Must(tmpl.New("wiki_detail").Parse(wikiDetailHTML))
	template.Must(tmpl.New("conflicts").Parse(conflictsHTML))

	return &Handler{
		store:     st,
		repo:      repo,
		sessions:  sessions,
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
	var allowed []string
	if p != nil {
		allowed = p.Projects
	}
	counts, _ := h.store.GetServerCounts(ctx)
	projects, _ := h.store.ListProjects(ctx, allowed)
	categories, _ := h.store.ListCategories(ctx, allowed)
	drafts, _ := h.store.ListSkills(ctx, store.ListSkillsFilter{
		PublishStatus:   "draft",
		AllowedProjects: allowed,
		Limit:           20,
	})

	h.render(w, "dashboard", map[string]any{
		"Title":      "Dashboard",
		"Counts":     counts,
		"Uptime":     time.Since(h.startedAt).Round(time.Second).String(),
		"GitCommit":  h.repo.LatestCommit(ctx),
		"Projects":   projects,
		"Categories": categories,
		"Drafts":     drafts,
	})
}

func (h *Handler) handleSkills(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	var allowed []string
	if p != nil {
		allowed = p.Projects
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	project := strings.TrimSpace(r.URL.Query().Get("project"))
	category := strings.TrimSpace(r.URL.Query().Get("category"))

	var skills []store.Skill
	if q != "" {
		hits, err := h.store.SearchSkills(ctx, store.SearchSkillsFilter{
			Query:           q,
			Project:         project,
			Category:        category,
			AllowedProjects: allowed,
			Limit:           50,
		})
		if err == nil {
			for _, hit := range hits {
				skills = append(skills, hit.Skill)
			}
		}
	} else {
		skills, _ = h.store.ListSkills(ctx, store.ListSkillsFilter{
			Project:         project,
			Category:        category,
			AllowedProjects: allowed,
			Limit:           100,
		})
	}

	projects, _ := h.store.ListProjects(ctx, allowed)
	categories, _ := h.store.ListCategories(ctx, allowed)

	h.render(w, "skills", map[string]any{
		"Title":      "Skills",
		"Skills":     skills,
		"Query":      q,
		"Project":    project,
		"Category":   category,
		"Projects":   projects,
		"Categories": categories,
	})
}

func (h *Handler) handleSkillDetailOrAction(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/ui/skills/")
	if strings.HasSuffix(trimmed, "/publish") && r.Method == http.MethodPost {
		skillID := strings.TrimSuffix(trimmed, "/publish")
		h.handlePublishToggle(w, r, skillID)
		return
	}

	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	sk, err := h.store.GetSkillByID(ctx, trimmed)
	if err != nil {
		http.Error(w, "skill not found", http.StatusNotFound)
		return
	}
	if p != nil && !p.CanAccessProject(sk.Project) {
		http.Error(w, "forbidden", http.StatusForbidden)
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

	h.render(w, "skill_detail", map[string]any{
		"Title":       sk.Name,
		"Skill":       sk,
		"Version":     ver,
		"Files":       files,
		"History":     history,
		"RelatedWiki": relatedWiki,
		"IsAdmin":     p != nil && p.Role.IsAdmin(),
		"CSRFToken":   csrfToken,
	})
}

func (h *Handler) handlePublishToggle(w http.ResponseWriter, r *http.Request, skillID string) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	if p == nil || !p.Role.IsAdmin() {
		http.Error(w, "admin role required", http.StatusForbidden)
		return
	}
	targetStatus := r.FormValue("target_status")
	switch targetStatus {
	case "published", "private", "draft", "review", "archived":
	default:
		http.Error(w, "invalid target_status", http.StatusBadRequest)
		return
	}
	sk, err := h.store.GetSkillByID(ctx, skillID)
	if err != nil {
		http.Error(w, "skill not found", http.StatusNotFound)
		return
	}
	ver, _, err := h.store.GetSkillVersion(ctx, sk.ID, "")
	if err != nil {
		http.Error(w, "version not found", http.StatusNotFound)
		return
	}
	projectSlug := security.Slugify(sk.Project)
	if targetStatus == "published" {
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
	if _, err := h.store.SetSkillPublishStatus(ctx, sk.ID, targetStatus); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_skill_publish", "skill", sk.ID, "ok", map[string]string{"target_status": targetStatus})
	http.Redirect(w, r, "/ui/skills/"+sk.ID, http.StatusSeeOther)
}

func (h *Handler) handleWikiList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	results, _ := h.store.SearchWiki(ctx, store.SearchWikiFilter{Query: q, Limit: 100})
	h.render(w, "wiki_list", map[string]any{
		"Title":   "Wiki",
		"Results": results,
		"Query":   q,
	})
}

func (h *Handler) handleWikiDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := strings.TrimPrefix(r.URL.Path, "/ui/wiki/")
	art, refs, related, err := h.store.GetWikiArticleBySlug(ctx, slug)
	if err != nil {
		http.Error(w, "wiki article not found", http.StatusNotFound)
		return
	}
	data, _ := h.repo.ReadRepoFile(art.StoragePath)
	h.render(w, "wiki_detail", map[string]any{
		"Title":        art.Title,
		"Article":      art,
		"Content":      string(data),
		"SourceRefs":   refs,
		"RelatedSlugs": related,
	})
}

func (h *Handler) handleConflicts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	issues, _ := h.store.LintWiki(ctx, "all")
	h.render(w, "conflicts", map[string]any{
		"Title":  "Conflicts & Lint",
		"Issues": issues,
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
    <a href="/ui/wiki">Wiki</a>
    <a href="/ui/conflicts">Conflicts &amp; Lint</a>
    <a href="/ui/logout" style="margin-left:auto;">Logout</a>
  </nav>
  {{if eq .Page "login"}}{{template "login" .}}
  {{else if eq .Page "dashboard"}}{{template "dashboard" .}}
  {{else if eq .Page "skills"}}{{template "skills" .}}
  {{else if eq .Page "skill_detail"}}{{template "skill_detail" .}}
  {{else if eq .Page "wiki_list"}}{{template "wiki_list" .}}
  {{else if eq .Page "wiki_detail"}}{{template "wiki_detail" .}}
  {{else if eq .Page "conflicts"}}{{template "conflicts" .}}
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
<h2>Projects</h2>
<ul>{{range .Projects}}<li><a href="/ui/skills?project={{.Project}}">{{.Project}}</a> ({{.Count}})</li>{{end}}</ul>
<h2>Categories</h2>
<ul>{{range .Categories}}<li><a href="/ui/skills?category={{.Category}}">{{.Category}}</a> ({{.Count}})</li>{{end}}</ul>
{{if .Drafts}}
<h2>Drafts Pending Review</h2>
<ul>{{range .Drafts}}<li><a href="/ui/skills/{{.ID}}">{{.Project}}/{{.Name}}</a> ({{.PublishStatus}})</li>{{end}}</ul>
{{end}}
{{end}}`

const skillsHTML = `{{define "skills"}}
<h1>Skills</h1>
<form method="get" action="/ui/skills" hx-get="/ui/skills" hx-target="body">
  <input type="text" name="q" value="{{.Query}}" placeholder="Search skills...">
  <input type="text" name="project" value="{{.Project}}" placeholder="Project">
  <input type="text" name="category" value="{{.Category}}" placeholder="Category">
  <button type="submit">Filter / Search</button>
</form>
<table>
  <thead><tr><th>Project</th><th>Name</th><th>Category</th><th>Status</th><th>Active Version</th></tr></thead>
  <tbody>
  {{range .Skills}}
    <tr>
      <td>{{.Project}}</td>
      <td><a href="/ui/skills/{{.ID}}">{{.Name}}</a></td>
      <td>{{.Category}}</td>
      <td><span class="badge">{{.PublishStatus}}</span></td>
      <td>v{{.ActiveVersion}}</td>
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}`

const skillDetailHTML = `{{define "skill_detail"}}
<h1>{{.Skill.Project}} / {{.Skill.Name}}</h1>
<p>{{.Skill.Description}}</p>
<ul>
  <li>Skill ID: <code>{{.Skill.ID}}</code></li>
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
<h2>SKILL.md</h2>
<pre>{{.Version.SkillMDContent}}</pre>
<h2>Related Wiki Articles</h2>
<ul>{{range .RelatedWiki}}<li><a href="/ui/wiki/{{.Slug}}">{{.Title}}</a></li>{{end}}</ul>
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
  <button type="submit">Search</button>
</form>
<table>
  <thead><tr><th>Category</th><th>Title</th><th>Status</th><th>Rev</th></tr></thead>
  <tbody>
  {{range .Results}}
    <tr>
      <td>{{.Article.Category}}</td>
      <td><a href="/ui/wiki/{{.Article.Slug}}">{{.Article.Title}}</a></td>
      <td><span class="badge">{{.Article.Status}}</span></td>
      <td>{{.Article.Revision}}</td>
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}`

const wikiDetailHTML = `{{define "wiki_detail"}}
<h1>{{.Article.Title}}</h1>
<p>Category: {{.Article.Category}} | Status: <span class="badge">{{.Article.Status}}</span> | Revision: {{.Article.Revision}}</p>
<h2>Content</h2>
<pre>{{.Content}}</pre>
<h2>Source Skills</h2>
<ul>{{range .SourceRefs}}<li><a href="/ui/skills/{{.SkillID}}">{{.SkillID}}</a> (v{{.SkillVersion}})</li>{{end}}</ul>
<h2>Related Wiki Articles</h2>
<ul>{{range .RelatedSlugs}}<li><a href="/ui/wiki/{{.}}">{{.}}</a></li>{{end}}</ul>
{{end}}`

const conflictsHTML = `{{define "conflicts"}}
<h1>Conflicts &amp; Lint Issues</h1>
<table>
  <thead><tr><th>Type</th><th>Severity</th><th>Wiki Slug</th><th>Description</th><th>Suggestion</th></tr></thead>
  <tbody>
  {{range .Issues}}
    <tr>
      <td>{{.Type}}</td>
      <td><span class="badge">{{.Severity}}</span></td>
      <td>{{if .WikiSlug}}<a href="/ui/wiki/{{.WikiSlug}}">{{.WikiSlug}}</a>{{end}}</td>
      <td>{{.Description}}</td>
      <td>{{.Suggestion}}</td>
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}`
