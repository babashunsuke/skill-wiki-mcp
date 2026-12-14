package mcpserver

// Semantic context: uses the knowledge graph to find what is related to a
// task beyond keyword matches (dependencies, compatibility, tools,
// experiences, articles), with the path and sources that justify each item.
// Results are bounded (depth, count) and cycle-safe. Graph relations are
// advice only: policies and prerequisites that must be followed are decided
// by explicit rule evaluation (resolveGoverned), never by graph inference.

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

const graphAdvisory = "Graph relations are informational. They never grant or deny an action; required policies and prerequisites are listed by explicit rules."

// GraphRelated is an item reached through the graph.
type GraphRelated struct {
	Entity  EntitySummary `json:"entity"`
	Reason  string        `json:"reason"`
	Path    []string      `json:"path"`
	Sources []string      `json:"sources,omitempty"`
	Hops    int           `json:"hops"`
}

// GraphContext is the graph part of a resolved context.
type GraphContext struct {
	Matched       []EntitySummary `json:"matched_entities"`
	Related       []GraphRelated  `json:"related"`
	Compatibility []string        `json:"compatibility,omitempty"`
	Truncated     bool            `json:"truncated,omitempty"`
	Notice        string          `json:"notice"`
}

type semanticRequest struct {
	workspace string
	task      string
	env       []string
	seeds     []string // entity IDs to start from in addition to task matches (e.g. selected skills)
	depth     int
	limit     int
}

// predicate weights: how strongly a relation suggests "you need this too".
var relationReason = map[string]string{
	"swo:dependsOn":       "dependency",
	"swo:requires":        "requirement",
	"swo:requiresBefore":  "prerequisite (graph)",
	"swo:governedBy":      "governing policy (graph)",
	"swo:runsOn":          "runtime platform",
	"swo:uses":            "used technology",
	"swo:implements":      "implementation",
	"swo:supports":        "support relation",
	"swo:solves":          "known solution",
	"swo:about":           "about",
	"prov:wasDerivedFrom": "derived from",
	"swo:compatibleWith":  "compatible",
	"swo:conflictsWith":   "conflict",
	"swo:verifiedOn":      "verified on",
	"swo:relatedTo":       "related",
	"dcterms:isPartOf":    "part of",
	"swo:supersedes":      "supersedes",
}

func (s *Server) semanticContext(ctx context.Context, p *auth.Principal, req semanticRequest) (*GraphContext, error) {
	if req.depth <= 0 || req.depth > 3 {
		req.depth = 2
	}
	if req.limit <= 0 || req.limit > 30 {
		req.limit = 10
	}
	g, err := s.store.LoadGraph(ctx, s.acl(ctx, p, auth.CapRead), req.workspace, store.GraphLoadOptions{IncludeInferred: true})
	if err != nil {
		return nil, err
	}
	out := &GraphContext{Matched: []EntitySummary{}, Related: []GraphRelated{}, Notice: graphAdvisory}
	seeds := map[string]bool{}
	for _, h := range g.SearchEntities(req.task, nil, 5) {
		if h.Score < 1 || h.Entity.Class == "swo:Project" {
			continue
		}
		seeds[h.Entity.ID] = true
		out.Matched = append(out.Matched, summarizeEntity(h.Entity))
	}
	for _, id := range req.seeds {
		if g.Entities[id] != nil {
			seeds[id] = true
		}
	}
	// Environment entities (e.g. "Ubuntu 24.04", "Jetson Orin").
	envEnts := map[string]bool{}
	for _, e := range req.env {
		for _, h := range g.SearchEntities(e, nil, 2) {
			if h.Score >= 10 { // exact label/alias match only
				envEnts[h.Entity.ID] = true
			}
		}
	}
	type reach struct {
		path []store.Edge
	}
	best := map[string]reach{}
	ids := make([]string, 0, len(seeds))
	for id := range seeds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, seed := range ids {
		// Breadth-first from each seed over relations in both directions
		// (dcterms:isPartOf is skipped: everything in a project is not "related").
		type item struct {
			id   string
			path []store.Edge
		}
		queue := []item{{id: seed}}
		visited := map[string]bool{seed: true}
		for len(queue) > 0 {
			it := queue[0]
			queue = queue[1:]
			if len(it.path) >= req.depth {
				continue
			}
			var steps []store.Edge
			for _, f := range g.Out(it.id) {
				if f.Object != "" && f.Predicate != "dcterms:isPartOf" {
					steps = append(steps, store.Edge{FactID: f.ID, From: it.id, Predicate: f.Predicate, To: f.Object, Inferred: f.Inferred, Status: f.Status})
				}
			}
			for _, f := range g.In(it.id) {
				if f.Predicate != "dcterms:isPartOf" {
					steps = append(steps, store.Edge{FactID: f.ID, From: it.id, Predicate: f.Predicate, To: f.Subject, Inverse: true, Inferred: f.Inferred, Status: f.Status})
				}
			}
			for _, st := range steps {
				if visited[st.To] {
					continue
				}
				visited[st.To] = true
				path := append(append([]store.Edge{}, it.path...), st)
				if cur, ok := best[st.To]; (!ok || len(path) < len(cur.path)) && !seeds[st.To] {
					best[st.To] = reach{path: path}
				}
				if len(visited) > 2000 {
					out.Truncated = true
					break
				}
				queue = append(queue, item{id: st.To, path: path})
			}
		}
	}
	targets := make([]string, 0, len(best))
	for id := range best {
		targets = append(targets, id)
	}
	sort.Slice(targets, func(i, j int) bool {
		a, b := best[targets[i]], best[targets[j]]
		if len(a.path) != len(b.path) {
			return len(a.path) < len(b.path)
		}
		return targets[i] < targets[j]
	})
	for _, id := range targets {
		if len(out.Related) >= req.limit {
			out.Truncated = true
			break
		}
		e := g.Entities[id]
		r := best[id]
		last := r.path[len(r.path)-1]
		reason := relationReason[last.Predicate]
		if reason == "" {
			reason = last.Predicate
		}
		if last.Inverse {
			reason += " (incoming)"
		}
		if slices.ContainsFunc(r.path, func(e store.Edge) bool { return e.Inferred }) {
			reason += "; path includes inferred facts (see graph_explain)"
		}
		gr := GraphRelated{Entity: summarizeEntity(e), Reason: reason, Hops: len(r.path)}
		for _, ed := range r.path {
			from, to := g.Entities[ed.From], g.Entities[ed.To]
			arrow := fmt.Sprintf("%s -[%s]-> %s", from.Label, ed.Predicate, to.Label)
			if ed.Inverse {
				arrow = fmt.Sprintf("%s <-[%s]- %s", from.Label, ed.Predicate, to.Label)
			}
			gr.Path = append(gr.Path, arrow)
			if f := g.Fact(ed.FactID); f != nil && f.SourceKind != "" && f.SourceKind != "inference" {
				src := f.SourceKind
				if f.SourceID != "" {
					src += ":" + f.SourceID
				}
				if !slices.Contains(gr.Sources, src) {
					gr.Sources = append(gr.Sources, src)
				}
			}
		}
		out.Related = append(out.Related, gr)
	}
	// Compatibility: conflicts between the environment and anything in scope.
	scope := map[string]bool{}
	for id := range seeds {
		scope[id] = true
	}
	for id := range best {
		scope[id] = true
	}
	for env := range envEnts {
		for _, f := range append(append([]*store.GraphFact{}, g.Out(env)...), g.In(env)...) {
			other := f.Object
			if other == env {
				other = f.Subject
			}
			if !scope[other] {
				continue
			}
			switch f.Predicate {
			case "swo:conflictsWith":
				out.Compatibility = append(out.Compatibility, fmt.Sprintf("%s conflicts with %s (%s, fact %s)", g.Entities[other].Label, g.Entities[env].Label, f.Verification, f.ID))
			case "swo:compatibleWith", "swo:verifiedOn", "swo:runsOn":
				out.Compatibility = append(out.Compatibility, fmt.Sprintf("%s %s %s (%s, fact %s)", g.Entities[f.Subject].Label, f.Predicate, g.Entities[f.Object].Label, f.Verification, f.ID))
			}
		}
	}
	sort.Strings(out.Compatibility)
	out.Compatibility = dedupeStrings(out.Compatibility)
	return out, nil
}

func dedupeStrings(in []string) []string {
	var out []string
	for _, v := range in {
		if len(out) == 0 || out[len(out)-1] != v {
			out = append(out, v)
		}
	}
	return out
}

// applyGraphToContext adds graph-found skills and articles to a resolved
// context (as references with reasons), and conflicts as warnings.
func (s *Server) applyGraphToContext(ctx context.Context, p *auth.Principal, out *ContextResolveOutput, gc *GraphContext, max int) {
	have := map[string]bool{}
	for _, it := range append(append(append([]ResolvedItem{}, out.Policies...), out.Prerequisites...), out.Skills...) {
		have[it.SkillID] = true
	}
	haveWiki := map[string]bool{}
	for _, w := range out.Wiki {
		haveWiki[w.Workspace+"\x00"+w.Slug] = true
	}
	for _, r := range gc.Related {
		ref := r.Entity.Ref
		switch {
		case strings.HasPrefix(ref, "skill-id:"):
			id := strings.TrimPrefix(ref, "skill-id:")
			if have[id] || len(out.Skills) >= max {
				continue
			}
			sk, err := s.visibleSkill(ctx, p, auth.CapRead, id)
			if err != nil || sk.PublishStatus == "archived" || sk.SkillType == store.TypePolicy || sk.SkillType == store.TypePrerequisite {
				// Policies and prerequisites are never added by the graph; explicit rules decide them.
				continue
			}
			have[id] = true
			out.Skills = append(out.Skills, s.itemFor(*sk, "graph: "+r.Reason+" — "+strings.Join(r.Path, "; ")))
		case strings.HasPrefix(ref, "wiki://"):
			ws, slug, ok := parseWikiURI(ref)
			if !ok {
				continue
			}
			if ws == "" {
				ws = store.DefaultWorkspace
			}
			if haveWiki[ws+"\x00"+slug] || len(out.Wiki) >= 5 {
				continue
			}
			haveWiki[ws+"\x00"+slug] = true
			out.Wiki = append(out.Wiki, ResolvedWiki{Slug: slug, Workspace: ws, Title: r.Entity.Label, URI: ref, Reason: "graph: " + r.Reason + " — " + strings.Join(r.Path, "; ")})
		}
	}
	for _, c := range gc.Compatibility {
		if strings.Contains(c, "conflicts with") {
			out.Warnings = append(out.Warnings, "graph: "+c)
		}
	}
}

// graphRelatedRefs returns graph-related items whose reference has the given
// prefix (skills or wiki articles), for search expansion. Errors yield nothing.
func (s *Server) graphRelatedRefs(ctx context.Context, p *auth.Principal, workspace, query, prefix string) []GraphRelated {
	gc, err := s.semanticContext(ctx, p, semanticRequest{workspace: workspace, task: query, limit: 30})
	if err != nil {
		return nil
	}
	var out []GraphRelated
	for _, r := range gc.Related {
		if strings.HasPrefix(r.Entity.Ref, prefix) {
			out = append(out, r)
		}
		if len(out) >= 10 {
			break
		}
	}
	return out
}
