package mcpserver

// Ontology tools: read the schema (RDFS classes and properties, SKOS
// domains), propose changes, review, validate, and publish versions. The
// schema is shared by all workspaces, so reviewing and publishing schema
// changes needs a grant on every workspace ("*"). Instance-level proposals
// (entity merges, synonyms) are reviewed inside their workspace.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// maxTurtleOutput bounds Turtle returned in one tool result.
const maxTurtleOutput = 512 << 10

// OntologyGetSchemaInput selects the schema representation.
type OntologyGetSchemaInput struct {
	Format            string `json:"format,omitempty" jsonschema:"json (default) or turtle"`
	IncludeDomains    bool   `json:"include_domains,omitempty" jsonschema:"Also return knowledge domains as a SKOS concept scheme"`
	IncludeDeprecated bool   `json:"include_deprecated,omitempty" jsonschema:"Include deprecated terms (json format)"`
}

// OntologyGetSchemaOutput is the schema.
type OntologyGetSchemaOutput struct {
	Version    int                 `json:"version"`
	Classes    []ontology.Class    `json:"classes,omitempty"`
	Properties []ontology.Property `json:"properties,omitempty"`
	Domains    []store.Domain      `json:"domains,omitempty"`
	Turtle     string              `json:"turtle,omitempty"`
	Prefixes   map[string]string   `json:"prefixes"`
	Notes      []string            `json:"notes"`
}

// OntologyListClassesInput filters classes.
type OntologyListClassesInput struct {
	Parent            string `json:"parent,omitempty" jsonschema:"Only this class and its subclasses, e.g. swo:Technology"`
	Query             string `json:"query,omitempty" jsonschema:"Match ID or labels (Japanese or English)"`
	IncludeDeprecated bool   `json:"include_deprecated,omitempty" jsonschema:"Include deprecated classes"`
}

// ClassInfo is a class with its hierarchy.
type ClassInfo struct {
	ontology.Class
	Ancestors []string `json:"ancestors,omitempty"`
	Children  []string `json:"children,omitempty"`
}

// OntologyListClassesOutput lists classes.
type OntologyListClassesOutput struct {
	Version int         `json:"version"`
	Classes []ClassInfo `json:"classes"`
}

// OntologyListPropertiesInput filters properties.
type OntologyListPropertiesInput struct {
	Query             string `json:"query,omitempty" jsonschema:"Match ID or labels"`
	ForClass          string `json:"for_class,omitempty" jsonschema:"Only properties usable with this class as subject (domain is the class or an ancestor, or unrestricted)"`
	IncludeDeprecated bool   `json:"include_deprecated,omitempty" jsonschema:"Include deprecated properties"`
}

// OntologyListPropertiesOutput lists properties.
type OntologyListPropertiesOutput struct {
	Version    int                 `json:"version"`
	Properties []ontology.Property `json:"properties"`
}

// OntologyProposeInput proposes a change.
type OntologyProposeInput struct {
	Kind      string         `json:"kind" jsonschema:"add_class, update_class, deprecate_class, add_property, update_property, deprecate_property, merge_entities, or add_synonym"`
	Payload   map[string]any `json:"payload" jsonschema:"Change. Class: {id, label_en, label_ja, comment, parents[], replaced_by, migrate}. Property: {id, label_en, label_ja, comment, kind (object|datatype), domain, range, symmetric, transitive, irreflexive, acyclic, inverse_of, replaced_by, migrate}. merge_entities: {target, sources[]}. add_synonym: {entity, aliases[]}"`
	Rationale string         `json:"rationale" jsonschema:"Why the existing terms are not enough (required for schema changes)"`
	Workspace string         `json:"workspace,omitempty" jsonschema:"Workspace of the entities (merge_entities, add_synonym)"`
}

// ProposalView is a proposal as returned by tools.
type ProposalView struct {
	ID             string         `json:"id"`
	Kind           string         `json:"kind"`
	Payload        map[string]any `json:"payload"`
	Rationale      string         `json:"rationale,omitempty"`
	Workspace      string         `json:"workspace,omitempty"`
	Status         string         `json:"status"`
	ProposedBy     string         `json:"proposed_by,omitempty"`
	ReviewedBy     string         `json:"reviewed_by,omitempty"`
	ReviewNote     string         `json:"review_note,omitempty"`
	AppliedVersion *int           `json:"applied_version,omitempty"`
	CreatedAt      string         `json:"created_at"`
	DecidedAt      string         `json:"decided_at,omitempty"`
}

func viewProposal(p store.OntoProposal) ProposalView {
	v := ProposalView{ID: p.ID, Kind: p.Kind, Rationale: p.Rationale, Workspace: p.Workspace, Status: p.Status, ProposedBy: p.ProposedBy,
		ReviewedBy: p.ReviewedBy, ReviewNote: p.ReviewNote, AppliedVersion: p.AppliedVersion, CreatedAt: p.CreatedAt.Format(time.RFC3339)}
	_ = json.Unmarshal(p.Payload, &v.Payload)
	if p.DecidedAt != nil {
		v.DecidedAt = p.DecidedAt.Format(time.RFC3339)
	}
	return v
}

func viewProposals(ps []store.OntoProposal) []ProposalView {
	out := make([]ProposalView, 0, len(ps))
	for _, p := range ps {
		out = append(out, viewProposal(p))
	}
	return out
}

// OntologyProposeOutput returns the stored proposal.
type OntologyProposeOutput struct {
	Proposal ProposalView `json:"proposal"`
	Warnings []string     `json:"warnings,omitempty"`
	Next     string       `json:"next"`
}

// OntologyReviewInput decides a proposal.
type OntologyReviewInput struct {
	ProposalID string `json:"proposal_id" jsonschema:"Proposal ID"`
	Decision   string `json:"decision" jsonschema:"approve or reject"`
	Note       string `json:"note,omitempty" jsonschema:"Review note"`
}

// OntologyReviewOutput returns the decided proposal.
type OntologyReviewOutput struct {
	Proposal ProposalView `json:"proposal"`
	Next     string       `json:"next,omitempty"`
}

// OntologyListProposalsInput filters proposals.
type OntologyListProposalsInput struct {
	Status string `json:"status,omitempty" jsonschema:"pending (default), approved, rejected, or all"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum results (default 50)"`
}

// OntologyListProposalsOutput lists proposals.
type OntologyListProposalsOutput struct {
	Proposals []ProposalView `json:"proposals"`
}

// OntologyValidateInput selects what to validate.
type OntologyValidateInput struct {
	Kind      string         `json:"kind,omitempty" jsonschema:"Optional proposal kind to check without storing it"`
	Payload   map[string]any `json:"payload,omitempty" jsonschema:"Optional proposal payload to check"`
	Term      string         `json:"term,omitempty" jsonschema:"Optional class or property to analyze the impact of changing"`
	Workspace string         `json:"workspace,omitempty" jsonschema:"Validate this workspace's facts against the schema (approved and proposed)"`
	Limit     int            `json:"limit,omitempty" jsonschema:"Maximum issues (default 100)"`
}

// OntologyValidateOutput lists issues.
type OntologyValidateOutput struct {
	SchemaIssues   []ontology.Issue  `json:"schema_issues"`
	ProposalErrors []string          `json:"proposal_errors,omitempty"`
	ProposalWarns  []string          `json:"proposal_warnings,omitempty"`
	Impact         *store.TermImpact `json:"impact,omitempty"`
	FactIssues     []ontology.Issue  `json:"fact_issues,omitempty"`
	Duplicates     [][]string        `json:"possible_duplicate_entities,omitempty"`
	Truncated      bool              `json:"truncated,omitempty"`
	Notice         string            `json:"notice"`
}

// OntologyPublishInput publishes or rolls back.
type OntologyPublishInput struct {
	Note       string `json:"note,omitempty" jsonschema:"Release note"`
	RollbackTo int    `json:"rollback_to,omitempty" jsonschema:"Restore this published version as a new version instead of applying proposals"`
	DryRun     bool   `json:"dry_run,omitempty" jsonschema:"Only list the approved proposals that would be applied"`
}

// OntologyPublishOutput reports the result.
type OntologyPublishOutput struct {
	Result   *store.PublishResult    `json:"result,omitempty"`
	Pending  []ProposalView          `json:"would_apply,omitempty"`
	Versions []store.OntologyVersion `json:"versions,omitempty"`
}

func (s *Server) registerOntologyTools() {
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "ontology_get_schema",
		Description: "Get the ontology: classes (rdfs:subClassOf hierarchy), properties (domain/range, symmetric/transitive), version, and optionally knowledge domains as SKOS. format=turtle returns RDF Turtle.",
	}, s.handleOntologyGetSchema)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "ontology_list_classes",
		Description: "List ontology classes with ancestors and children. Check here before proposing a new class.",
	}, s.handleOntologyListClasses)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "ontology_list_properties",
		Description: "List ontology properties (relations) with domain, range, and characteristics. Use for_class to see which relations fit a subject.",
	}, s.handleOntologyListProperties)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "ontology_list_proposals",
		Description: "List ontology change proposals (schema changes, entity merges, synonyms).",
	}, s.handleOntologyListProposals)
	addTool(s, auth.CapContribute, &mcp.Tool{
		Name:        "ontology_propose",
		Description: "Propose a schema change (new/changed/deprecated class or property) or an entity merge/synonym. Nothing changes until a reviewer approves (and, for schema changes, a publisher publishes). Reuse existing terms when they fit; similar terms are returned as warnings.",
	}, s.handleOntologyPropose)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "ontology_validate",
		Description: "Validate the schema, a draft proposal (with impact analysis of a term), and a workspace's facts against domain/range, cycles, contradictions, and duplicates. Read-only. Validation is not access control.",
	}, s.handleOntologyValidate)
	addTool(s, auth.CapReview, &mcp.Tool{
		Name:        "ontology_review",
		Description: "Approve or reject an ontology proposal. Schema proposals need a reviewer grant on all workspaces; merges/synonyms need reviewer in their workspace. You cannot approve your own proposal (except admin).",
	}, s.handleOntologyReview)
	addTool(s, auth.CapPublish, &mcp.Tool{
		Name:        "ontology_publish",
		Description: "Publish approved schema proposals as a new ontology version (with migrations), or roll back to an earlier version. Needs a publisher grant on all workspaces.",
	}, s.handleOntologyPublish)
}

// globalCan reports whether the principal holds capability c on every workspace.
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

func sortedClasses(schema *ontology.Schema, includeDeprecated bool) []ontology.Class {
	var out []ontology.Class
	for _, c := range schema.Classes {
		if c.Status == ontology.StatusDeprecated && !includeDeprecated {
			continue
		}
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sortedProperties(schema *ontology.Schema, includeDeprecated bool) []ontology.Property {
	var out []ontology.Property
	for _, p := range schema.Properties {
		if p.Status == ontology.StatusDeprecated && !includeDeprecated {
			continue
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Server) handleOntologyGetSchema(ctx context.Context, _ *mcp.CallToolRequest, in OntologyGetSchemaInput) (*mcp.CallToolResult, OntologyGetSchemaOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, OntologyGetSchemaOutput{}, err
	}
	schema, err := s.store.LoadSchema(ctx)
	if err != nil {
		return nil, OntologyGetSchemaOutput{}, err
	}
	out := OntologyGetSchemaOutput{Version: schema.Version, Prefixes: map[string]string(store.OntologyPrefixes()), Notes: []string{
		"Classes and rdfs:subClassOf describe what things are; knowledge domains (SKOS broader/narrower) are categories. They are separate hierarchies.",
		"Reasoning implements a subset of OWL 2 RL property rules (symmetric, transitive, inverse); it is not a complete OWL reasoner. Validation is SHACL-like, not a SHACL processor.",
		"Version 0 means the seed ontology has not been republished yet.",
	}}
	var domains []store.Domain
	if in.IncludeDomains {
		if domains, err = s.store.ListDomains(ctx, s.acl(ctx, p, auth.CapRead)); err != nil {
			return nil, OntologyGetSchemaOutput{}, err
		}
	}
	if strings.EqualFold(in.Format, "turtle") {
		triples := store.SchemaTriples(schema)
		if in.IncludeDomains {
			triples = append(triples, store.DomainTriples(domains)...)
		}
		out.Turtle = store.ExportTurtle(triples, nil)
		return nil, out, nil
	}
	out.Classes = sortedClasses(schema, in.IncludeDeprecated)
	out.Properties = sortedProperties(schema, in.IncludeDeprecated)
	out.Domains = domains
	return nil, out, nil
}

func termMatches(q, id, en, ja, comment string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	for _, v := range []string{id, en, ja, comment} {
		if strings.Contains(strings.ToLower(v), q) {
			return true
		}
	}
	return false
}

func (s *Server) handleOntologyListClasses(ctx context.Context, _ *mcp.CallToolRequest, in OntologyListClassesInput) (*mcp.CallToolResult, OntologyListClassesOutput, error) {
	if _, err := requireRead(ctx); err != nil {
		return nil, OntologyListClassesOutput{}, err
	}
	schema, err := s.store.LoadSchema(ctx)
	if err != nil {
		return nil, OntologyListClassesOutput{}, err
	}
	var allowed []string
	if in.Parent != "" {
		if _, ok := schema.Classes[in.Parent]; !ok {
			return nil, OntologyListClassesOutput{}, fmt.Errorf("class %s: %w", in.Parent, errNotFound)
		}
		allowed = schema.Descendants(in.Parent)
	}
	children := map[string][]string{}
	for _, c := range schema.Classes {
		for _, par := range c.Parents {
			children[par] = append(children[par], c.ID)
		}
	}
	out := OntologyListClassesOutput{Version: schema.Version, Classes: []ClassInfo{}}
	for _, c := range sortedClasses(schema, in.IncludeDeprecated) {
		if allowed != nil && !slices.Contains(allowed, c.ID) {
			continue
		}
		if !termMatches(in.Query, c.ID, c.LabelEN, c.LabelJA, c.Comment) {
			continue
		}
		ch := children[c.ID]
		sort.Strings(ch)
		out.Classes = append(out.Classes, ClassInfo{Class: c, Ancestors: schema.Ancestors(c.ID)[1:], Children: ch})
	}
	return nil, out, nil
}

func (s *Server) handleOntologyListProperties(ctx context.Context, _ *mcp.CallToolRequest, in OntologyListPropertiesInput) (*mcp.CallToolResult, OntologyListPropertiesOutput, error) {
	if _, err := requireRead(ctx); err != nil {
		return nil, OntologyListPropertiesOutput{}, err
	}
	schema, err := s.store.LoadSchema(ctx)
	if err != nil {
		return nil, OntologyListPropertiesOutput{}, err
	}
	out := OntologyListPropertiesOutput{Version: schema.Version, Properties: []ontology.Property{}}
	for _, pr := range sortedProperties(schema, in.IncludeDeprecated) {
		if !termMatches(in.Query, pr.ID, pr.LabelEN, pr.LabelJA, pr.Comment) {
			continue
		}
		if in.ForClass != "" && pr.Domain != "" && !schema.IsSubClassOf(in.ForClass, pr.Domain) {
			continue
		}
		out.Properties = append(out.Properties, pr)
	}
	return nil, out, nil
}

func (s *Server) handleOntologyListProposals(ctx context.Context, _ *mcp.CallToolRequest, in OntologyListProposalsInput) (*mcp.CallToolResult, OntologyListProposalsOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, OntologyListProposalsOutput{}, err
	}
	status := in.Status
	switch status {
	case "":
		status = "pending"
	case "all":
		status = ""
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	ps, err := s.store.ListProposals(ctx, status, s.acl(ctx, p, auth.CapRead), limit)
	if err != nil {
		return nil, OntologyListProposalsOutput{}, err
	}
	return nil, OntologyListProposalsOutput{Proposals: viewProposals(ps)}, nil
}

func (s *Server) handleOntologyPropose(ctx context.Context, _ *mcp.CallToolRequest, in OntologyProposeInput) (*mcp.CallToolResult, OntologyProposeOutput, error) {
	p, err := requireAny(ctx, auth.CapContribute)
	if err != nil {
		return nil, OntologyProposeOutput{}, err
	}
	if len(in.Payload) == 0 {
		return nil, OntologyProposeOutput{}, errors.New("payload is required")
	}
	payload, err := json.Marshal(in.Payload)
	if err != nil {
		return nil, OntologyProposeOutput{}, err
	}
	prop := store.OntoProposal{Kind: in.Kind, Payload: payload, Rationale: strings.TrimSpace(in.Rationale), ProposedBy: p.Name, ProposerToken: p.TokenID}
	if store.IsSchemaProposal(in.Kind) {
		if prop.Rationale == "" {
			return nil, OntologyProposeOutput{}, errors.New("rationale is required: explain why existing classes/properties are not enough")
		}
	} else {
		ws, err := s.resolveWorkspace(ctx, p, in.Workspace, "")
		if err != nil {
			return nil, OntologyProposeOutput{}, err
		}
		if !s.allowed(ctx, p, auth.CapContribute, ws, "") {
			return nil, OntologyProposeOutput{}, permissionDenied(auth.CapContribute)
		}
		// Entities must be visible to the proposer.
		var ids []string
		if in.Kind == store.PropMergeEntities {
			var m store.MergeChange
			_ = json.Unmarshal(payload, &m)
			ids = append([]string{m.Target}, m.Sources...)
		} else {
			var sy store.SynonymChange
			_ = json.Unmarshal(payload, &sy)
			ids = []string{sy.Entity}
		}
		for _, id := range ids {
			if e, err := s.store.GetEntity(ctx, id, s.acl(ctx, p, auth.CapRead)); err != nil || e.ID != id {
				return nil, OntologyProposeOutput{}, fmt.Errorf("entity %s: %w", id, errNotFound)
			}
		}
		prop.Workspace = ws
	}
	created, warns, err := s.store.CreateProposal(ctx, prop)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, OntologyProposeOutput{}, fmt.Errorf("%w", errNotFound)
		}
		return nil, OntologyProposeOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ontology_propose", "ontology_proposal", created.ID, "ok", map[string]any{"kind": in.Kind})
	next := "A reviewer approves it with ontology_review; schema changes take effect after ontology_publish."
	if !store.IsSchemaProposal(in.Kind) {
		next = "A reviewer in the workspace approves it with ontology_review; it is applied on approval."
	}
	return nil, OntologyProposeOutput{Proposal: viewProposal(*created), Warnings: warns, Next: next}, nil
}

func (s *Server) handleOntologyReview(ctx context.Context, _ *mcp.CallToolRequest, in OntologyReviewInput) (*mcp.CallToolResult, OntologyReviewOutput, error) {
	p, err := requireAny(ctx, auth.CapReview)
	if err != nil {
		return nil, OntologyReviewOutput{}, err
	}
	prop, err := s.store.GetProposal(ctx, in.ProposalID, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, OntologyReviewOutput{}, fmt.Errorf("proposal %s: %w", in.ProposalID, errNotFound)
	}
	if store.IsSchemaProposal(prop.Kind) {
		if !globalCan(p, auth.CapReview) {
			return nil, OntologyReviewOutput{}, errors.New("permission denied: schema proposals affect every workspace; a reviewer grant on all workspaces (\"*\") is required")
		}
	} else if !s.allowed(ctx, p, auth.CapReview, prop.Workspace, "") {
		return nil, OntologyReviewOutput{}, permissionDenied(auth.CapReview)
	} else if err := s.requireReviewScopes(ctx, p, nil, nil, prop); err != nil {
		return nil, OntologyReviewOutput{}, err
	}
	if prop.ProposerToken == p.TokenID && !p.Can(auth.CapAdmin, "*", "") {
		return nil, OntologyReviewOutput{}, errors.New("you cannot review your own proposal; ask another reviewer")
	}
	var approve bool
	switch strings.ToLower(strings.TrimSpace(in.Decision)) {
	case "approve", "approved":
		approve = true
	case "reject", "rejected":
	default:
		return nil, OntologyReviewOutput{}, errors.New("decision must be approve or reject")
	}
	decided, err := s.store.DecideProposal(ctx, prop.ID, approve, p.Name, in.Note)
	if err != nil {
		return nil, OntologyReviewOutput{}, err
	}
	if approve && !store.IsSchemaProposal(prop.Kind) {
		if _, err := s.store.RunInference(ctx, prop.Workspace, ontology.RuleReasoner{}); err != nil {
			return nil, OntologyReviewOutput{}, err
		}
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ontology_review", "ontology_proposal", prop.ID, "ok", map[string]any{"decision": decided.Status, "note": in.Note})
	out := OntologyReviewOutput{Proposal: viewProposal(*decided)}
	if approve && store.IsSchemaProposal(prop.Kind) {
		out.Next = "Approved as a draft. A publisher makes it effective with ontology_publish."
	}
	return nil, out, nil
}

func (s *Server) handleOntologyValidate(ctx context.Context, _ *mcp.CallToolRequest, in OntologyValidateInput) (*mcp.CallToolResult, OntologyValidateOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, OntologyValidateOutput{}, err
	}
	schema, err := s.store.LoadSchema(ctx)
	if err != nil {
		return nil, OntologyValidateOutput{}, err
	}
	limit := in.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	acl := s.acl(ctx, p, auth.CapRead)
	out := OntologyValidateOutput{SchemaIssues: nonNil(ontology.ValidateSchema(schema)),
		Notice: "Validation reports data-quality issues only. It does not grant or deny any action."}
	if in.Kind != "" {
		payload, _ := json.Marshal(in.Payload)
		out.ProposalErrors, out.ProposalWarns = store.CheckProposal(schema, in.Kind, payload)
	}
	if in.Term != "" {
		if out.Impact, err = s.store.OntologyImpact(ctx, in.Term, acl); err != nil {
			return nil, OntologyValidateOutput{}, err
		}
	}
	if in.Workspace != "" {
		if !s.allowed(ctx, p, auth.CapRead, in.Workspace, "") {
			return nil, OntologyValidateOutput{}, fmt.Errorf("workspace %s: %w", in.Workspace, errNotFound)
		}
		g, err := s.store.LoadGraph(ctx, acl, in.Workspace, store.GraphLoadOptions{IncludeProposed: true, IncludeExpired: true})
		if err != nil {
			return nil, OntologyValidateOutput{}, err
		}
		ents := map[string]ontology.Entity{}
		for id, e := range g.Entities {
			ents[id] = ontology.Entity{ID: id, Class: e.Class, Label: e.Label, Status: e.Status}
		}
		var facts []ontology.Fact
		for _, f := range g.Facts {
			facts = append(facts, ontology.Fact{ID: f.ID, Subject: f.Subject, Predicate: f.Predicate, Object: f.Object, IsLiteral: f.Literal != nil, Status: f.Status, Inferred: f.Inferred})
		}
		issues := ontology.ValidateFacts(schema, ents, facts)
		if len(issues) > limit {
			issues, out.Truncated = issues[:limit], true
		}
		out.FactIssues = issues
		out.Duplicates = duplicateGroups(g, limit)
	}
	return nil, out, nil
}

// duplicateGroups groups visible entities sharing a normalized label or alias.
func duplicateGroups(g *store.GraphView, limit int) [][]string {
	byNorm := map[string][]string{}
	for id, e := range g.Entities {
		seen := map[string]bool{}
		for _, n := range append([]string{e.Label, e.LabelJA}, e.Aliases...) {
			k := store.NormalizeLabel(n)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			byNorm[k] = append(byNorm[k], id)
		}
	}
	var out [][]string
	seenGroup := map[string]bool{}
	for _, ids := range byNorm {
		if len(ids) < 2 {
			continue
		}
		sort.Strings(ids)
		k := strings.Join(ids, "|")
		if seenGroup[k] {
			continue
		}
		seenGroup[k] = true
		out = append(out, ids)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Server) handleOntologyPublish(ctx context.Context, _ *mcp.CallToolRequest, in OntologyPublishInput) (*mcp.CallToolResult, OntologyPublishOutput, error) {
	p, err := requireAny(ctx, auth.CapPublish)
	if err != nil {
		return nil, OntologyPublishOutput{}, err
	}
	if !globalCan(p, auth.CapPublish) {
		return nil, OntologyPublishOutput{}, errors.New("permission denied: the ontology is shared by every workspace; a publisher grant on all workspaces (\"*\") is required")
	}
	if in.DryRun {
		ps, err := s.store.ListProposals(ctx, "approved", nil, 500)
		if err != nil {
			return nil, OntologyPublishOutput{}, err
		}
		var pending []store.OntoProposal
		for _, pr := range ps {
			if pr.AppliedVersion == nil && store.IsSchemaProposal(pr.Kind) {
				pending = append(pending, pr)
			}
		}
		vs, err := s.store.ListOntologyVersions(ctx)
		if err != nil {
			return nil, OntologyPublishOutput{}, err
		}
		return nil, OntologyPublishOutput{Pending: viewProposals(pending), Versions: vs}, nil
	}
	res, err := s.store.PublishOntology(ctx, p.Name, in.Note, in.RollbackTo)
	if err != nil {
		return nil, OntologyPublishOutput{}, err
	}
	// Re-derive inferences everywhere: property characteristics may have changed.
	if _, err := s.store.SyncSystemGraph(ctx, ""); err != nil {
		return nil, OntologyPublishOutput{}, fmt.Errorf("published version %d, but refreshing the graph failed: %w", res.Version, err)
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "ontology_publish", "ontology", fmt.Sprint(res.Version), "ok", res)
	return nil, OntologyPublishOutput{Result: res}, nil
}
