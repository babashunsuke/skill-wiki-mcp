package store

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// GraphLoadOptions selects which facts LoadGraph returns.
type GraphLoadOptions struct {
	IncludeProposed bool // proposed entities and facts (marked by status)
	// IncludeProposedEntities loads proposed entities without their proposed facts.
	IncludeProposedEntities bool
	IncludeInferred         bool
	IncludeExpired          bool // facts outside their validity period
	IncludeRejected         bool // rejected/retracted facts (for review history)
}

// GraphView is the part of the knowledge graph visible to one caller. Every
// traversal, inference display, search, and count is computed on a view, so
// hidden workspaces and projects never contribute to results.
type GraphView struct {
	Entities map[string]*GraphEntity
	Facts    []*GraphFact
	byID     map[string]*GraphFact
	out      map[string][]*GraphFact
	in       map[string][]*GraphFact
}

// Fact returns a visible fact by ID.
func (g *GraphView) Fact(id string) *GraphFact { return g.byID[id] }

// Out returns visible facts whose subject is id.
func (g *GraphView) Out(id string) []*GraphFact { return g.out[id] }

// In returns visible facts whose object is id.
func (g *GraphView) In(id string) []*GraphFact { return g.in[id] }

// LoadGraph loads the graph visible through acl, optionally limited to one workspace.
func (s *Store) LoadGraph(ctx context.Context, acl *ACL, workspace string, opt GraphLoadOptions) (*GraphView, error) {
	s.refreshForRead(ctx, workspace)
	cond, args := acl.clause("workspace", "")
	if cond == "" {
		cond = "1=1"
	}
	if workspace != "" {
		cond += " AND workspace = ?"
		args = append(args, workspace)
	}
	g := &GraphView{Entities: map[string]*GraphEntity{}, byID: map[string]*GraphFact{}, out: map[string][]*GraphFact{}, in: map[string][]*GraphFact{}}
	estatus := "status = 'approved'"
	if opt.IncludeProposed || opt.IncludeProposedEntities {
		estatus = "status IN ('approved','proposed')"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+entityCols+` FROM graph_entities WHERE `+estatus+` AND `+cond, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		e, err := scanEntity(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if acl.Allows(e.Workspace, e.Project) {
			g.Entities[e.ID] = e
		}
	}
	rows.Close()
	arows, err := s.db.QueryContext(ctx, `SELECT a.entity_id, a.alias FROM graph_entity_aliases a JOIN graph_entities e ON e.id = a.entity_id WHERE `+strings.ReplaceAll(cond, "workspace", "e.workspace")+` ORDER BY a.alias`, args...)
	if err != nil {
		return nil, err
	}
	for arows.Next() {
		var id, a string
		if err := arows.Scan(&id, &a); err != nil {
			arows.Close()
			return nil, err
		}
		if e := g.Entities[id]; e != nil {
			e.Aliases = append(e.Aliases, a)
		}
	}
	arows.Close()

	statuses := []string{"'approved'"}
	if opt.IncludeProposed {
		statuses = append(statuses, "'proposed'")
	}
	if opt.IncludeRejected {
		statuses = append(statuses, "'rejected'", "'retracted'")
	}
	fq := `SELECT ` + factCols + ` FROM graph_facts WHERE status IN (` + strings.Join(statuses, ",") + `) AND ` + cond
	if !opt.IncludeInferred {
		fq += " AND inferred = 0"
	}
	frows, err := s.db.QueryContext(ctx, fq+" ORDER BY inferred, created_at, id", args...)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var inferred []*GraphFact
	for frows.Next() {
		f, err := scanFact(frows)
		if err != nil {
			frows.Close()
			return nil, err
		}
		if g.Entities[f.Subject] == nil || (f.Object != "" && g.Entities[f.Object] == nil) {
			continue
		}
		if !opt.IncludeExpired && f.Expired(now) {
			continue
		}
		if f.Inferred {
			inferred = append(inferred, f)
			continue
		}
		g.add(f)
	}
	frows.Close()
	// An inferred fact is shown only when every premise is visible to this
	// caller, so inference cannot reveal facts about hidden entities.
	// Premises of inferred facts always precede them (see RunInference).
	for changed := true; changed; {
		changed = false
		for i, f := range inferred {
			if f == nil {
				continue
			}
			ok := true
			for _, j := range f.Justification {
				if g.byID[j] == nil {
					ok = false
					break
				}
			}
			if ok {
				g.add(f)
				inferred[i] = nil
				changed = true
			}
		}
	}
	return g, nil
}

func (g *GraphView) add(f *GraphFact) {
	g.Facts = append(g.Facts, f)
	g.byID[f.ID] = f
	g.out[f.Subject] = append(g.out[f.Subject], f)
	if f.Object != "" {
		g.in[f.Object] = append(g.in[f.Object], f)
	}
}

// SearchEntities finds visible entities by label, alias, description, or key.
func (g *GraphView) SearchEntities(query string, classes []string, limit int) []EntityHit {
	terms := ExtractTerms(query)
	qn := NormalizeLabel(query)
	var hits []EntityHit
	for _, e := range g.Entities {
		if len(classes) > 0 && !slices.Contains(classes, e.Class) {
			continue
		}
		score := 0.0
		var matched []string
		names := append([]string{e.Label, e.LabelJA}, e.Aliases...)
		for _, n := range names {
			if qn != "" && NormalizeLabel(n) == qn {
				score += 10
				matched = append(matched, n)
				break
			}
		}
		hay := strings.ToLower(strings.Join(append(names, e.Description, e.Key), " "))
		for _, t := range terms {
			if strings.Contains(hay, strings.ToLower(t.Text)) {
				score += t.Weight
				matched = append(matched, t.Text)
			}
		}
		if score == 0 && query != "" {
			continue
		}
		hits = append(hits, EntityHit{Entity: e, Score: score, MatchedTerms: dedupe(matched), Degree: len(g.out[e.ID]) + len(g.in[e.ID])})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Degree != hits[j].Degree {
			return hits[i].Degree > hits[j].Degree
		}
		return hits[i].Entity.ID < hits[j].Entity.ID
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func dedupe(s []string) []string {
	var out []string
	for _, v := range s {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// EntityHit is a search result.
type EntityHit struct {
	Entity       *GraphEntity `json:"entity"`
	Score        float64      `json:"score"`
	MatchedTerms []string     `json:"matched_terms,omitempty"`
	Degree       int          `json:"degree"`
}

// Edge is one traversal step.
type Edge struct {
	FactID    string `json:"fact_id"`
	From      string `json:"from"`
	Predicate string `json:"predicate"`
	To        string `json:"to"`
	Inverse   bool   `json:"inverse,omitempty"` // traversed object -> subject
	Inferred  bool   `json:"inferred,omitempty"`
	Status    string `json:"status"`
}

// TraverseOptions bounds a traversal.
type TraverseOptions struct {
	Depth      int      // max hops (1..4)
	Predicates []string // empty = all
	Direction  string   // out | in | both
	Limit      int      // max edges returned
}

func (o *TraverseOptions) normalize() {
	if o.Depth <= 0 {
		o.Depth = 1
	}
	if o.Depth > 4 {
		o.Depth = 4
	}
	if o.Direction == "" {
		o.Direction = "both"
	}
	if o.Limit <= 0 || o.Limit > 500 {
		o.Limit = 100
	}
}

func (g *GraphView) steps(id string, o TraverseOptions) []Edge {
	var out []Edge
	if o.Direction != "in" {
		for _, f := range g.out[id] {
			if f.Object == "" || (len(o.Predicates) > 0 && !slices.Contains(o.Predicates, f.Predicate)) {
				continue
			}
			out = append(out, Edge{FactID: f.ID, From: id, Predicate: f.Predicate, To: f.Object, Inferred: f.Inferred, Status: f.Status})
		}
	}
	if o.Direction != "out" {
		for _, f := range g.in[id] {
			if len(o.Predicates) > 0 && !slices.Contains(o.Predicates, f.Predicate) {
				continue
			}
			out = append(out, Edge{FactID: f.ID, From: id, Predicate: f.Predicate, To: f.Subject, Inverse: true, Inferred: f.Inferred, Status: f.Status})
		}
	}
	return out
}

// Neighbors returns edges reachable from id within the bounds (breadth-first,
// each node expanded once, so cycles terminate). truncated reports a hit limit.
func (g *GraphView) Neighbors(id string, o TraverseOptions) (edges []Edge, truncated bool) {
	o.normalize()
	seen := map[string]bool{id: true}
	frontier := []string{id}
	for d := 0; d < o.Depth && len(frontier) > 0; d++ {
		var next []string
		for _, n := range frontier {
			for _, e := range g.steps(n, o) {
				if len(edges) >= o.Limit {
					return edges, true
				}
				edges = append(edges, e)
				if !seen[e.To] {
					seen[e.To] = true
					next = append(next, e.To)
				}
			}
		}
		frontier = next
	}
	return edges, false
}

// FindPath returns the shortest path (fewest hops) from a to b, up to maxDepth hops.
func (g *GraphView) FindPath(a, b string, o TraverseOptions) []Edge {
	if o.Depth <= 0 {
		o.Depth = 4
	}
	if o.Depth > 6 {
		o.Depth = 6
	}
	if o.Direction == "" {
		o.Direction = "both"
	}
	prev := map[string]Edge{}
	seen := map[string]bool{a: true}
	frontier := []string{a}
	for d := 0; d < o.Depth && len(frontier) > 0; d++ {
		var next []string
		for _, n := range frontier {
			for _, e := range g.steps(n, o) {
				if seen[e.To] {
					continue
				}
				seen[e.To] = true
				prev[e.To] = e
				if e.To == b {
					var path []Edge
					for cur := b; cur != a; cur = prev[cur].From {
						path = append([]Edge{prev[cur]}, path...)
					}
					return path
				}
				next = append(next, e.To)
			}
		}
		frontier = next
		if len(seen) > 20000 {
			break
		}
	}
	return nil
}

// Pattern is a triple pattern; terms starting with '?' are variables.
type Pattern struct {
	S string `json:"s"`
	P string `json:"p"`
	O string `json:"o"`
}

// Query evaluates a conjunction of triple patterns (a basic graph pattern)
// over the visible graph. It is a small subset of what SPARQL can express:
// no OPTIONAL, UNION, FILTER, or property paths.
func (g *GraphView) Query(patterns []Pattern, limit int) ([]map[string]string, bool, error) {
	if len(patterns) == 0 || len(patterns) > 6 {
		return nil, false, fmt.Errorf("give 1 to 6 patterns")
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	isVar := func(t string) bool { return strings.HasPrefix(t, "?") }
	for _, p := range patterns {
		if isVar(p.P) {
			continue
		}
		if p.P == "" || p.S == "" || p.O == "" {
			return nil, false, fmt.Errorf("every pattern needs s, p, and o")
		}
	}
	results := []map[string]string{{}}
	const maxIntermediate = 20000
	for _, p := range patterns {
		var next []map[string]string
		for _, b := range results {
			bind := func(t string) string {
				if isVar(t) {
					return b[t]
				}
				return t
			}
			s, pr, o := bind(p.S), bind(p.P), bind(p.O)
			var cands []*GraphFact
			switch {
			case s != "":
				cands = g.out[s]
			case o != "" && !strings.HasPrefix(o, "\""):
				cands = g.in[o]
			default:
				cands = g.Facts
			}
			for _, f := range cands {
				obj := f.Object
				if f.Literal != nil {
					obj = `"` + *f.Literal + `"`
				}
				if (s != "" && f.Subject != s) || (pr != "" && f.Predicate != pr) || (o != "" && obj != o) {
					continue
				}
				nb := make(map[string]string, len(b)+3)
				for k, v := range b {
					nb[k] = v
				}
				ok := true
				for _, pair := range [][2]string{{p.S, f.Subject}, {p.P, f.Predicate}, {p.O, obj}} {
					if isVar(pair[0]) {
						if v, has := nb[pair[0]]; has && v != pair[1] {
							ok = false
						}
						nb[pair[0]] = pair[1]
					}
				}
				if ok {
					next = append(next, nb)
				}
				if len(next) > maxIntermediate {
					return nil, false, fmt.Errorf("query too broad (over %d intermediate results); bind more terms", maxIntermediate)
				}
			}
		}
		results = next
		if len(results) == 0 {
			break
		}
	}
	truncated := false
	if len(results) > limit {
		results, truncated = results[:limit], true
	}
	return results, truncated, nil
}

// Explanation is a derivation tree for a fact.
type Explanation struct {
	Fact     *GraphFact     `json:"fact"`
	Rule     string         `json:"rule,omitempty"`
	Premises []*Explanation `json:"premises,omitempty"`
	Note     string         `json:"note,omitempty"`
}

// Explain builds the derivation tree of a visible fact (depth-bounded).
func (g *GraphView) Explain(id string) *Explanation {
	var walk func(id string, depth int, seen map[string]bool) *Explanation
	walk = func(id string, depth int, seen map[string]bool) *Explanation {
		f := g.byID[id]
		if f == nil {
			return &Explanation{Note: "premise not visible"}
		}
		ex := &Explanation{Fact: f}
		if !f.Inferred {
			ex.Note = "explicit fact"
			return ex
		}
		ex.Rule = f.Rule
		if depth >= 12 || seen[id] {
			ex.Note = "derivation truncated"
			return ex
		}
		seen[id] = true
		for _, j := range f.Justification {
			ex.Premises = append(ex.Premises, walk(j, depth+1, seen))
		}
		delete(seen, id)
		return ex
	}
	if g.byID[id] == nil {
		return nil
	}
	return walk(id, 0, map[string]bool{})
}
