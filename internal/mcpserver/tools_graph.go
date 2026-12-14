package mcpserver

// Knowledge graph tools. Every read builds a GraphView restricted to the
// caller's workspaces and projects, so traversal, inference, search
// candidates, and counts never include hidden data. Graph relations are
// informational: they never grant or deny an action (see context_resolve
// and policy_resolve for explicit policy evaluation).

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// EntitySummary is a compact entity for tool results.
type EntitySummary struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	LabelJA string   `json:"label_ja,omitempty"`
	Class   string   `json:"class"`
	Status  string   `json:"status"`
	Aliases []string `json:"aliases,omitempty"`
	Ref     string   `json:"ref,omitempty"` // skill://, wiki://, experience: ...
}

// FactSummary is a compact fact for tool results.
type FactSummary struct {
	ID           string `json:"id"`
	Subject      string `json:"subject"`
	SubjectLabel string `json:"subject_label"`
	Predicate    string `json:"predicate"`
	Object       string `json:"object,omitempty"`
	ObjectLabel  string `json:"object_label,omitempty"`
	Literal      string `json:"literal,omitempty"`
	Status       string `json:"status"`
	Verification string `json:"verification"`
	Inferred     bool   `json:"inferred,omitempty"`
	Rule         string `json:"rule,omitempty"`
	Source       string `json:"source,omitempty"`
	Conditions   string `json:"conditions,omitempty"`
}

func refURI(e *store.GraphEntity) string {
	switch e.RefKind {
	case "skill":
		return "skill-id:" + e.RefID
	case "wiki":
		return wikiURI(e.Workspace, e.RefID)
	case "experience":
		return "experience:" + e.RefID
	case "project":
		return "project:" + e.RefID
	case "mcp_server", "mcp_tool":
		return "mcp:" + e.RefID
	}
	return ""
}

func summarizeEntity(e *store.GraphEntity) EntitySummary {
	return EntitySummary{ID: e.ID, Label: e.Label, LabelJA: e.LabelJA, Class: e.Class, Status: e.Status, Aliases: e.Aliases, Ref: refURI(e)}
}

func summarizeFact(g *store.GraphView, f *store.GraphFact) FactSummary {
	fs := FactSummary{ID: f.ID, Subject: f.Subject, Predicate: f.Predicate, Object: f.Object, Status: f.Status, Verification: f.Verification, Inferred: f.Inferred, Rule: f.Rule}
	if e := g.Entities[f.Subject]; e != nil {
		fs.SubjectLabel = e.Label
	}
	if e := g.Entities[f.Object]; e != nil {
		fs.ObjectLabel = e.Label
	}
	if f.Literal != nil {
		fs.Literal = *f.Literal
	}
	if f.SourceKind != "" {
		fs.Source = f.SourceKind
		if f.SourceID != "" {
			fs.Source += ":" + f.SourceID
		}
		if f.SourceVersion != "" {
			fs.Source += "@" + f.SourceVersion
		}
	}
	var conds []string
	for k, v := range f.Conditions {
		conds = append(conds, k+"="+v)
	}
	conds = append(conds, f.SoftwareVersions...)
	conds = append(conds, f.Hardware...)
	fs.Conditions = strings.Join(conds, ", ")
	return fs
}

// GraphSearchInput searches entities.
type GraphSearchInput struct {
	Query           string   `json:"query" jsonschema:"Name, synonym, or description (Japanese or English)"`
	Workspace       string   `json:"workspace,omitempty" jsonschema:"Workspace (default: all you can read)"`
	Classes         []string `json:"classes,omitempty" jsonschema:"Only these classes (subclasses included), e.g. swo:Technology"`
	IncludeProposed bool     `json:"include_proposed,omitempty" jsonschema:"Include unreviewed entities"`
	Limit           int      `json:"limit,omitempty" jsonschema:"Maximum results (default 10, max 50)"`
}

// GraphSearchHit is one search result.
type GraphSearchHit struct {
	EntitySummary
	Score        float64  `json:"score"`
	MatchedTerms []string `json:"matched_terms,omitempty"`
	Degree       int      `json:"degree"`
}

// GraphSearchOutput lists entities.
type GraphSearchOutput struct {
	Entities []GraphSearchHit `json:"entities"`
}

// GraphEntityInput names an entity.
type GraphEntityInput struct {
	EntityID        string `json:"entity_id" jsonschema:"Entity ID, e.g. default:framework/gstreamer"`
	IncludeProposed bool   `json:"include_proposed,omitempty" jsonschema:"Include unreviewed facts"`
	Limit           int    `json:"limit,omitempty" jsonschema:"Maximum facts per direction (default 50)"`
}

// GraphEntityOutput is an entity with its facts.
type GraphEntityOutput struct {
	Entity       store.GraphEntity `json:"entity"`
	Outgoing     []FactSummary     `json:"outgoing"`
	Incoming     []FactSummary     `json:"incoming"`
	Truncated    bool              `json:"truncated,omitempty"`
	Superclasses []string          `json:"class_ancestors,omitempty"`
}

// GraphNeighborsInput bounds a traversal.
type GraphNeighborsInput struct {
	EntityID        string   `json:"entity_id" jsonschema:"Start entity"`
	Depth           int      `json:"depth,omitempty" jsonschema:"Hops (default 1, max 4)"`
	Predicates      []string `json:"predicates,omitempty" jsonschema:"Only these properties, e.g. [swo:dependsOn]"`
	Direction       string   `json:"direction,omitempty" jsonschema:"out, in, or both (default)"`
	IncludeInferred *bool    `json:"include_inferred,omitempty" jsonschema:"Include inferred facts (default true)"`
	IncludeProposed bool     `json:"include_proposed,omitempty" jsonschema:"Include unreviewed facts"`
	Limit           int      `json:"limit,omitempty" jsonschema:"Maximum edges (default 100, max 500)"`
}

// GraphEdge is an edge in a traversal result.
type GraphEdge struct {
	store.Edge
	FromLabel string `json:"from_label"`
	ToLabel   string `json:"to_label"`
}

// GraphNeighborsOutput lists edges and the entities they touch.
type GraphNeighborsOutput struct {
	Edges     []GraphEdge              `json:"edges"`
	Entities  map[string]EntitySummary `json:"entities"`
	Truncated bool                     `json:"truncated,omitempty"`
}

// GraphFindPathInput names two entities.
type GraphFindPathInput struct {
	From            string   `json:"from" jsonschema:"Start entity ID"`
	To              string   `json:"to" jsonschema:"Target entity ID"`
	MaxDepth        int      `json:"max_depth,omitempty" jsonschema:"Maximum hops (default 4, max 6)"`
	Predicates      []string `json:"predicates,omitempty" jsonschema:"Only these properties"`
	Direction       string   `json:"direction,omitempty" jsonschema:"out, in, or both (default)"`
	IncludeInferred bool     `json:"include_inferred,omitempty" jsonschema:"Allow inferred facts in the path"`
}

// GraphFindPathOutput is the shortest path.
type GraphFindPathOutput struct {
	Found bool        `json:"found"`
	Path  []GraphEdge `json:"path"`
}

// GraphQueryInput is a basic graph pattern query.
type GraphQueryInput struct {
	Workspace       string          `json:"workspace,omitempty" jsonschema:"Workspace (default: all you can read)"`
	Patterns        []store.Pattern `json:"patterns" jsonschema:"1-6 triple patterns {s, p, o}; terms starting with ? are variables. Entities by ID, properties by CURIE, literals as \"text\""`
	IncludeInferred bool            `json:"include_inferred,omitempty" jsonschema:"Match inferred facts too"`
	Limit           int             `json:"limit,omitempty" jsonschema:"Maximum rows (default 100, max 500)"`
}

// GraphQueryOutput lists variable bindings.
type GraphQueryOutput struct {
	Rows      []map[string]string `json:"rows"`
	Labels    map[string]string   `json:"labels"`
	Truncated bool                `json:"truncated,omitempty"`
	Notice    string              `json:"notice"`
}

// GraphProposeFactsInput proposes facts.
type GraphProposeFactsInput struct {
	Workspace string            `json:"workspace,omitempty" jsonschema:"Workspace (defaults to the project's or your default)"`
	Project   string            `json:"project,omitempty" jsonschema:"Project, to resolve the workspace"`
	Facts     []store.FactInput `json:"facts" jsonschema:"Facts: subject {id | label, class, label_ja, aliases, description, project}, predicate (CURIE), object {...} or literal, plus provenance: source_kind, source_id, source_version, evidence, conditions, software_versions, hardware, valid_from, valid_to"`
}

// GraphProposeFactsOutput reports results per fact.
type GraphProposeFactsOutput struct {
	Result *store.ProposeResult `json:"result"`
	Next   string               `json:"next"`
}

// GraphReviewFactsInput reviews facts or entities.
type GraphReviewFactsInput struct {
	FactIDs      []string `json:"fact_ids,omitempty" jsonschema:"Facts (one workspace)"`
	EntityIDs    []string `json:"entity_ids,omitempty" jsonschema:"Proposed entities to approve or reject"`
	Decision     string   `json:"decision" jsonschema:"approve, reject, or retract (approved facts only)"`
	Verification string   `json:"verification,omitempty" jsonschema:"unverified, verified, or disputed"`
}

// GraphReviewFactsOutput reports the change.
type GraphReviewFactsOutput struct {
	Workspace string `json:"workspace,omitempty"`
	Facts     int    `json:"facts"`
	Entities  int    `json:"entities"`
}

// GraphExplainInput names a fact.
type GraphExplainInput struct {
	FactID string `json:"fact_id" jsonschema:"Fact ID (explicit or inferred)"`
}

// ExplainStep is one node of a derivation tree, flattened depth-first.
type ExplainStep struct {
	Depth      int          `json:"depth"`
	Fact       *FactSummary `json:"fact,omitempty"`
	Rule       string       `json:"rule,omitempty"`
	Premises   []string     `json:"premise_fact_ids,omitempty"`
	Evidence   string       `json:"evidence,omitempty"`
	ReviewedBy string       `json:"reviewed_by,omitempty"`
	Note       string       `json:"note,omitempty"`
}

// GraphExplainOutput is the derivation.
type GraphExplainOutput struct {
	Steps   []ExplainStep `json:"steps"`
	Summary []string      `json:"summary"`
}

func flattenExplanation(g *store.GraphView, ex *store.Explanation, depth int, out *[]ExplainStep) {
	if ex == nil || len(*out) >= 100 {
		return
	}
	st := ExplainStep{Depth: depth, Rule: ex.Rule, Note: ex.Note}
	if ex.Fact != nil {
		fs := summarizeFact(g, ex.Fact)
		st.Fact = &fs
		st.Evidence = ex.Fact.Evidence
		st.ReviewedBy = ex.Fact.ReviewedBy
		st.Premises = ex.Fact.Justification
	}
	*out = append(*out, st)
	for _, p := range ex.Premises {
		flattenExplanation(g, p, depth+1, out)
	}
}

// GraphExportInput selects what to export.
type GraphExportInput struct {
	Workspace         string `json:"workspace" jsonschema:"Workspace to export"`
	IncludeProvenance bool   `json:"include_provenance,omitempty" jsonschema:"Add reified statements with PROV-O provenance"`
	IncludeInferred   bool   `json:"include_inferred,omitempty" jsonschema:"Add inferred facts (as reified statements; needs include_provenance)"`
	IncludeProposed   bool   `json:"include_proposed,omitempty" jsonschema:"Add unreviewed facts (as reified statements; needs include_provenance)"`
}

// GraphExportOutput is Turtle.
type GraphExportOutput struct {
	Turtle    string `json:"turtle"`
	Entities  int    `json:"entities"`
	Facts     int    `json:"facts"`
	Truncated bool   `json:"truncated,omitempty"`
}

// GraphImportInput is Turtle to import as proposals.
type GraphImportInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Target workspace"`
	Turtle    string `json:"turtle" jsonschema:"RDF Turtle (supported subset: prefixes, IRIs, prefixed names, literals, ';' and ','; no [ ] or ( ) )"`
}

// GraphSyncInput selects a workspace.
type GraphSyncInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Workspace (default: every workspace where you are editor)"`
}

// GraphSyncOutput reports the sync.
type GraphSyncOutput struct {
	Results []store.SyncResult `json:"results"`
}

func (s *Server) registerGraphTools() {
	addTool(s, auth.CapRead, &mcp.Tool{Name: "graph_search",
		Description: "Search knowledge-graph entities (technologies, skills, wiki articles, tools, failures, ...) by name, synonym, or description, across categories."}, s.handleGraphSearch)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "graph_get_entity",
		Description: "Get an entity with its outgoing and incoming facts, each with status, verification, source, and conditions."}, s.handleGraphGetEntity)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "graph_get_neighbors",
		Description: "Traverse relations from an entity (bounded depth and size; cycles are safe)."}, s.handleGraphNeighbors)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "graph_find_path",
		Description: "Find the shortest relation path between two entities."}, s.handleGraphFindPath)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "graph_query",
		Description: "Query with triple patterns (a basic graph pattern, a small subset of SPARQL: no OPTIONAL/UNION/FILTER)."}, s.handleGraphQuery)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "graph_explain",
		Description: "Explain a fact: its source and provenance, or for an inferred fact the rule and the premises it was derived from."}, s.handleGraphExplain)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "graph_export",
		Description: "Export a workspace's graph as RDF Turtle (approved facts as triples; provenance, inferred, and proposed facts as reified statements)."}, s.handleGraphExport)
	addTool(s, auth.CapContribute, &mcp.Tool{Name: "graph_propose_facts",
		Description: "Propose facts extracted from sources. Entities are reused by ID, synonym, or label before new ones are created. Facts violating the ontology are rejected with reasons; duplicates return the existing fact. Proposals need review."}, s.handleGraphProposeFacts)
	addTool(s, auth.CapContribute, &mcp.Tool{Name: "graph_import",
		Description: "Import RDF Turtle as fact proposals (terms matched by IRI against the ontology; unknown terms are reported)."}, s.handleGraphImport)
	addTool(s, auth.CapReview, &mcp.Tool{Name: "graph_review_facts",
		Description: "Approve, reject, or retract proposed facts and entities in a workspace (reviewer). Inferences are recomputed. You cannot approve your own facts (except admin)."}, s.handleGraphReviewFacts)
	addTool(s, auth.CapEdit, &mcp.Tool{Name: "graph_sync",
		Description: "Rebuild the system part of the graph from skills, relations, tool bindings, wiki articles, and experiences, then recompute inferences."}, s.handleGraphSync)
}

func (s *Server) readGraph(ctx context.Context, p *auth.Principal, workspace string, opt store.GraphLoadOptions) (*store.GraphView, error) {
	if workspace != "" && !s.allowed(ctx, p, auth.CapRead, workspace, "") {
		return nil, fmt.Errorf("workspace %s: %w", workspace, errNotFound)
	}
	return s.store.LoadGraph(ctx, s.acl(ctx, p, auth.CapRead), workspace, opt)
}

func (s *Server) handleGraphSearch(ctx context.Context, _ *mcp.CallToolRequest, in GraphSearchInput) (*mcp.CallToolResult, GraphSearchOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, GraphSearchOutput{}, err
	}
	g, err := s.readGraph(ctx, p, in.Workspace, store.GraphLoadOptions{IncludeProposed: in.IncludeProposed})
	if err != nil {
		return nil, GraphSearchOutput{}, err
	}
	var classes []string
	if len(in.Classes) > 0 {
		schema, err := s.store.LoadSchema(ctx)
		if err != nil {
			return nil, GraphSearchOutput{}, err
		}
		for _, c := range in.Classes {
			classes = append(classes, schema.Descendants(c)...)
		}
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	out := GraphSearchOutput{Entities: []GraphSearchHit{}}
	for _, h := range g.SearchEntities(in.Query, classes, limit) {
		out.Entities = append(out.Entities, GraphSearchHit{EntitySummary: summarizeEntity(h.Entity), Score: h.Score, MatchedTerms: h.MatchedTerms, Degree: h.Degree})
	}
	return nil, out, nil
}

// entityGraph loads the view of an entity's workspace and returns the entity (following merges).
func (s *Server) entityGraph(ctx context.Context, p *auth.Principal, id string, opt store.GraphLoadOptions) (*store.GraphView, *store.GraphEntity, error) {
	e, err := s.store.GetEntity(ctx, id, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, nil, fmt.Errorf("entity %s: %w", id, errNotFound)
	}
	opt.IncludeProposedEntities = e.Status == store.GraphProposed
	g, err := s.store.LoadGraph(ctx, s.acl(ctx, p, auth.CapRead), e.Workspace, opt)
	if err != nil {
		return nil, nil, err
	}
	if g.Entities[e.ID] == nil {
		return nil, nil, fmt.Errorf("entity %s: %w", id, errNotFound)
	}
	return g, g.Entities[e.ID], nil
}

func (s *Server) handleGraphGetEntity(ctx context.Context, _ *mcp.CallToolRequest, in GraphEntityInput) (*mcp.CallToolResult, GraphEntityOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, GraphEntityOutput{}, err
	}
	g, e, err := s.entityGraph(ctx, p, in.EntityID, store.GraphLoadOptions{IncludeProposed: in.IncludeProposed, IncludeInferred: true})
	if err != nil {
		return nil, GraphEntityOutput{}, err
	}
	limit := in.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := GraphEntityOutput{Entity: *e, Outgoing: []FactSummary{}, Incoming: []FactSummary{}}
	for _, f := range g.Out(e.ID) {
		if len(out.Outgoing) >= limit {
			out.Truncated = true
			break
		}
		out.Outgoing = append(out.Outgoing, summarizeFact(g, f))
	}
	for _, f := range g.In(e.ID) {
		if len(out.Incoming) >= limit {
			out.Truncated = true
			break
		}
		out.Incoming = append(out.Incoming, summarizeFact(g, f))
	}
	if schema, err := s.store.LoadSchema(ctx); err == nil {
		out.Superclasses = schema.Ancestors(e.Class)[1:]
	}
	return nil, out, nil
}

func edgesWithLabels(g *store.GraphView, edges []store.Edge) []GraphEdge {
	out := make([]GraphEdge, 0, len(edges))
	for _, e := range edges {
		ge := GraphEdge{Edge: e}
		if x := g.Entities[e.From]; x != nil {
			ge.FromLabel = x.Label
		}
		if x := g.Entities[e.To]; x != nil {
			ge.ToLabel = x.Label
		}
		out = append(out, ge)
	}
	return out
}

func (s *Server) handleGraphNeighbors(ctx context.Context, _ *mcp.CallToolRequest, in GraphNeighborsInput) (*mcp.CallToolResult, GraphNeighborsOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, GraphNeighborsOutput{}, err
	}
	inferred := in.IncludeInferred == nil || *in.IncludeInferred
	g, e, err := s.entityGraph(ctx, p, in.EntityID, store.GraphLoadOptions{IncludeProposed: in.IncludeProposed, IncludeInferred: inferred})
	if err != nil {
		return nil, GraphNeighborsOutput{}, err
	}
	edges, trunc := g.Neighbors(e.ID, store.TraverseOptions{Depth: in.Depth, Predicates: in.Predicates, Direction: in.Direction, Limit: in.Limit})
	out := GraphNeighborsOutput{Edges: edgesWithLabels(g, edges), Entities: map[string]EntitySummary{e.ID: summarizeEntity(e)}, Truncated: trunc}
	for _, ed := range edges {
		if x := g.Entities[ed.To]; x != nil {
			out.Entities[x.ID] = summarizeEntity(x)
		}
	}
	return nil, out, nil
}

func (s *Server) handleGraphFindPath(ctx context.Context, _ *mcp.CallToolRequest, in GraphFindPathInput) (*mcp.CallToolResult, GraphFindPathOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, GraphFindPathOutput{}, err
	}
	g, a, err := s.entityGraph(ctx, p, in.From, store.GraphLoadOptions{IncludeInferred: in.IncludeInferred})
	if err != nil {
		return nil, GraphFindPathOutput{}, err
	}
	b, err := s.store.GetEntity(ctx, in.To, s.acl(ctx, p, auth.CapRead))
	if err != nil || g.Entities[b.ID] == nil {
		return nil, GraphFindPathOutput{}, fmt.Errorf("entity %s: %w", in.To, errNotFound)
	}
	path := g.FindPath(a.ID, b.ID, store.TraverseOptions{Depth: in.MaxDepth, Predicates: in.Predicates, Direction: in.Direction})
	return nil, GraphFindPathOutput{Found: path != nil, Path: edgesWithLabels(g, path)}, nil
}

func (s *Server) handleGraphQuery(ctx context.Context, _ *mcp.CallToolRequest, in GraphQueryInput) (*mcp.CallToolResult, GraphQueryOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, GraphQueryOutput{}, err
	}
	g, err := s.readGraph(ctx, p, in.Workspace, store.GraphLoadOptions{IncludeInferred: in.IncludeInferred})
	if err != nil {
		return nil, GraphQueryOutput{}, err
	}
	rows, trunc, err := g.Query(in.Patterns, in.Limit)
	if err != nil {
		return nil, GraphQueryOutput{}, err
	}
	labels := map[string]string{}
	for _, r := range rows {
		for _, v := range r {
			if e := g.Entities[v]; e != nil {
				labels[v] = e.Label
			}
		}
	}
	return nil, GraphQueryOutput{Rows: nonNil(rows), Labels: labels, Truncated: trunc,
		Notice: "Basic graph patterns over approved (and optionally inferred) facts you can see. Not a SPARQL endpoint."}, nil
}

func explainSummary(g *store.GraphView, ex *store.Explanation, depth int, out *[]string) {
	if ex == nil || len(*out) > 50 {
		return
	}
	indent := strings.Repeat("  ", depth)
	if ex.Fact == nil {
		*out = append(*out, indent+"(premise not visible)")
		return
	}
	fs := summarizeFact(g, ex.Fact)
	obj := fs.ObjectLabel
	if fs.Literal != "" {
		obj = fmt.Sprintf("%q", fs.Literal)
	}
	line := fmt.Sprintf("%s%s %s %s", indent, fs.SubjectLabel, fs.Predicate, obj)
	if ex.Fact.Inferred {
		line += " [inferred by " + ex.Rule + "]"
	} else {
		line += fmt.Sprintf(" [%s, %s", fs.Status, fs.Verification)
		if fs.Source != "" {
			line += ", source " + fs.Source
		}
		line += "]"
	}
	*out = append(*out, line)
	for _, pr := range ex.Premises {
		explainSummary(g, pr, depth+1, out)
	}
}

func (s *Server) handleGraphExplain(ctx context.Context, _ *mcp.CallToolRequest, in GraphExplainInput) (*mcp.CallToolResult, GraphExplainOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, GraphExplainOutput{}, err
	}
	f, err := s.store.GetFact(ctx, in.FactID, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, GraphExplainOutput{}, fmt.Errorf("fact %s: %w", in.FactID, errNotFound)
	}
	g, err := s.store.LoadGraph(ctx, s.acl(ctx, p, auth.CapRead), f.Workspace, store.GraphLoadOptions{IncludeInferred: true, IncludeProposed: true, IncludeExpired: true, IncludeRejected: true})
	if err != nil {
		return nil, GraphExplainOutput{}, err
	}
	ex := g.Explain(f.ID)
	if ex == nil {
		return nil, GraphExplainOutput{}, fmt.Errorf("fact %s: %w", in.FactID, errNotFound)
	}
	out := GraphExplainOutput{Steps: []ExplainStep{}}
	flattenExplanation(g, ex, 0, &out.Steps)
	explainSummary(g, ex, 0, &out.Summary)
	return nil, out, nil
}

func (s *Server) handleGraphExport(ctx context.Context, _ *mcp.CallToolRequest, in GraphExportInput) (*mcp.CallToolResult, GraphExportOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, GraphExportOutput{}, err
	}
	if in.Workspace == "" {
		return nil, GraphExportOutput{}, errors.New("workspace is required")
	}
	g, err := s.readGraph(ctx, p, in.Workspace, store.GraphLoadOptions{IncludeInferred: in.IncludeInferred, IncludeProposed: in.IncludeProposed})
	if err != nil {
		return nil, GraphExportOutput{}, err
	}
	schema, err := s.store.LoadSchema(ctx)
	if err != nil {
		return nil, GraphExportOutput{}, err
	}
	ttl := store.ExportTurtle(store.GraphTriples(schema, g, store.GraphExportOptions{IncludeProvenance: in.IncludeProvenance, IncludeInferred: in.IncludeInferred}),
		map[string]string{"ent": store.EntityNamespace(in.Workspace)})
	out := GraphExportOutput{Turtle: ttl, Entities: len(g.Entities), Facts: len(g.Facts)}
	if len(ttl) > maxTurtleOutput {
		out.Turtle = ttl[:strings.LastIndex(ttl[:maxTurtleOutput], "\n\n")+1]
		out.Truncated = true
	}
	return nil, out, nil
}

func (s *Server) handleGraphProposeFacts(ctx context.Context, _ *mcp.CallToolRequest, in GraphProposeFactsInput) (*mcp.CallToolResult, GraphProposeFactsOutput, error) {
	p, err := requireAny(ctx, auth.CapContribute)
	if err != nil {
		return nil, GraphProposeFactsOutput{}, err
	}
	ws, err := s.resolveWorkspace(ctx, p, in.Workspace, in.Project)
	if err != nil {
		return nil, GraphProposeFactsOutput{}, err
	}
	if !s.allowed(ctx, p, auth.CapContribute, ws, "") {
		return nil, GraphProposeFactsOutput{}, permissionDenied(auth.CapContribute)
	}
	for _, f := range in.Facts {
		for _, r := range []*store.EntityRef{&f.Subject, f.Object} {
			if r != nil && r.Project != "" && !s.allowed(ctx, p, auth.CapContribute, ws, r.Project) {
				return nil, GraphProposeFactsOutput{}, permissionDenied(auth.CapContribute)
			}
		}
	}
	res, err := s.store.ProposeFacts(ctx, ws, in.Facts, p.Name, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, GraphProposeFactsOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "graph_propose_facts", "workspace", ws, "ok", map[string]int{"facts": len(in.Facts)})
	return nil, GraphProposeFactsOutput{Result: res, Next: "Created facts are proposals: a reviewer approves them with graph_review_facts. Fix rejected facts using the reasons, or propose missing terms with ontology_propose."}, nil
}

func (s *Server) handleGraphImport(ctx context.Context, _ *mcp.CallToolRequest, in GraphImportInput) (*mcp.CallToolResult, store.ImportReport, error) {
	p, err := requireAny(ctx, auth.CapContribute)
	if err != nil {
		return nil, store.ImportReport{}, err
	}
	ws, err := s.resolveWorkspace(ctx, p, in.Workspace, "")
	if err != nil {
		return nil, store.ImportReport{}, err
	}
	if !s.allowed(ctx, p, auth.CapContribute, ws, "") {
		return nil, store.ImportReport{}, permissionDenied(auth.CapContribute)
	}
	rep, err := s.store.ImportGraphTurtle(ctx, ws, in.Turtle, p.Name, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, store.ImportReport{}, err
	}
	if len(rep.Skipped) > 100 {
		rep.Skipped = append(rep.Skipped[:100], fmt.Sprintf("... %d more", len(rep.Skipped)-100))
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "graph_import", "workspace", ws, "ok", map[string]int{"triples": rep.Triples})
	return nil, *rep, nil
}

func (s *Server) handleGraphReviewFacts(ctx context.Context, _ *mcp.CallToolRequest, in GraphReviewFactsInput) (*mcp.CallToolResult, GraphReviewFactsOutput, error) {
	p, err := requireAny(ctx, auth.CapReview)
	if err != nil {
		return nil, GraphReviewFactsOutput{}, err
	}
	if len(in.FactIDs) == 0 && len(in.EntityIDs) == 0 {
		return nil, GraphReviewFactsOutput{}, errors.New("fact_ids or entity_ids is required")
	}
	admin := p.Can(auth.CapAdmin, "*", "")
	readACL := s.acl(ctx, p, auth.CapRead)
	for _, id := range in.FactIDs {
		f, err := s.store.GetFact(ctx, id, readACL)
		if err != nil {
			return nil, GraphReviewFactsOutput{}, fmt.Errorf("fact %s: %w", id, errNotFound)
		}
		if !s.allowed(ctx, p, auth.CapReview, f.Workspace, "") {
			return nil, GraphReviewFactsOutput{}, permissionDenied(auth.CapReview)
		}
		if f.CreatedBy == p.Name && !admin && in.Decision == "approve" {
			return nil, GraphReviewFactsOutput{}, fmt.Errorf("fact %s was proposed by you; ask another reviewer", id)
		}
	}
	for _, id := range in.EntityIDs {
		e, err := s.store.GetEntity(ctx, id, readACL)
		if err != nil || e.ID != id {
			return nil, GraphReviewFactsOutput{}, fmt.Errorf("entity %s: %w", id, errNotFound)
		}
		if in.Decision == "retract" {
			return nil, GraphReviewFactsOutput{}, errors.New("entities can be approved or rejected; merge or deprecate them through ontology_propose")
		}
	}
	// Every project the review touches needs the reviewer capability, not just
	// the workspace (see store.ReviewScopes).
	if err := s.requireReviewScopes(ctx, p, in.FactIDs, in.EntityIDs, nil); err != nil {
		return nil, GraphReviewFactsOutput{}, err
	}
	out := GraphReviewFactsOutput{}
	if len(in.FactIDs) > 0 {
		ws, n, err := s.store.ReviewFacts(ctx, in.FactIDs, in.Decision, in.Verification, p.Name)
		if err != nil {
			return nil, GraphReviewFactsOutput{}, err
		}
		out.Workspace, out.Facts = ws, n
	}
	for _, id := range in.EntityIDs {
		e, err := s.store.GetEntity(ctx, id, readACL)
		if err != nil || e.ID != id {
			return nil, GraphReviewFactsOutput{}, fmt.Errorf("entity %s: %w", id, errNotFound)
		}
		if err := s.store.ReviewEntity(ctx, id, in.Decision == "approve", p.Name); err != nil {
			return nil, GraphReviewFactsOutput{}, err
		}
		out.Entities++
		out.Workspace = e.Workspace
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "graph_review_facts", "workspace", out.Workspace, "ok", in)
	return nil, out, nil
}

// requireReviewScopes checks the reviewer capability on every workspace and
// project a graph review or instance proposal touches.
func (s *Server) requireReviewScopes(ctx context.Context, p *auth.Principal, factIDs, entityIDs []string, prop *store.OntoProposal) error {
	scopes, err := s.store.ReviewScopes(ctx, factIDs, entityIDs, prop)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound
		}
		return err
	}
	for _, sc := range scopes {
		if !s.allowed(ctx, p, auth.CapReview, sc.Workspace, sc.Project) {
			// Do not name the scope: it may be a project the caller cannot see.
			return fmt.Errorf("%w (the review touches entities outside your reviewer scope)", permissionDenied(auth.CapReview))
		}
	}
	return nil
}

func (s *Server) handleGraphSync(ctx context.Context, _ *mcp.CallToolRequest, in GraphSyncInput) (*mcp.CallToolResult, GraphSyncOutput, error) {
	p, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, GraphSyncOutput{}, err
	}
	var targets []string
	if in.Workspace != "" {
		if !s.allowed(ctx, p, auth.CapEdit, in.Workspace, "") {
			return nil, GraphSyncOutput{}, permissionDenied(auth.CapEdit)
		}
		targets = []string{in.Workspace}
	} else {
		wss, err := s.store.ListWorkspaces(ctx, s.acl(ctx, p, auth.CapEdit))
		if err != nil {
			return nil, GraphSyncOutput{}, err
		}
		for _, w := range wss {
			if s.allowed(ctx, p, auth.CapEdit, w.Name, "") {
				targets = append(targets, w.Name)
			}
		}
	}
	out := GraphSyncOutput{Results: []store.SyncResult{}}
	for _, ws := range targets {
		r, err := s.store.SyncSystemGraph(ctx, ws)
		if err != nil {
			return nil, GraphSyncOutput{}, err
		}
		out.Results = append(out.Results, r...)
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "graph_sync", "workspace", in.Workspace, "ok", nil)
	return nil, out, nil
}
