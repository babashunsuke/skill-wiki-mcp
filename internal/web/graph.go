package web

// Web UI for the ontology and knowledge graph: class hierarchy, properties,
// proposals and versions, entity search, entity pages with a neighborhood
// diagram, fact provenance and inference explanations, and a review queue.
// Every page is computed from a GraphView restricted to the signed-in
// principal, so hidden workspaces/projects never show up, even as counts.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/access"
	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

func (h *Handler) registerGraphRoutes(mux *http.ServeMux, wrap func(http.Handler) http.Handler) {
	mux.Handle("/ui/ontology", wrap(http.HandlerFunc(h.handleOntology)))
	mux.Handle("/ui/ontology.ttl", wrap(http.HandlerFunc(h.handleOntologyTurtle)))
	mux.Handle("/ui/ontology/review", wrap(http.HandlerFunc(h.handleOntologyReview)))
	mux.Handle("/ui/graph", wrap(http.HandlerFunc(h.handleGraph)))
	mux.Handle("/ui/graph/entity", wrap(http.HandlerFunc(h.handleGraphEntity)))
	mux.Handle("/ui/graph/entity/edit", wrap(http.HandlerFunc(h.handleGraphEntityEdit)))
	mux.Handle("/ui/graph/fact", wrap(http.HandlerFunc(h.handleGraphFact)))
	mux.Handle("/ui/graph/review", wrap(http.HandlerFunc(h.handleGraphReview)))
}

type classNode struct {
	ontology.Class
	Indent   string
	Entities int
}

func classTree(schema *ontology.Schema, counts map[string]int) []classNode {
	children := map[string][]string{}
	var roots []string
	for id, c := range schema.Classes {
		if len(c.Parents) == 0 {
			roots = append(roots, id)
		}
		for _, p := range c.Parents {
			children[p] = append(children[p], id)
		}
	}
	sort.Strings(roots)
	var out []classNode
	var walk func(id string, depth int, seen map[string]bool)
	walk = func(id string, depth int, seen map[string]bool) {
		if seen[id] || depth > 15 {
			return
		}
		seen[id] = true
		out = append(out, classNode{Class: *schema.Classes[id], Indent: strings.Repeat("    ", depth), Entities: counts[id]})
		ch := children[id]
		sort.Strings(ch)
		for _, c := range ch {
			walk(c, depth+1, seen)
		}
		delete(seen, id)
	}
	for _, r := range roots {
		walk(r, 0, map[string]bool{})
	}
	return out
}

func (h *Handler) handleOntology(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	schema, err := h.store.LoadSchema(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stats, _ := h.store.GraphStatistics(ctx, acl, "")
	counts := map[string]int{}
	if stats != nil {
		counts = stats.ByClass
	}
	var props []ontology.Property
	for _, pr := range schema.Properties {
		props = append(props, *pr)
	}
	sort.Slice(props, func(i, j int) bool { return props[i].ID < props[j].ID })
	pending, _ := h.store.ListProposals(ctx, "pending", acl, 100)
	approved, _ := h.store.ListProposals(ctx, "approved", acl, 100)
	var drafts []store.OntoProposal
	for _, a := range approved {
		if a.AppliedVersion == nil && store.IsSchemaProposal(a.Kind) {
			drafts = append(drafts, a)
		}
	}
	versions, _ := h.store.ListOntologyVersions(ctx)
	h.render(w, "ontology", map[string]any{
		"Title": "Ontology", "Version": schema.Version, "Classes": classTree(schema, counts), "Properties": props,
		"Pending": pending, "Drafts": drafts, "Versions": versions, "CSRFToken": csrfToken(r),
		"CanReviewSchema": globalCan(p, auth.CapReview), "Issues": ontology.ValidateSchema(schema),
	})
}

func globalCan(p *auth.Principal, c auth.Capability) bool {
	if p == nil {
		return false
	}
	for _, g := range p.Grants {
		if g.Workspace == "*" && g.Role.Allows(c) {
			return true
		}
	}
	return false
}

func (h *Handler) handleOntologyTurtle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	schema, err := h.store.LoadSchema(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ds, _ := h.store.ListDomains(ctx, access.ACL(ctx, h.store, p, auth.CapRead))
	w.Header().Set("Content-Type", "text/turtle; charset=utf-8")
	_, _ = w.Write([]byte(store.ExportTurtle(append(store.SchemaTriples(schema), store.DomainTriples(ds)...), nil)))
}

func (h *Handler) handleOntologyReview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	prop, err := h.store.GetProposal(ctx, r.FormValue("proposal_id"), access.ACL(ctx, h.store, p, auth.CapRead))
	if err != nil {
		http.Error(w, "proposal not found", http.StatusNotFound)
		return
	}
	if store.IsSchemaProposal(prop.Kind) {
		if !globalCan(p, auth.CapReview) {
			http.Error(w, "permission denied: schema changes need a reviewer grant on all workspaces", http.StatusForbidden)
			return
		}
	} else if !access.Allowed(ctx, h.store, p, auth.CapReview, prop.Workspace, "") || !h.canReviewScopes(ctx, p, nil, nil, prop) {
		http.Error(w, "permission denied: reviewer role required on every entity of the proposal", http.StatusForbidden)
		return
	}
	if prop.ProposerToken == p.TokenID && !p.Can(auth.CapAdmin, "*", "") {
		http.Error(w, "permission denied: another reviewer must decide your own proposal", http.StatusForbidden)
		return
	}
	approve := r.FormValue("decision") == "approve"
	if _, err := h.store.DecideProposal(ctx, prop.ID, approve, p.Name, r.FormValue("note")); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if approve && !store.IsSchemaProposal(prop.Kind) {
		_, _ = h.store.RunInference(ctx, prop.Workspace, ontology.RuleReasoner{})
	}
	_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_ontology_review", "ontology_proposal", prop.ID, "ok", map[string]bool{"approve": approve})
	http.Redirect(w, r, "/ui/ontology", http.StatusSeeOther)
}

func (h *Handler) handleGraph(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	q := r.URL.Query()
	ws, query, class := strings.TrimSpace(q.Get("workspace")), strings.TrimSpace(q.Get("q")), q.Get("class")
	g, err := h.store.LoadGraph(ctx, acl, ws, store.GraphLoadOptions{IncludeProposed: q.Get("proposed") == "1"})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	schema, _ := h.store.LoadSchema(ctx)
	var classes []string
	if class != "" && schema != nil {
		classes = schema.Descendants(class)
	}
	hits := g.SearchEntities(query, classes, 100)
	stats, _ := h.store.GraphStatistics(ctx, acl, ws)
	workspaces, _ := h.store.ListWorkspaces(ctx, acl)
	var classIDs []string
	if schema != nil {
		for id := range schema.Classes {
			classIDs = append(classIDs, id)
		}
		sort.Strings(classIDs)
	}
	h.render(w, "graph", map[string]any{
		"Title": "Knowledge Graph", "Hits": hits, "Query": query, "Workspace": ws, "Class": class, "Proposed": q.Get("proposed") == "1",
		"Workspaces": workspaces, "ClassIDs": classIDs, "Stats": stats,
	})
}

// svgNode and svgEdge draw an entity's neighborhood.
type svgNode struct {
	ID, Label, Class, Color string
	X, Y                    float64
	Center                  bool
}

type svgEdge struct {
	X1, Y1, X2, Y2, LX, LY float64
	Label                  string
	Dashed                 bool
}

func classColor(schema *ontology.Schema, class string) string {
	switch {
	case schema == nil:
		return "#9ca3af"
	case schema.IsSubClassOf(class, "swo:Skill"):
		return "#2563eb"
	case schema.IsSubClassOf(class, "swo:Technology"):
		return "#059669"
	case class == "swo:WikiArticle" || class == "swo:Source":
		return "#7c3aed"
	case class == "swo:Experience" || class == "swo:Failure" || class == "swo:Solution":
		return "#d97706"
	case class == "swo:MCPTool":
		return "#db2777"
	}
	return "#6b7280"
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func neighborhoodSVG(schema *ontology.Schema, g *store.GraphView, center *store.GraphEntity, max int) ([]svgNode, []svgEdge) {
	const cx, cy, radius = 340.0, 230.0, 180.0
	nodes := []svgNode{{ID: center.ID, Label: shorten(center.Label, 22), Class: center.Class, Color: classColor(schema, center.Class), X: cx, Y: cy, Center: true}}
	pos := map[string]int{center.ID: 0}
	type link struct {
		other, pred string
		inferred    bool
		outgoing    bool
	}
	var links []link
	for _, f := range g.Out(center.ID) {
		if f.Object != "" {
			links = append(links, link{f.Object, f.Predicate, f.Inferred, true})
		}
	}
	for _, f := range g.In(center.ID) {
		links = append(links, link{f.Subject, f.Predicate, f.Inferred, false})
	}
	var others []string
	for _, l := range links {
		if _, ok := pos[l.other]; !ok && len(others) < max {
			pos[l.other] = -1
			others = append(others, l.other)
		}
	}
	for i, id := range others {
		a := 2*math.Pi*float64(i)/float64(len(others)) - math.Pi/2
		e := g.Entities[id]
		pos[id] = len(nodes)
		nodes = append(nodes, svgNode{ID: id, Label: shorten(e.Label, 18), Class: e.Class, Color: classColor(schema, e.Class), X: cx + radius*math.Cos(a), Y: cy + radius*math.Sin(a)})
	}
	var edges []svgEdge
	for _, l := range links {
		i, ok := pos[l.other]
		if !ok || i < 0 {
			continue
		}
		n := nodes[i]
		label := l.pred
		if !l.outgoing {
			label = "← " + label
		}
		edges = append(edges, svgEdge{X1: cx, Y1: cy, X2: n.X, Y2: n.Y, LX: (cx + n.X) / 2, LY: (cy+n.Y)/2 - 4, Label: label, Dashed: l.inferred})
	}
	return nodes, edges
}

func (h *Handler) entityView(r *http.Request, id string) (*store.GraphView, *store.GraphEntity, error) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	e, err := h.store.GetEntity(ctx, id, acl)
	if err != nil {
		return nil, nil, err
	}
	g, err := h.store.LoadGraph(ctx, acl, e.Workspace, store.GraphLoadOptions{IncludeProposed: true, IncludeInferred: true})
	if err != nil {
		return nil, nil, err
	}
	if g.Entities[e.ID] == nil {
		return nil, nil, store.ErrNotFound
	}
	return g, g.Entities[e.ID], nil
}

type factRow struct {
	*store.GraphFact
	OtherID, OtherLabel string
	Value               string
}

func (h *Handler) handleGraphEntity(w http.ResponseWriter, r *http.Request) {
	g, e, err := h.entityView(r, r.URL.Query().Get("id"))
	if err != nil {
		http.Error(w, "entity not found", http.StatusNotFound)
		return
	}
	schema, _ := h.store.LoadSchema(r.Context())
	row := func(f *store.GraphFact, other string) factRow {
		fr := factRow{GraphFact: f, OtherID: other}
		if o := g.Entities[other]; o != nil {
			fr.OtherLabel = o.Label
		}
		if f.Literal != nil {
			fr.Value = *f.Literal
		}
		return fr
	}
	var out, in []factRow
	for _, f := range g.Out(e.ID) {
		out = append(out, row(f, f.Object))
	}
	for _, f := range g.In(e.ID) {
		in = append(in, row(f, f.Subject))
	}
	nodes, edges := neighborhoodSVG(schema, g, e, 16)
	link := ""
	switch e.RefKind {
	case "skill":
		link = "/ui/skills/" + e.RefID
	case "wiki":
		link = wikiPageURL(e.Workspace, e.RefID)
	}
	var ancestors []string
	if schema != nil {
		ancestors = schema.Ancestors(e.Class)
	}
	p, _ := auth.FromContext(r.Context())
	var classes []string
	if schema != nil {
		for id, c := range schema.Classes {
			if c.Status != ontology.StatusDeprecated {
				classes = append(classes, id)
			}
		}
		// The entity's own class is always an option (it may be deprecated),
		// so saving the form never changes the class by accident.
		if !slices.Contains(classes, e.Class) {
			classes = append(classes, e.Class)
		}
		sort.Strings(classes)
	}
	h.render(w, "graph_entity", map[string]any{
		"Title": e.Label, "Entity": e, "Out": out, "In": in, "Nodes": nodes, "Edges": edges, "RecordLink": link, "Ancestors": ancestors,
		"CanEdit":  e.Status != store.GraphMerged && e.Status != store.GraphRejected && access.Allowed(r.Context(), h.store, p, auth.CapEdit, e.Workspace, e.Project),
		"IsSystem": e.Origin == "system", "Classes": classes, "CSRFToken": csrfToken(r),
		"UpdatedAt": e.UpdatedAt.Format(time.RFC3339Nano), "AliasText": strings.Join(e.Aliases, "\n"),
	})
}

// handleGraphEntityEdit applies the edit form of the entity page (editor).
func (h *Handler) handleGraphEntityEdit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	id := r.FormValue("id")
	e, err := h.store.GetEntity(ctx, id, acl)
	if err != nil || e.ID != id {
		http.Error(w, "entity not found", http.StatusNotFound)
		return
	}
	if !access.Allowed(ctx, h.store, p, auth.CapEdit, e.Workspace, e.Project) {
		http.Error(w, "permission denied: editor role required", http.StatusForbidden)
		return
	}
	// One synonym per line: synonyms may contain commas ("Foo, Inc.").
	split := func(v string) []string {
		var out []string
		for _, a := range strings.Split(strings.ReplaceAll(v, "\r\n", "\n"), "\n") {
			if a = strings.TrimSpace(a); a != "" {
				out = append(out, a)
			}
		}
		return out
	}
	field := func(name string) *string {
		if _, ok := r.PostForm[name]; !ok {
			return nil
		}
		v := r.PostForm.Get(name)
		return &v
	}
	u := store.EntityUpdate{}
	if e.Origin != "system" {
		u.Label, u.LabelJA, u.Description, u.Class = field("label"), field("label_ja"), field("description"), field("class")
	}
	// The alias box holds the full list: diff it against the current aliases.
	want := split(r.PostForm.Get("aliases"))
	for _, a := range want {
		if !slices.ContainsFunc(e.Aliases, func(x string) bool { return store.NormalizeLabel(x) == store.NormalizeLabel(a) }) {
			u.AddAliases = append(u.AddAliases, a)
		}
	}
	for _, a := range e.Aliases {
		if !slices.ContainsFunc(want, func(x string) bool { return store.NormalizeLabel(x) == store.NormalizeLabel(a) }) {
			u.RemoveAliases = append(u.RemoveAliases, a)
		}
	}
	if t, err := time.Parse(time.RFC3339Nano, r.PostForm.Get("if_updated_at")); err == nil {
		u.IfUpdatedAt = &t
	}
	res, err := h.store.UpdateEntity(ctx, id, u, p.Name, acl)
	if err != nil {
		var ec *store.ErrEntityChange
		switch {
		case errors.As(err, &ec):
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		case errors.Is(err, store.ErrConflict):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	if len(res.Changed) > 0 {
		_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_graph_update_entity", "graph_entity", id, "ok", map[string]any{"changed": res.Changed})
	}
	http.Redirect(w, r, "/ui/graph/entity?id="+url.QueryEscape(id), http.StatusSeeOther)
}

type explainRow struct {
	Indent string
	Fact   *store.GraphFact
	S, O   string
	Rule   string
	Note   string
}

func flatten(g *store.GraphView, ex *store.Explanation, depth int, out *[]explainRow) {
	if ex == nil || len(*out) > 100 {
		return
	}
	row := explainRow{Indent: strings.Repeat("    ", depth), Fact: ex.Fact, Rule: ex.Rule, Note: ex.Note}
	if ex.Fact != nil {
		if s := g.Entities[ex.Fact.Subject]; s != nil {
			row.S = s.Label
		}
		if o := g.Entities[ex.Fact.Object]; o != nil {
			row.O = o.Label
		} else if ex.Fact.Literal != nil {
			row.O = fmt.Sprintf("%q", *ex.Fact.Literal)
		}
	}
	*out = append(*out, row)
	for _, p := range ex.Premises {
		flatten(g, p, depth+1, out)
	}
}

func (h *Handler) handleGraphFact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	f, err := h.store.GetFact(ctx, r.URL.Query().Get("id"), acl)
	if err != nil {
		http.Error(w, "fact not found", http.StatusNotFound)
		return
	}
	g, err := h.store.LoadGraph(ctx, acl, f.Workspace, store.GraphLoadOptions{IncludeProposed: true, IncludeInferred: true, IncludeExpired: true, IncludeRejected: true})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var rows []explainRow
	flatten(g, g.Explain(f.ID), 0, &rows)
	h.render(w, "graph_fact", map[string]any{"Title": "Fact " + f.ID, "Fact": f, "Rows": rows})
}

// canReviewScopes reports whether p is a reviewer on every workspace and
// project the review touches (see store.ReviewScopes).
func (h *Handler) canReviewScopes(ctx context.Context, p *auth.Principal, factIDs, entityIDs []string, prop *store.OntoProposal) bool {
	scopes, err := h.store.ReviewScopes(ctx, factIDs, entityIDs, prop)
	if err != nil {
		return false
	}
	for _, sc := range scopes {
		if !access.Allowed(ctx, h.store, p, auth.CapReview, sc.Workspace, sc.Project) {
			return false
		}
	}
	return true
}

func (h *Handler) handleGraphReview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := auth.FromContext(ctx)
	acl := access.ACL(ctx, h.store, p, auth.CapRead)
	if r.Method == http.MethodPost {
		decision := r.FormValue("decision")
		if id := r.FormValue("fact_id"); id != "" {
			f, err := h.store.GetFact(ctx, id, acl)
			if err != nil {
				http.Error(w, "fact not found", http.StatusNotFound)
				return
			}
			if !access.Allowed(ctx, h.store, p, auth.CapReview, f.Workspace, "") {
				http.Error(w, "permission denied: reviewer role required", http.StatusForbidden)
				return
			}
			if !h.canReviewScopes(ctx, p, []string{id}, nil, nil) {
				http.Error(w, "permission denied: the review touches entities outside your reviewer scope", http.StatusForbidden)
				return
			}
			if decision == "approve" && f.CreatedBy == p.Name && !p.Can(auth.CapAdmin, "*", "") {
				http.Error(w, "permission denied: another reviewer must approve your own fact", http.StatusForbidden)
				return
			}
			if _, _, err := h.store.ReviewFacts(ctx, []string{id}, decision, r.FormValue("verification"), p.Name); err != nil {
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
		} else if id := r.FormValue("entity_id"); id != "" {
			e, err := h.store.GetEntity(ctx, id, acl)
			if err != nil || e.ID != id {
				http.Error(w, "entity not found", http.StatusNotFound)
				return
			}
			if !h.canReviewScopes(ctx, p, nil, []string{id}, nil) {
				http.Error(w, "permission denied: the review touches entities outside your reviewer scope", http.StatusForbidden)
				return
			}
			if err := h.store.ReviewEntity(ctx, id, decision == "approve", p.Name); err != nil {
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
		}
		_ = h.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ui_graph_review", "graph", r.FormValue("fact_id")+r.FormValue("entity_id"), "ok", map[string]string{"decision": decision})
		http.Redirect(w, r, "/ui/graph/review", http.StatusSeeOther)
		return
	}
	g, err := h.store.LoadGraph(ctx, acl, "", store.GraphLoadOptions{IncludeProposed: true, IncludeExpired: true})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var facts []factRow
	for _, f := range g.Facts {
		if f.Status == store.GraphProposed {
			fr := factRow{GraphFact: f, OtherID: f.Object}
			if o := g.Entities[f.Object]; o != nil {
				fr.OtherLabel = o.Label
			}
			if f.Literal != nil {
				fr.Value = *f.Literal
			}
			facts = append(facts, fr)
		}
	}
	var entities []*store.GraphEntity
	for _, e := range g.Entities {
		if e.Status == store.GraphProposed {
			entities = append(entities, e)
		}
	}
	store.SortEntities(entities)
	schema, _ := h.store.LoadSchema(ctx)
	var issues []ontology.Issue
	if schema != nil {
		ents := map[string]ontology.Entity{}
		for id, e := range g.Entities {
			ents[id] = ontology.Entity{ID: id, Class: e.Class, Label: e.Label}
		}
		var fs []ontology.Fact
		for _, f := range g.Facts {
			fs = append(fs, ontology.Fact{ID: f.ID, Subject: f.Subject, Predicate: f.Predicate, Object: f.Object, IsLiteral: f.Literal != nil, Status: f.Status})
		}
		issues = ontology.ValidateFacts(schema, ents, fs)
		if len(issues) > 200 {
			issues = issues[:200]
		}
	}
	labels := map[string]string{}
	for id, e := range g.Entities {
		labels[id] = e.Label
	}
	h.render(w, "graph_review", map[string]any{
		"Title": "Graph review", "Facts": facts, "Entities": entities, "Issues": issues, "Labels": labels,
		"Duplicates": duplicateGroups(g), "CSRFToken": csrfToken(r), "CanReview": p.CanAny(auth.CapReview),
	})
}

func duplicateGroups(g *store.GraphView) [][]*store.GraphEntity {
	byNorm := map[string][]*store.GraphEntity{}
	for _, e := range g.Entities {
		seen := map[string]bool{}
		for _, n := range append([]string{e.Label, e.LabelJA}, e.Aliases...) {
			k := store.NormalizeLabel(n)
			if k != "" && !seen[k] {
				seen[k] = true
				byNorm[k] = append(byNorm[k], e)
			}
		}
	}
	var out [][]*store.GraphEntity
	done := map[string]bool{}
	for _, es := range byNorm {
		if len(es) < 2 {
			continue
		}
		store.SortEntities(es)
		var ids []string
		for _, e := range es {
			ids = append(ids, e.ID)
		}
		k := strings.Join(ids, "|")
		if !done[k] {
			done[k] = true
			out = append(out, es)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0].ID < out[j][0].ID })
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

const ontologyHTML = `{{define "ontology"}}
<h1>Ontology <span class="badge">version {{.Version}}</span></h1>
<p>Classes (rdfs:subClassOf) describe what things are. Knowledge domains on the <a href="/ui/domains">Domains</a> page are categories (SKOS broader), a separate hierarchy.
Download as <a href="/ui/ontology.ttl">Turtle</a> (schema + SKOS domains).</p>
{{if .Issues}}<h2>Schema issues</h2><ul>{{range .Issues}}<li><span class="badge">{{.Severity}}</span> {{.Message}}</li>{{end}}</ul>{{end}}
<h2>Classes</h2>
<table>
  <thead><tr><th>Class</th><th>Labels</th><th>Comment</th><th>Entities (visible)</th><th>Status</th></tr></thead>
  <tbody>
  {{range .Classes}}
  <tr>
    <td>{{.Indent}}<a href="/ui/graph?class={{.ID}}"><code>{{.ID}}</code></a></td>
    <td>{{.LabelEN}}{{if .LabelJA}} / {{.LabelJA}}{{end}}</td>
    <td>{{.Comment}}</td>
    <td>{{.Entities}}</td>
    <td>{{if eq .Status "deprecated"}}<span class="badge">deprecated{{if .ReplacedBy}} → {{.ReplacedBy}}{{end}}</span>{{end}}{{if .External}} <span class="badge">standard</span>{{end}}</td>
  </tr>
  {{end}}
  </tbody>
</table>
<h2>Properties</h2>
<table>
  <thead><tr><th>Property</th><th>Labels</th><th>Domain → Range</th><th>Characteristics</th><th>Status</th></tr></thead>
  <tbody>
  {{range .Properties}}
  <tr>
    <td><code>{{.ID}}</code></td>
    <td>{{.LabelEN}}{{if .LabelJA}} / {{.LabelJA}}{{end}}{{if .Comment}}<br><small>{{.Comment}}</small>{{end}}</td>
    <td>{{if .Domain}}{{.Domain}}{{else}}any{{end}} → {{if .Range}}{{.Range}}{{else}}any{{end}}</td>
    <td>{{.Kind}}{{if .Symmetric}} symmetric{{end}}{{if .Transitive}} transitive{{end}}{{if .Irreflexive}} irreflexive{{end}}{{if .Acyclic}} acyclic{{end}}{{if .InverseOf}} inverse of {{.InverseOf}}{{end}}</td>
    <td>{{if eq .Status "deprecated"}}<span class="badge">deprecated{{if .ReplacedBy}} → {{.ReplacedBy}}{{end}}</span>{{end}}{{if .External}} <span class="badge">standard</span>{{end}}</td>
  </tr>
  {{end}}
  </tbody>
</table>
<h2>Pending proposals</h2>
{{if not .Pending}}<p>None.</p>{{end}}
<table>
  {{range .Pending}}
  <tr>
    <td><code>{{.ID}}</code><br><span class="badge">{{.Kind}}</span>{{if .Workspace}} <span class="badge">{{.Workspace}}</span>{{end}}</td>
    <td><pre>{{printf "%s" .Payload}}</pre>{{.Rationale}}<br><small>by {{.ProposedBy}}</small></td>
    <td>
      <form method="post" action="/ui/ontology/review">
        <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}">
        <input type="hidden" name="proposal_id" value="{{.ID}}">
        <input type="text" name="note" placeholder="note">
        <button name="decision" value="approve">Approve</button>
        <button name="decision" value="reject">Reject</button>
      </form>
    </td>
  </tr>
  {{end}}
</table>
<h2>Approved drafts (not yet published)</h2>
{{if not .Drafts}}<p>None.</p>{{end}}
<ul>{{range .Drafts}}<li><code>{{.ID}}</code> {{.Kind}} {{printf "%s" .Payload}}</li>{{end}}</ul>
<p>Publishing (ontology_publish) applies drafts as a new version; earlier versions can be restored with rollback.</p>
<h2>Versions</h2>
<table>
  <thead><tr><th>Version</th><th>By</th><th>Note</th><th>Classes</th><th>Properties</th><th>When</th></tr></thead>
  <tbody>{{range .Versions}}<tr><td>{{.Version}}</td><td>{{.PublishedBy}}</td><td>{{.Note}}</td><td>{{.Classes}}</td><td>{{.Properties}}</td><td>{{.CreatedAt.Format "2006-01-02 15:04"}}</td></tr>{{end}}</tbody>
</table>
{{end}}`

const graphHTML = `{{define "graph"}}
<h1>Knowledge Graph</h1>
{{with .Stats}}<p>Visible to you: {{.Entities}} entities ({{.ProposedEntities}} proposed), {{.Facts}} approved facts, {{.ProposedFacts}} proposed, {{.InferredFacts}} inferred.
<a href="/ui/graph/review">Review queue</a></p>{{end}}
<form method="get" action="/ui/graph">
  <input type="text" name="q" value="{{.Query}}" placeholder="Search entities (日本語 / English)..." style="width:20rem;">
  <select name="workspace"><option value="">all workspaces</option>
  {{range .Workspaces}}<option value="{{.Name}}" {{if eq .Name $.Workspace}}selected{{end}}>{{.Name}}</option>{{end}}
  </select>
  <select name="class"><option value="">any class</option>
  {{range .ClassIDs}}<option value="{{.}}" {{if eq . $.Class}}selected{{end}}>{{.}}</option>{{end}}
  </select>
  <label><input type="checkbox" name="proposed" value="1" {{if .Proposed}}checked{{end}}> include proposed</label>
  <button type="submit">Search</button>
</form>
<table>
  <thead><tr><th>Entity</th><th>Class</th><th>Aliases</th><th>Relations</th><th>Status</th><th>Workspace</th></tr></thead>
  <tbody>
  {{range .Hits}}
  <tr>
    <td><a href="/ui/graph/entity?id={{.Entity.ID}}">{{.Entity.Label}}</a>{{if .Entity.LabelJA}} / {{.Entity.LabelJA}}{{end}}</td>
    <td><code>{{.Entity.Class}}</code></td>
    <td>{{range .Entity.Aliases}}<span class="badge">{{.}}</span> {{end}}</td>
    <td>{{.Degree}}</td>
    <td><span class="badge">{{.Entity.Status}}</span></td>
    <td>{{.Entity.Workspace}}</td>
  </tr>
  {{end}}
  </tbody>
</table>
{{end}}`

const graphEntityHTML = `{{define "graph_entity"}}
<h1>{{.Entity.Label}}{{if .Entity.LabelJA}} / {{.Entity.LabelJA}}{{end}}</h1>
<p><span class="badge">{{.Entity.Class}}</span> {{range .Ancestors}}<code>{{.}}</code> {{end}}
<span class="badge">{{.Entity.Status}}</span> <span class="badge">{{.Entity.Workspace}}{{if .Entity.Project}}/{{.Entity.Project}}{{end}}</span>
{{if .RecordLink}}<a href="{{.RecordLink}}">open {{.Entity.RefKind}}</a>{{end}}</p>
{{if .Entity.Description}}<p>{{.Entity.Description}}</p>{{end}}
{{if .Entity.Aliases}}<p>Synonyms: {{range .Entity.Aliases}}<span class="badge">{{.}}</span> {{end}}</p>{{end}}
{{if .CanEdit}}
<details><summary>Edit</summary>
<form method="post" action="/ui/graph/entity/edit">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  <input type="hidden" name="id" value="{{.Entity.ID}}">
  <input type="hidden" name="if_updated_at" value="{{.UpdatedAt}}">
  {{if .IsSystem}}
  <p><small>This entity mirrors a {{.Entity.RefKind}}: change its name, description, or type there. Synonyms can be edited here.</small></p>
  {{else}}
  <p><label>Label <input name="label" value="{{.Entity.Label}}" required></label>
     <label>Japanese label <input name="label_ja" value="{{.Entity.LabelJA}}"></label></p>
  <p><label>Class <select name="class">{{range .Classes}}<option value="{{.}}" {{if eq . $.Entity.Class}}selected{{end}}>{{.}}</option>{{end}}</select></label></p>
  <p><label>Description<br><textarea name="description" rows="3" cols="70">{{.Entity.Description}}</textarea></label></p>
  {{end}}
  <p><label>Synonyms (one per line)<br><textarea name="aliases" rows="4" cols="70">{{.AliasText}}</textarea></label></p>
  <p><button type="submit">Save</button> <small>The ID does not change. A renamed entity keeps its old name as a synonym.</small></p>
</form>
</details>
{{end}}
<svg viewBox="0 0 680 460" width="100%" style="border:1px solid #e5e7eb;border-radius:6px;background:#fafafa;">
  {{range .Edges}}
  <line x1="{{.X1}}" y1="{{.Y1}}" x2="{{.X2}}" y2="{{.Y2}}" stroke="#9ca3af" {{if .Dashed}}stroke-dasharray="5,4"{{end}}/>
  <text x="{{.LX}}" y="{{.LY}}" font-size="10" fill="#6b7280" text-anchor="middle">{{.Label}}</text>
  {{end}}
  {{range .Nodes}}
  <a href="/ui/graph/entity?id={{.ID}}">
    <circle cx="{{.X}}" cy="{{.Y}}" r="{{if .Center}}14{{else}}9{{end}}" fill="{{.Color}}"><title>{{.Class}}</title></circle>
    <text x="{{.X}}" y="{{.Y}}" dy="24" font-size="12" text-anchor="middle">{{.Label}}</text>
  </a>
  {{end}}
</svg>
<p><small>Dashed lines are inferred. Relations are informational and are never used for authorization.</small></p>
{{range $title, $rows := dict "Outgoing" .Out "Incoming" .In}}
<h2>{{$title}}</h2>
<table>
  <thead><tr><th>Property</th><th>Entity / value</th><th>Status</th><th>Source &amp; conditions</th><th></th></tr></thead>
  <tbody>
  {{range $rows}}
  <tr>
    <td><code>{{.Predicate}}</code></td>
    <td>{{if .OtherID}}<a href="/ui/graph/entity?id={{.OtherID}}">{{.OtherLabel}}</a>{{else}}"{{.Value}}"{{end}}</td>
    <td><span class="badge">{{.Status}}</span> <span class="badge">{{.Verification}}</span>{{if .Inferred}} <span class="badge">inferred</span>{{end}}</td>
    <td>{{.SourceKind}}{{if .SourceID}}:{{.SourceID}}{{end}}{{if .SourceVersion}}@{{.SourceVersion}}{{end}}
      {{range $k, $v := .Conditions}}<span class="badge">{{$k}}={{$v}}</span> {{end}}{{range .SoftwareVersions}}<span class="badge">{{.}}</span> {{end}}{{range .Hardware}}<span class="badge">{{.}}</span> {{end}}</td>
    <td><a href="/ui/graph/fact?id={{.ID}}">{{if .Inferred}}explain{{else}}provenance{{end}}</a></td>
  </tr>
  {{end}}
  </tbody>
</table>
{{end}}
{{end}}`

const graphFactHTML = `{{define "graph_fact"}}
<h1>Fact</h1>
<table>
  <tr><th>ID</th><td><code>{{.Fact.ID}}</code></td></tr>
  <tr><th>Workspace</th><td>{{.Fact.Workspace}}</td></tr>
  <tr><th>Status</th><td><span class="badge">{{.Fact.Status}}</span> <span class="badge">{{.Fact.Verification}}</span>{{if .Fact.ReviewedBy}} reviewed by {{.Fact.ReviewedBy}}{{end}}</td></tr>
  <tr><th>Source</th><td>{{.Fact.SourceKind}} {{.Fact.SourceID}} {{.Fact.SourceVersion}}</td></tr>
  <tr><th>Evidence</th><td>{{.Fact.Evidence}}</td></tr>
  <tr><th>Conditions</th><td>{{range $k, $v := .Fact.Conditions}}<span class="badge">{{$k}}={{$v}}</span> {{end}}{{range .Fact.SoftwareVersions}}<span class="badge">{{.}}</span> {{end}}{{range .Fact.Hardware}}<span class="badge">{{.}}</span> {{end}}</td></tr>
  <tr><th>Validity</th><td>{{with .Fact.ValidFrom}}from {{.Format "2006-01-02"}}{{end}} {{with .Fact.ValidTo}}until {{.Format "2006-01-02"}}{{end}}</td></tr>
  <tr><th>Created</th><td>{{.Fact.CreatedBy}} {{.Fact.CreatedAt.Format "2006-01-02 15:04"}}</td></tr>
</table>
<h2>Derivation</h2>
<table>
  {{range .Rows}}
  <tr><td>{{.Indent}}{{if .Fact}}<a href="/ui/graph/fact?id={{.Fact.ID}}">{{.S}} <code>{{.Fact.Predicate}}</code> {{.O}}</a>{{else}}{{.Note}}{{end}}</td>
      <td>{{if .Rule}}rule <code>{{.Rule}}</code>{{else}}{{.Note}}{{end}}</td></tr>
  {{end}}
</table>
{{end}}`

const graphReviewHTML = `{{define "graph_review"}}
<h1>Graph review</h1>
<h2>Proposed facts</h2>
{{if not .Facts}}<p>None.</p>{{end}}
<table>
  {{range .Facts}}
  <tr>
    <td><a href="/ui/graph/entity?id={{.Subject}}">{{index $.Labels .Subject}}</a> <code>{{.Predicate}}</code> {{if .OtherID}}<a href="/ui/graph/entity?id={{.OtherID}}">{{.OtherLabel}}</a>{{else}}"{{.Value}}"{{end}}</td>
    <td>{{.SourceKind}}{{if .SourceID}}:{{.SourceID}}{{end}}<br><small>{{.Evidence}}</small><br><small>by {{.CreatedBy}}</small></td>
    <td>{{if $.CanReview}}
      <form method="post" action="/ui/graph/review">
        <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}">
        <input type="hidden" name="fact_id" value="{{.ID}}">
        <select name="verification"><option value="">keep</option><option>verified</option><option>disputed</option></select>
        <button name="decision" value="approve">Approve</button>
        <button name="decision" value="reject">Reject</button>
      </form>{{end}}</td>
  </tr>
  {{end}}
</table>
<h2>Proposed entities</h2>
{{if not .Entities}}<p>None.</p>{{end}}
<table>
  {{range .Entities}}
  <tr><td><a href="/ui/graph/entity?id={{.ID}}">{{.Label}}</a> <code>{{.Class}}</code></td><td>{{.Workspace}}</td>
  <td>{{if $.CanReview}}<form method="post" action="/ui/graph/review">
    <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}">
    <input type="hidden" name="entity_id" value="{{.ID}}">
    <button name="decision" value="approve">Approve</button>
    <button name="decision" value="reject">Reject</button></form>{{end}}</td></tr>
  {{end}}
</table>
<h2>Possible duplicates</h2>
{{if not .Duplicates}}<p>None.</p>{{end}}
<ul>{{range .Duplicates}}<li>{{range .}}<a href="/ui/graph/entity?id={{.ID}}">{{.Label}}</a> <code>{{.Class}}</code>; {{end}} — merge with ontology_propose (merge_entities)</li>{{end}}</ul>
<h2>Validation issues and conflicts</h2>
{{if not .Issues}}<p>None.</p>{{end}}
<table>
  {{range .Issues}}<tr><td><span class="badge">{{.Severity}}</span> <code>{{.Code}}</code></td><td>{{.Message}}{{if .Suggestion}}<br><small>{{.Suggestion}}</small>{{end}}</td><td>{{if .FactID}}<a href="/ui/graph/fact?id={{.FactID}}">fact</a>{{end}}</td></tr>{{end}}
</table>
{{end}}`
