package web

// Web UI pages for the knowledge model: domains, policies and
// prerequisites, experiences, and ingest progress. Workspace and domain
// selection is carried in the URL query only, so it never changes the
// contexts that AI agents resolve.

import (
	"net/http"
	"sort"
	"strings"

	"github.com/babashunsuke/skill-wiki-mcp/internal/access"
	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

func (h *Handler) registerKnowledgeRoutes(mux *http.ServeMux, wrap func(http.Handler) http.Handler) {
	mux.Handle("/ui/domains", wrap(http.HandlerFunc(h.handleDomains)))
	mux.Handle("/ui/policies", wrap(http.HandlerFunc(h.handlePolicies)))
	mux.Handle("/ui/experiences", wrap(http.HandlerFunc(h.handleExperiences)))
	mux.Handle("/ui/experiences/", wrap(http.HandlerFunc(h.handleExperienceAction)))
	mux.Handle("/ui/ingests", wrap(http.HandlerFunc(h.handleIngests)))
}

func csrfToken(r *http.Request) string {
	if c, err := r.Cookie(auth.CSRFCookieName); err == nil {
		return c.Value
	}
	return ""
}

// domainNode is a domain with its depth for tree rendering.
type domainNode struct {
	store.Domain
	Depth  int
	Indent string
}

func domainTree(ds []store.Domain) []domainNode {
	children := map[string][]store.Domain{}
	known := map[string]bool{}
	for _, d := range ds {
		known[d.ID] = true
	}
	for _, d := range ds {
		parent := d.ParentID
		if !known[parent] {
			parent = ""
		}
		children[parent] = append(children[parent], d)
	}
	var out []domainNode
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		list := children[parent]
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		for _, d := range list {
			out = append(out, domainNode{Domain: d, Depth: depth, Indent: strings.Repeat("    ", depth)})
			if depth < 20 {
				walk(d.ID, depth+1)
			}
		}
	}
	walk("", 0)
	return out
}

func (h *Handler) handleDomains(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	ds, _ := h.store.ListDomains(ctx, access.ACL(ctx, h.store, p, auth.CapRead))
	h.render(w, "domains", map[string]any{"Title": "Knowledge Domains", "Domains": domainTree(ds)})
}

func (h *Handler) handlePolicies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	ws := strings.TrimSpace(r.URL.Query().Get("workspace"))
	list := func(t string) []store.Skill {
		out, _ := h.store.ListSkills(ctx, store.SkillFilter{Workspace: ws, Types: []string{t}, ACL: acl, Limit: 500})
		return out
	}
	policies, prereqs := list(store.TypePolicy), list(store.TypePrerequisite)
	var ids []string
	for _, sk := range append(append([]store.Skill{}, policies...), prereqs...) {
		ids = append(ids, sk.ID)
	}
	bindings, _ := h.store.ListToolBindings(ctx, ids)
	bySkill := map[string][]store.ToolBinding{}
	for _, b := range bindings {
		bySkill[b.SkillID] = append(bySkill[b.SkillID], b)
	}
	workspaces, _ := h.store.ListWorkspaces(ctx, acl)
	h.render(w, "policies", map[string]any{
		"Title": "Policies & Prerequisites", "Policies": policies, "Prerequisites": prereqs,
		"Bindings": bySkill, "Workspace": ws, "Workspaces": workspaces,
	})
}

func (h *Handler) handleExperiences(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	q := r.URL.Query()
	ws, status, query := strings.TrimSpace(q.Get("workspace")), strings.TrimSpace(q.Get("status")), strings.TrimSpace(q.Get("q"))
	statuses := []string{"unverified", "verified", "incorporated", "rejected"}
	if status != "" {
		statuses = []string{status}
	}
	exps, _ := h.store.SearchExperiences(ctx, store.ExperienceFilter{Query: query, Workspace: ws, Statuses: statuses, ACL: acl, Limit: 200})
	workspaces, _ := h.store.ListWorkspaces(ctx, acl)
	h.render(w, "experiences", map[string]any{
		"Title": "Experiences", "Experiences": exps, "Workspace": ws, "Workspaces": workspaces,
		"Status": status, "Query": query, "CanReview": p.CanAny(auth.CapReview), "CSRFToken": csrfToken(r),
	})
}

func (h *Handler) handleExperienceAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/ui/experiences/"), "/review")
	e, err := h.store.GetExperience(ctx, id)
	if err != nil || !access.Allowed(ctx, h.store, p, auth.CapRead, e.Workspace, e.Project) {
		http.Error(w, "experience not found", http.StatusNotFound)
		return
	}
	if !access.Allowed(ctx, h.store, p, auth.CapReview, e.Workspace, e.Project) {
		http.Error(w, "permission denied: reviewer role required", http.StatusForbidden)
		return
	}
	decision := r.FormValue("decision")
	switch decision {
	case "verified", "rejected":
	case "incorporated":
		if e.Status != "verified" {
			http.Error(w, "only a verified experience can be incorporated", http.StatusUnprocessableEntity)
			return
		}
	default:
		http.Error(w, "invalid decision", http.StatusBadRequest)
		return
	}
	if _, err := h.store.ReviewExperience(ctx, e.ID, decision, p.Name, r.FormValue("note")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_experience_review", "experience", e.ID, "ok", map[string]string{"decision": decision})
	http.Redirect(w, r, "/ui/experiences", http.StatusSeeOther)
}

func (h *Handler) handleIngests(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	sessions, _ := h.store.ListIngestSessions(ctx, access.ACL(ctx, h.store, p, auth.CapEdit), 100)
	changes, _ := h.store.RecentWikiChanges(ctx, access.ACL(ctx, h.store, p, auth.CapRead), 100)
	h.render(w, "ingests", map[string]any{"Title": "Ingest progress & wiki history", "Sessions": sessions, "Changes": changes})
}

// skillDetailExtras loads domains, relations, dependencies, and tool bindings for the skill page.
func (h *Handler) skillDetailExtras(r *http.Request, p *auth.Principal, sk *store.Skill) map[string]any {
	ctx := r.Context()
	visible := func(id string) *store.Skill {
		o, err := h.store.GetSkillByID(ctx, id)
		if err != nil || !access.Allowed(ctx, h.store, p, auth.CapRead, o.Workspace, o.Project) {
			return nil
		}
		return o
	}
	doms, _ := h.store.SkillDomainsMap(ctx, []string{sk.ID})
	type rel struct {
		Relation string
		Incoming bool
		Skill    *store.Skill
	}
	var rels []rel
	all, _ := h.store.ListSkillRelations(ctx, sk.ID)
	for _, r := range all {
		other, incoming := r.TargetSkillID, false
		if r.TargetSkillID == sk.ID {
			other, incoming = r.SkillID, true
		}
		if o := visible(other); o != nil {
			rels = append(rels, rel{Relation: r.Relation, Incoming: incoming, Skill: o})
		}
	}
	type dep struct {
		Depth int
		Skill *store.Skill
	}
	var deps []dep
	nodes, cycles, _ := h.store.ResolveDependencies(ctx, []string{sk.ID}, 10)
	for _, n := range nodes {
		if o := visible(n.SkillID); o != nil {
			deps = append(deps, dep{Depth: n.Depth, Skill: o})
		}
	}
	bindings, _ := h.store.ListToolBindings(ctx, []string{sk.ID})
	return map[string]any{
		"Domains":   doms[sk.ID],
		"Relations": rels,
		"Deps":      deps,
		"Cycles":    len(cycles) > 0,
		"Bindings":  bindings,
		"CanReview": access.Allowed(ctx, h.store, p, auth.CapReview, sk.Workspace, sk.Project),
		"Governed":  sk.SkillType == store.TypePolicy || sk.SkillType == store.TypePrerequisite,
	}
}

func (h *Handler) handleSkillReview(w http.ResponseWriter, r *http.Request, skillID string) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	sk, err := h.store.GetSkillByID(ctx, skillID)
	if err != nil || !access.Allowed(ctx, h.store, p, auth.CapRead, sk.Workspace, sk.Project) {
		http.Error(w, "skill not found", http.StatusNotFound)
		return
	}
	if !access.Allowed(ctx, h.store, p, auth.CapReview, sk.Workspace, sk.Project) {
		http.Error(w, "permission denied: reviewer role required", http.StatusForbidden)
		return
	}
	decision := r.FormValue("decision")
	if decision != "approved" && decision != "rejected" && decision != "pending" {
		http.Error(w, "invalid decision", http.StatusBadRequest)
		return
	}
	if decision == "approved" && !access.Allowed(ctx, h.store, p, auth.CapAdmin, sk.Workspace, sk.Project) {
		if ver, _, err := h.store.GetSkillVersion(ctx, sk.ID, sk.ActiveVersion); err == nil && ver.CreatedBy == p.Name {
			http.Error(w, "permission denied: another reviewer must approve your own version", http.StatusForbidden)
			return
		}
	}
	if _, err := h.store.SetSkillApproval(ctx, sk.ID, decision, p.Name); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_skill_review", "skill", sk.ID, "ok", map[string]string{"decision": decision, "version": sk.ActiveVersion})
	http.Redirect(w, r, "/ui/skills/"+sk.ID, http.StatusSeeOther)
}

const domainsHTML = `{{define "domains"}}
<h1>Knowledge Domains</h1>
<table>
  <thead><tr><th>Domain</th><th>ID</th><th>Aliases</th><th>Related</th><th>Skills</th></tr></thead>
  <tbody>
  {{range .Domains}}
    <tr>
      <td>{{.Indent}}<a href="/ui/skills?domain={{.ID}}">{{.Name}}</a></td>
      <td><code>{{.ID}}</code></td>
      <td>{{range .Aliases}}<span class="badge">{{.}}</span> {{end}}</td>
      <td>{{range .Related}}<a href="/ui/skills?domain={{.}}">{{.}}</a> {{end}}</td>
      <td>{{.SkillCount}}</td>
    </tr>
  {{end}}
  </tbody>
</table>
<p>Selecting a domain includes its sub-domains. Select several on the <a href="/ui/skills">Skills</a> page.</p>
{{end}}`

const policiesHTML = `{{define "policies"}}
<h1>Policies &amp; Prerequisites</h1>
<form method="get" action="/ui/policies">
  <select name="workspace"><option value="">all workspaces</option>
  {{range .Workspaces}}<option value="{{.Name}}" {{if eq .Name $.Workspace}}selected{{end}}>{{.Name}}</option>{{end}}
  </select>
  <button type="submit">Filter</button>
</form>
{{range $title, $list := dict "Policies" .Policies "Prerequisites" .Prerequisites}}
<h2>{{$title}}</h2>
<table>
  <thead><tr><th>Workspace</th><th>Name</th><th>Priority</th><th>Required</th><th>Approval</th><th>Applies to</th><th>Tools</th><th>Status</th></tr></thead>
  <tbody>
  {{range $list}}
    <tr>
      <td>{{.Workspace}}</td>
      <td><a href="/ui/skills/{{.ID}}">{{.Name}}</a></td>
      <td>{{.Priority}}</td>
      <td>{{if .Required}}yes{{end}}</td>
      <td><span class="badge">{{.ApprovalStatus}}</span></td>
      <td>{{with .AppliesTo}}{{range .Projects}}project:{{.}} {{end}}{{range .Domains}}domain:{{.}} {{end}}{{range .Keywords}}keyword:{{.}} {{end}}{{range .Agents}}agent:{{.}} {{end}}{{end}}</td>
      <td>{{range index $.Bindings .ID}}<code>{{.Server}}/{{.Tool}} ({{.Operation}})</code> {{end}}</td>
      <td><span class="badge">{{.PublishStatus}}</span></td>
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}
{{end}}`

const experiencesHTML = `{{define "experiences"}}
<h1>Experiences</h1>
<form method="get" action="/ui/experiences">
  <input type="text" name="q" value="{{.Query}}" placeholder="Search experiences...">
  <select name="workspace"><option value="">all workspaces</option>
  {{range .Workspaces}}<option value="{{.Name}}" {{if eq .Name $.Workspace}}selected{{end}}>{{.Name}}</option>{{end}}
  </select>
  <select name="status"><option value="">all statuses</option>
  {{range (list "unverified" "verified" "incorporated" "rejected")}}<option value="{{.}}" {{if eq . $.Status}}selected{{end}}>{{.}}</option>{{end}}
  </select>
  <button type="submit">Filter</button>
</form>
<table>
  <thead><tr><th>Workspace</th><th>Kind</th><th>Title</th><th>Agent</th><th>Status</th><th>Created</th>{{if .CanReview}}<th>Review</th>{{end}}</tr></thead>
  <tbody>
  {{range .Experiences}}
    <tr>
      <td>{{.Workspace}}{{if .Project}}/{{.Project}}{{end}}</td>
      <td>{{.Kind}}</td>
      <td><details><summary>{{.Title}}</summary><pre>{{.Content}}</pre>{{if .Evidence}}<pre>{{.Evidence}}</pre>{{end}}</details></td>
      <td>{{.Agent}}</td>
      <td><span class="badge">{{.Status}}</span></td>
      <td>{{.CreatedAt.Format "2006-01-02 15:04"}}</td>
      {{if $.CanReview}}<td>
        <form method="post" action="/ui/experiences/{{.ID}}/review" style="display:inline;">
          <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}">
          <select name="decision"><option value="verified">verified</option><option value="rejected">rejected</option><option value="incorporated">incorporated</option></select>
          <button type="submit">Apply</button>
        </form>
      </td>{{end}}
    </tr>
  {{end}}
  </tbody>
</table>
{{end}}`

const ingestsHTML = `{{define "ingests"}}
<h1>Ingest sessions</h1>
<table>
  <thead><tr><th>Workspace</th><th>Agent</th><th>Status</th><th>Skills</th><th>Created</th><th>Expires</th></tr></thead>
  <tbody>
  {{range .Sessions}}
    <tr><td>{{.Workspace}}</td><td>{{.AgentName}}</td><td><span class="badge">{{.Status}}</span></td><td>{{len .SkillIDs}}</td>
    <td>{{.CreatedAt.Format "2006-01-02 15:04"}}</td><td>{{.ExpiresAt.Format "2006-01-02 15:04"}}</td></tr>
  {{end}}
  </tbody>
</table>
<h1>Wiki history</h1>
<table>
  <thead><tr><th>Time</th><th>Workspace</th><th>Article</th><th>Rev</th><th>Author</th><th>Note</th></tr></thead>
  <tbody>
  {{range .Changes}}
    <tr><td>{{.CreatedAt.Format "2006-01-02 15:04"}}</td><td>{{.Workspace}}</td><td><a href="{{wikiURL .Workspace .Slug}}">{{.Title}}</a></td><td>{{.Revision}}</td><td>{{.Author}}</td><td>{{.Note}}</td></tr>
  {{end}}
  </tbody>
</table>
{{end}}`
