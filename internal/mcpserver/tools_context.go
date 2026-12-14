package mcpserver

// Context Resolver. Given what the agent is about to do,
// it returns, with reasons, the policies that must be followed, the
// prerequisites to complete, and the skills, wiki articles, and experiences
// worth reading. Results use progressive disclosure: metadata and URIs only;
// bodies are fetched with skill_get / resources/read.
//
// Enforcement is advisory: this server cannot stop an agent from calling
// another MCP server. Use agent hooks or an MCP gateway to enforce.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

const (
	contextTTL        = 2 * time.Hour
	defaultMaxResults = 5
)

// ContextResolveInput describes the task an agent is about to perform.
type ContextResolveInput struct {
	ContextID   string   `json:"context_id,omitempty" jsonschema:"Existing context to refine (keeps prerequisite acknowledgements)"`
	Workspace   string   `json:"workspace,omitempty" jsonschema:"Workspace (defaults to the project's workspace or your default)"`
	Project     string   `json:"project,omitempty" jsonschema:"Project"`
	Task        string   `json:"task" jsonschema:"What you are about to do, in natural language (Japanese or English)"`
	Domains     []string `json:"domains,omitempty" jsonschema:"Knowledge domains, if known (otherwise suggested from the task)"`
	Agent       string   `json:"agent,omitempty" jsonschema:"Agent name, e.g. claude-code, codex, hermes"`
	Environment []string `json:"environment,omitempty" jsonschema:"Runtime environment labels, e.g. ubuntu-24.04, yocto-scarthgap"`
	MaxResults  int      `json:"max_results,omitempty" jsonschema:"Maximum reference skills (default 5). Policies and required prerequisites are never cut."`
	Graph       *bool    `json:"graph,omitempty" jsonschema:"Use the knowledge graph to add related skills, articles, and compatibility notes with paths (default true)"`
	GraphDepth  int      `json:"graph_depth,omitempty" jsonschema:"Graph hops from matched entities (default 2, max 3)"`
}

// ResolvedItem is a skill selected for the context, with the reason.
type ResolvedItem struct {
	SkillID        string   `json:"skill_id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Version        string   `json:"version"`
	URI            string   `json:"uri"`
	Description    string   `json:"description,omitempty"`
	Priority       int      `json:"priority,omitempty"`
	Required       bool     `json:"required,omitempty"`
	ApprovalStatus string   `json:"approval_status,omitempty"`
	PublishStatus  string   `json:"publish_status,omitempty"`
	AckStatus      string   `json:"ack_status,omitempty"`
	Reasons        []string `json:"reasons"`
}

// ResolvedWiki is a wiki article selected for the context.
type ResolvedWiki struct {
	Slug      string `json:"slug"`
	Workspace string `json:"workspace,omitempty"`
	Title     string `json:"title"`
	Summary   string `json:"summary,omitempty"`
	URI       string `json:"uri"`
	Reason    string `json:"reason"`
}

// ResolvedExperience is an experience selected for the context.
type ResolvedExperience struct {
	ExperienceID string `json:"experience_id"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	Summary      string `json:"summary,omitempty"`
	Status       string `json:"status"`
	Trust        string `json:"trust"`
}

// ContextResolveOutput is the resolved context.
type ContextResolveOutput struct {
	ContextID        string               `json:"context_id"`
	Workspace        string               `json:"workspace"`
	Project          string               `json:"project,omitempty"`
	Domains          []string             `json:"domains"`
	SuggestedDomains []DomainSuggestion   `json:"suggested_domains,omitempty"`
	Policies         []ResolvedItem       `json:"policies"`
	Prerequisites    []ResolvedItem       `json:"prerequisites"`
	Skills           []ResolvedItem       `json:"skills"`
	Wiki             []ResolvedWiki       `json:"wiki"`
	Experiences      []ResolvedExperience `json:"experiences"`
	Graph            *GraphContext        `json:"graph,omitempty"`
	Blocked          bool                 `json:"blocked"`
	BlockReasons     []string             `json:"block_reasons,omitempty"`
	Warnings         []string             `json:"warnings,omitempty"`
	ExpiresAt        time.Time            `json:"expires_at"`
	Next             string               `json:"next"`
}

// PolicyResolveInput selects policies for a situation.
type PolicyResolveInput struct {
	ContextID string   `json:"context_id,omitempty" jsonschema:"Context from context_resolve (overrides the fields below)"`
	Workspace string   `json:"workspace,omitempty" jsonschema:"Workspace"`
	Project   string   `json:"project,omitempty" jsonschema:"Project"`
	Task      string   `json:"task,omitempty" jsonschema:"Task description (matched against policy keywords)"`
	Domains   []string `json:"domains,omitempty" jsonschema:"Knowledge domains"`
	Agent     string   `json:"agent,omitempty" jsonschema:"Agent name"`
}

// PolicyResolveOutput lists applicable policies and conflicts.
type PolicyResolveOutput struct {
	Workspace    string         `json:"workspace"`
	Policies     []ResolvedItem `json:"policies"`
	Overridden   []ResolvedItem `json:"overridden,omitempty"`
	Blocked      bool           `json:"blocked"`
	BlockReasons []string       `json:"block_reasons,omitempty"`
	Warnings     []string       `json:"warnings,omitempty"`
}

// SkillResolveForToolInput names an MCP tool the agent is about to call.
type SkillResolveForToolInput struct {
	ContextID string `json:"context_id,omitempty" jsonschema:"Context from context_resolve (to check acknowledgements)"`
	Workspace string `json:"workspace,omitempty" jsonschema:"Workspace (defaults to the context's)"`
	Server    string `json:"server" jsonschema:"MCP server name, e.g. edge-diagnostic"`
	Tool      string `json:"tool,omitempty" jsonschema:"Tool name, e.g. restart_service"`
	Operation string `json:"operation,omitempty" jsonschema:"read, write, or delete"`
}

// SkillResolveForToolOutput lists what must and should be read before the call.
type SkillResolveForToolOutput struct {
	Server        string         `json:"server"`
	Tool          string         `json:"tool,omitempty"`
	Prerequisites []ResolvedItem `json:"prerequisites"`
	Policies      []ResolvedItem `json:"policies"`
	Skills        []ResolvedItem `json:"skills"`
	Ready         bool           `json:"ready"`
	Missing       []string       `json:"missing,omitempty"`
	Notice        string         `json:"notice"`
}

// PrerequisiteAckInput records that a prerequisite was read or completed.
type PrerequisiteAckInput struct {
	ContextID string `json:"context_id" jsonschema:"Context from context_resolve"`
	SkillID   string `json:"skill_id" jsonschema:"Prerequisite skill"`
	Status    string `json:"status" jsonschema:"retrieved (read it) or completed (did what it requires)"`
	Evidence  string `json:"evidence,omitempty" jsonschema:"Short evidence, e.g. command output summary"`
}

// PrerequisiteAckOutput confirms the acknowledgement.
type PrerequisiteAckOutput struct {
	Ack store.PrerequisiteAck `json:"ack"`
}

// SkillResolveInput asks for the skills that fit a task.
type SkillResolveInput struct {
	Task       string   `json:"task" jsonschema:"What you want to do (Japanese or English)"`
	Workspace  string   `json:"workspace,omitempty" jsonschema:"Workspace"`
	Project    string   `json:"project,omitempty" jsonschema:"Project"`
	Domains    []string `json:"domains,omitempty" jsonschema:"Knowledge domains (otherwise suggested from the task)"`
	MaxResults int      `json:"max_results,omitempty" jsonschema:"Maximum skills (default 5)"`
}

// SkillResolveOutput lists skills with reasons; no context is saved.
type SkillResolveOutput struct {
	Workspace string         `json:"workspace"`
	Domains   []string       `json:"domains"`
	Skills    []ResolvedItem `json:"skills"`
	Hint      string         `json:"hint"`
}

func (s *Server) registerContextTools() {
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "skill_resolve",
		Description: "Find the best skills for a task with reasons (lighter than context_resolve; no policies or context).",
	}, s.handleSkillResolve)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "context_resolve",
		Description: "Call first for any task. Returns the policies to follow, prerequisites to complete, and the skills, wiki articles, and experiences to read, each with reasons and URIs, plus a context_id.",
	}, s.handleContextResolve)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "policy_resolve",
		Description: "List policies that apply to a workspace/project/domain/task, resolved by priority; reports missing approvals and conflicts.",
	}, s.handlePolicyResolve)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "skill_resolve_for_tool",
		Description: "Before calling another MCP server's tool, list the prerequisite skills, policies, and procedures bound to it and whether the context has completed them.",
	}, s.handleSkillResolveForTool)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "prerequisite_ack",
		Description: "Record in a context that a prerequisite skill was retrieved (read) or completed (done).",
	}, s.handlePrerequisiteAck)
}

func (s *Server) itemFor(sk store.Skill, reasons ...string) ResolvedItem {
	return ResolvedItem{
		SkillID:        sk.ID,
		Name:           sk.Name,
		Type:           sk.SkillType,
		Version:        sk.ActiveVersion,
		URI:            skillURI(sk.Project, sk.Slug, "SKILL.md"),
		Description:    sk.Description,
		Priority:       sk.Priority,
		Required:       sk.Required,
		ApprovalStatus: sk.ApprovalStatus,
		PublishStatus:  sk.PublishStatus,
		Reasons:        reasons,
	}
}

// situation is what policies and prerequisites are matched against.
type situation struct {
	workspace string
	project   string
	task      string
	domains   []string // expanded
	agent     string
	env       []string
}

// applies reports whether a skill's conditions match the situation, with reasons.
func applies(sk store.Skill, sit situation, now time.Time) (bool, []string) {
	if sk.EffectiveAt != nil && now.Before(*sk.EffectiveAt) {
		return false, nil
	}
	if sk.ExpiresAt != nil && now.After(*sk.ExpiresAt) {
		return false, nil
	}
	a := sk.AppliesTo
	var reasons []string
	if len(a.Projects) > 0 {
		if !containsFold(a.Projects, sit.project) && !containsFold(a.Projects, "*") {
			return false, nil
		}
		reasons = append(reasons, "applies to project "+sit.project)
	}
	if len(a.Domains) > 0 {
		hit := ""
		for _, d := range a.Domains {
			if containsFold(sit.domains, d) {
				hit = d
				break
			}
		}
		if hit == "" {
			return false, nil
		}
		reasons = append(reasons, "applies to domain "+hit)
	}
	if len(a.Keywords) > 0 {
		task := strings.ToLower(sit.task)
		hit := ""
		for _, k := range a.Keywords {
			if k != "" && strings.Contains(task, strings.ToLower(k)) {
				hit = k
				break
			}
		}
		if hit == "" {
			return false, nil
		}
		reasons = append(reasons, fmt.Sprintf("task mentions %q", hit))
	}
	if len(a.Agents) > 0 {
		if !containsFold(a.Agents, sit.agent) && !containsFold(a.Agents, "*") {
			return false, nil
		}
		reasons = append(reasons, "applies to agent "+sit.agent)
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "applies to the whole workspace "+sk.Workspace)
	}
	if sk.Required {
		reasons = append(reasons, "required")
	}
	return true, reasons
}

func containsFold(list []string, v string) bool {
	if v == "" {
		return false
	}
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

type policyResult struct {
	policies      []ResolvedItem
	prerequisites []ResolvedItem
	overridden    []ResolvedItem
	blocked       bool
	blockReasons  []string
	warnings      []string
}

// resolveGoverned selects the policies and prerequisites that apply.
// Unapproved items never take effect; a required one that is unapproved
// blocks the context. Conflicting policies are settled by priority; a tie
// blocks the context because the server cannot choose safely.
func (s *Server) resolveGoverned(ctx context.Context, p *auth.Principal, sit situation, acks map[string]store.PrerequisiteAck) (policyResult, error) {
	var res policyResult
	cands, err := s.store.ListSkills(ctx, store.SkillFilter{
		Workspace: sit.workspace,
		Types:     []string{store.TypePolicy, store.TypePrerequisite},
		ACL:       s.acl(ctx, p, auth.CapRead),
		Limit:     1000,
	})
	if err != nil {
		return res, err
	}
	now := time.Now().UTC()
	var active []store.Skill
	reasonsBy := map[string][]string{}
	for _, sk := range cands {
		if sk.PublishStatus == "archived" {
			continue
		}
		// A policy on a domain also covers its sub-domains and aliases.
		if len(sk.AppliesTo.Domains) > 0 {
			if exp, err := s.store.ExpandDomains(ctx, sk.AppliesTo.Domains); err == nil {
				sk.AppliesTo.Domains = exp
			}
		}
		ok, reasons := applies(sk, sit, now)
		if !ok {
			if sk.Required && sk.ExpiresAt != nil && now.After(*sk.ExpiresAt) {
				res.warnings = append(res.warnings, fmt.Sprintf("required %s %q expired at %s", sk.SkillType, sk.Name, sk.ExpiresAt.Format(time.RFC3339)))
			}
			continue
		}
		for _, e := range sk.RequiredEnv {
			if len(sit.env) > 0 && !containsFold(sit.env, e) {
				res.warnings = append(res.warnings, fmt.Sprintf("%q expects environment %s, which is not in the context", sk.Name, e))
			}
		}
		if sk.ApprovalStatus != "approved" {
			if sk.Required {
				res.blocked = true
				res.blockReasons = append(res.blockReasons, fmt.Sprintf("required %s %q is %s; a reviewer must approve it (skill_review) before work continues", sk.SkillType, sk.Name, nz(sk.ApprovalStatus, "not approved")))
			} else {
				res.warnings = append(res.warnings, fmt.Sprintf("%s %q is not approved and was not applied", sk.SkillType, sk.Name))
			}
			continue
		}
		active = append(active, sk)
		reasonsBy[sk.ID] = reasons
	}

	// Conflicts between applicable policies.
	ids := map[string]store.Skill{}
	for _, sk := range active {
		ids[sk.ID] = sk
	}
	losers := map[string]string{}
	for _, sk := range active {
		rels, err := s.store.ListSkillRelations(ctx, sk.ID)
		if err != nil {
			return res, err
		}
		for _, r := range rels {
			if r.Relation != store.RelConflictsWith && r.Relation != store.RelSupersedes {
				continue
			}
			a, b := ids[r.SkillID], ids[r.TargetSkillID]
			if a.ID == "" || b.ID == "" {
				continue
			}
			if r.Relation == store.RelSupersedes {
				losers[b.ID] = "superseded by " + a.Name
				continue
			}
			switch {
			case a.Priority > b.Priority:
				losers[b.ID] = fmt.Sprintf("conflicts with %q (priority %d > %d)", a.Name, a.Priority, b.Priority)
			case b.Priority > a.Priority:
				losers[a.ID] = fmt.Sprintf("conflicts with %q (priority %d > %d)", b.Name, b.Priority, a.Priority)
			default:
				msg := fmt.Sprintf("policies %q and %q conflict with equal priority %d; ask a reviewer to set priorities", a.Name, b.Name, a.Priority)
				if !containsFold(res.blockReasons, msg) {
					res.blocked = true
					res.blockReasons = append(res.blockReasons, msg)
				}
			}
		}
	}

	sort.SliceStable(active, func(i, j int) bool {
		if active[i].Priority != active[j].Priority {
			return active[i].Priority > active[j].Priority
		}
		return active[i].Name < active[j].Name
	})
	for _, sk := range active {
		it := s.itemFor(sk, reasonsBy[sk.ID]...)
		if why, lost := losers[sk.ID]; lost {
			it.Reasons = append(it.Reasons, "overridden: "+why)
			res.overridden = append(res.overridden, it)
			continue
		}
		if sk.SkillType == store.TypePrerequisite {
			it.AckStatus = ackStatus(acks, sk)
			res.prerequisites = append(res.prerequisites, it)
		} else {
			res.policies = append(res.policies, it)
		}
	}
	return res, nil
}

func ackStatus(acks map[string]store.PrerequisiteAck, sk store.Skill) string {
	a, ok := acks[sk.ID]
	if !ok {
		return "pending"
	}
	if a.SkillVersion != sk.ActiveVersion {
		return "stale (acknowledged version " + a.SkillVersion + ")"
	}
	return a.Status
}

func nz(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// loadContext returns a context owned by the caller.
func (s *Server) loadContext(ctx context.Context, p *auth.Principal, id string) (*store.Context, error) {
	c, err := s.store.GetContext(ctx, id)
	if err != nil || c.TokenID != p.TokenID || !s.allowed(ctx, p, auth.CapRead, c.Workspace, c.Project) {
		return nil, fmt.Errorf("context %s: %w (expired or not yours; call context_resolve again)", id, errNotFound)
	}
	return c, nil
}

func (s *Server) handleContextResolve(ctx context.Context, _ *mcp.CallToolRequest, in ContextResolveInput) (*mcp.CallToolResult, ContextResolveOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, ContextResolveOutput{}, err
	}
	var prev *store.Context
	if in.ContextID != "" {
		if prev, err = s.loadContext(ctx, p, in.ContextID); err != nil {
			return nil, ContextResolveOutput{}, err
		}
		if in.Workspace == "" {
			in.Workspace = prev.Workspace
		}
		if in.Project == "" {
			in.Project = prev.Project
		}
		if in.Task == "" {
			in.Task = prev.Task
		}
		if len(in.Domains) == 0 {
			in.Domains = prev.Domains
		}
	}
	if strings.TrimSpace(in.Task) == "" {
		return nil, ContextResolveOutput{}, errors.New("task is required")
	}
	ws, err := s.resolveWorkspace(ctx, p, in.Workspace, in.Project)
	if err != nil {
		return nil, ContextResolveOutput{}, err
	}
	max := in.MaxResults
	if max <= 0 || max > 50 {
		max = defaultMaxResults
	}

	out := ContextResolveOutput{Workspace: ws, Project: in.Project}
	domains := in.Domains
	if len(domains) == 0 {
		sugg, _ := s.suggestDomains(ctx, p, in.Task, ws, 3)
		out.SuggestedDomains = sugg
		for _, d := range sugg {
			if d.Score >= 1 {
				domains = append(domains, d.ID)
			}
		}
	}
	expanded, err := s.store.ExpandDomains(ctx, domains)
	if err != nil {
		return nil, ContextResolveOutput{}, err
	}
	out.Domains = nonNil(domains)

	ctxID := uuid.NewString()
	if prev != nil {
		ctxID = prev.ID
	}
	acks, _ := s.store.ListAcks(ctx, ctxID)
	sit := situation{workspace: ws, project: in.Project, task: in.Task, domains: expanded, agent: in.Agent, env: in.Environment}
	pol, err := s.resolveGoverned(ctx, p, sit, acks)
	if err != nil {
		return nil, ContextResolveOutput{}, err
	}
	out.Policies, out.Prerequisites = nonNil(pol.policies), nonNil(pol.prerequisites)
	out.Blocked, out.BlockReasons, out.Warnings = pol.blocked, pol.blockReasons, pol.warnings

	// Reference skills: search the task within the domains, then widen.
	acl := s.acl(ctx, p, auth.CapRead)
	excl := []string{store.TypePolicy, store.TypePrerequisite}
	seen := map[string]bool{}
	for _, it := range append(append([]ResolvedItem{}, out.Policies...), out.Prerequisites...) {
		seen[it.SkillID] = true
	}
	addHits := func(hits []store.SkillSearchResult, why string) {
		for _, h := range hits {
			if len(out.Skills) >= max || seen[h.Skill.ID] || h.Skill.PublishStatus == "archived" {
				continue
			}
			seen[h.Skill.ID] = true
			reasons := []string{why}
			if len(h.MatchedTerms) > 0 {
				reasons = append(reasons, "matched: "+strings.Join(h.MatchedTerms, ", "))
			}
			if h.Skill.PublishStatus != "published" {
				reasons = append(reasons, "status "+h.Skill.PublishStatus+" (not yet published)")
			}
			out.Skills = append(out.Skills, s.itemFor(h.Skill, reasons...))
		}
	}
	if len(expanded) > 0 {
		hits, err := s.store.SearchSkills(ctx, store.SearchSkillsFilter{Query: in.Task, SkillFilter: store.SkillFilter{Workspace: ws, Domains: expanded, ExcludeTypes: excl, ACL: acl, Limit: max * 2}})
		if err != nil {
			return nil, ContextResolveOutput{}, err
		}
		addHits(hits, "matches the task in domain "+strings.Join(domains, ", "))
	}
	if len(out.Skills) < max {
		hits, err := s.store.SearchSkills(ctx, store.SearchSkillsFilter{Query: in.Task, SkillFilter: store.SkillFilter{Workspace: ws, ExcludeTypes: excl, ACL: acl, Limit: max * 2}})
		if err != nil {
			return nil, ContextResolveOutput{}, err
		}
		addHits(hits, "matches the task")
	}
	// Dependencies of chosen skills are always included.
	var roots []string
	for _, it := range out.Skills {
		roots = append(roots, it.SkillID)
	}
	if len(roots) > 0 {
		deps, cycles, unavailable, err := s.resolveDeps(ctx, p, roots, 5)
		if err == nil {
			for _, d := range deps {
				if !d.Available || seen[d.SkillID] {
					continue
				}
				if sk, err := s.store.GetSkillByID(ctx, d.SkillID); err == nil {
					seen[d.SkillID] = true
					out.Skills = append(out.Skills, s.itemFor(*sk, "dependency (depends_on) of a selected skill"))
				}
			}
			for _, c := range cycles {
				out.Warnings = append(out.Warnings, "circular dependency: "+strings.Join(c, " -> "))
			}
			if unavailable > 0 {
				out.Warnings = append(out.Warnings, fmt.Sprintf("%d dependency skill(s) are not visible to you", unavailable))
			}
		}
	}
	out.Skills = nonNil(out.Skills)

	wikiHits, _ := s.store.SearchWiki(ctx, store.SearchWikiFilter{Query: in.Task, Workspace: ws, Domains: expanded, ACL: acl, Limit: 3})
	if len(wikiHits) == 0 && len(expanded) > 0 {
		wikiHits, _ = s.store.SearchWiki(ctx, store.SearchWikiFilter{Query: in.Task, Workspace: ws, ACL: acl, Limit: 3})
	}
	for _, h := range wikiHits {
		if h.Article.Status == "archived" {
			continue
		}
		out.Wiki = append(out.Wiki, ResolvedWiki{Slug: h.Article.Slug, Workspace: h.Article.Workspace, Title: h.Article.Title, Summary: h.Article.Summary, URI: wikiURI(h.Article.Workspace, h.Article.Slug), Reason: "matches the task"})
	}
	out.Wiki = nonNil(out.Wiki)

	exps, _ := s.store.SearchExperiences(ctx, store.ExperienceFilter{Query: in.Task, Workspace: ws, Statuses: []string{"verified", "incorporated", "unverified"}, ACL: acl, Limit: 3})
	for _, e := range exps {
		trust := "verified"
		if e.Status == "unverified" {
			trust = "unverified: a report from an agent, not reviewed; check before relying on it"
		}
		out.Experiences = append(out.Experiences, ResolvedExperience{ExperienceID: e.ID, Kind: e.Kind, Title: e.Title, Summary: e.Summary, Status: e.Status, Trust: trust})
	}
	out.Experiences = nonNil(out.Experiences)

	if in.Graph == nil || *in.Graph {
		var seeds []string
		for _, it := range out.Skills {
			seeds = append(seeds, store.EntityID(ws, "skill/"+it.SkillID))
		}
		gc, err := s.semanticContext(ctx, p, semanticRequest{workspace: ws, task: in.Task, env: in.Environment, seeds: seeds, depth: in.GraphDepth})
		if err != nil {
			out.Warnings = append(out.Warnings, "graph context unavailable: "+err.Error())
		} else {
			s.applyGraphToContext(ctx, p, &out, gc, max)
			out.Graph = gc
		}
	}

	c := store.Context{ID: ctxID, TokenID: p.TokenID, Agent: nz(in.Agent, p.Name), Workspace: ws, Project: in.Project, Task: in.Task, Domains: nonNil(domains), ExpiresAt: time.Now().UTC().Add(contextTTL)}
	if err := s.store.SaveContext(ctx, c); err != nil {
		return nil, ContextResolveOutput{}, err
	}
	out.ContextID = ctxID
	out.ExpiresAt = c.ExpiresAt
	switch {
	case out.Blocked:
		out.Next = "Stop and report block_reasons to the user; do not proceed until they are resolved."
	case len(out.Prerequisites) > 0:
		out.Next = "Read every policy, complete each prerequisite and record it with prerequisite_ack, then read the skills you need via skill_get."
	default:
		out.Next = "Follow the policies, then read the skills you need via skill_get. Call skill_resolve_for_tool before calling other MCP servers."
	}
	return nil, out, nil
}

func (s *Server) handlePolicyResolve(ctx context.Context, _ *mcp.CallToolRequest, in PolicyResolveInput) (*mcp.CallToolResult, PolicyResolveOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, PolicyResolveOutput{}, err
	}
	var acks map[string]store.PrerequisiteAck
	if in.ContextID != "" {
		c, err := s.loadContext(ctx, p, in.ContextID)
		if err != nil {
			return nil, PolicyResolveOutput{}, err
		}
		in.Workspace, in.Project, in.Domains = c.Workspace, c.Project, c.Domains
		if in.Task == "" {
			in.Task = c.Task
		}
		acks, _ = s.store.ListAcks(ctx, c.ID)
	}
	ws, err := s.resolveWorkspace(ctx, p, in.Workspace, in.Project)
	if err != nil {
		return nil, PolicyResolveOutput{}, err
	}
	expanded, err := s.store.ExpandDomains(ctx, in.Domains)
	if err != nil {
		return nil, PolicyResolveOutput{}, err
	}
	pol, err := s.resolveGoverned(ctx, p, situation{workspace: ws, project: in.Project, task: in.Task, domains: expanded, agent: in.Agent}, acks)
	if err != nil {
		return nil, PolicyResolveOutput{}, err
	}
	return nil, PolicyResolveOutput{
		Workspace:    ws,
		Policies:     nonNil(append(pol.policies, pol.prerequisites...)),
		Overridden:   pol.overridden,
		Blocked:      pol.blocked,
		BlockReasons: pol.blockReasons,
		Warnings:     pol.warnings,
	}, nil
}

func (s *Server) handleSkillResolveForTool(ctx context.Context, _ *mcp.CallToolRequest, in SkillResolveForToolInput) (*mcp.CallToolResult, SkillResolveForToolOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, SkillResolveForToolOutput{}, err
	}
	server := strings.ToLower(strings.TrimSpace(in.Server))
	if server == "" {
		return nil, SkillResolveForToolOutput{}, errors.New("server is required")
	}
	var acks map[string]store.PrerequisiteAck
	ws := in.Workspace
	if in.ContextID != "" {
		c, err := s.loadContext(ctx, p, in.ContextID)
		if err != nil {
			return nil, SkillResolveForToolOutput{}, err
		}
		if ws == "" {
			ws = c.Workspace
		}
		acks, _ = s.store.ListAcks(ctx, c.ID)
	}
	if ws, err = s.resolveWorkspace(ctx, p, ws, ""); err != nil {
		return nil, SkillResolveForToolOutput{}, err
	}
	op := strings.ToLower(strings.TrimSpace(in.Operation))

	skills, err := s.store.ListSkills(ctx, store.SkillFilter{Workspace: ws, MCPServer: server, ACL: s.acl(ctx, p, auth.CapRead), Limit: 500})
	if err != nil {
		return nil, SkillResolveForToolOutput{}, err
	}
	ids := make([]string, 0, len(skills))
	byID := map[string]store.Skill{}
	for _, sk := range skills {
		ids = append(ids, sk.ID)
		byID[sk.ID] = sk
	}
	bindings, err := s.store.ListToolBindings(ctx, ids)
	if err != nil {
		return nil, SkillResolveForToolOutput{}, err
	}
	out := SkillResolveForToolOutput{Server: server, Tool: in.Tool, Ready: true,
		Notice: "Advisory: this server does not block calls to other MCP servers. Enforce with agent hooks or an MCP gateway if required."}
	added := map[string]bool{}
	for _, b := range bindings {
		if added[b.SkillID] || !b.Matches(server, in.Tool, op) {
			continue
		}
		sk, ok := byID[b.SkillID]
		if !ok || sk.PublishStatus == "archived" {
			continue
		}
		added[sk.ID] = true
		why := fmt.Sprintf("bound to %s/%s (%s)", b.Server, nz(b.Tool, "*"), nz(b.Operation, "*"))
		it := s.itemFor(sk, why)
		governed := sk.SkillType == store.TypePolicy || sk.SkillType == store.TypePrerequisite
		if governed && sk.ApprovalStatus != "approved" {
			if sk.Required {
				out.Ready = false
				out.Missing = append(out.Missing, fmt.Sprintf("%q is required but not approved", sk.Name))
			}
			continue
		}
		switch sk.SkillType {
		case store.TypePrerequisite:
			it.AckStatus = ackStatus(acks, sk)
			if it.AckStatus != "completed" {
				out.Ready = false
				out.Missing = append(out.Missing, fmt.Sprintf("complete prerequisite %q and call prerequisite_ack (now: %s)", sk.Name, it.AckStatus))
			}
			out.Prerequisites = append(out.Prerequisites, it)
		case store.TypePolicy:
			out.Policies = append(out.Policies, it)
		default:
			out.Skills = append(out.Skills, it)
		}
	}
	if in.ContextID == "" && len(out.Prerequisites) > 0 {
		out.Missing = append(out.Missing, "no context_id given: call context_resolve to track prerequisite completion")
	}
	sortItems := func(items []ResolvedItem) {
		sort.SliceStable(items, func(i, j int) bool { return items[i].Priority > items[j].Priority })
	}
	sortItems(out.Prerequisites)
	sortItems(out.Policies)
	out.Prerequisites, out.Policies, out.Skills = nonNil(out.Prerequisites), nonNil(out.Policies), nonNil(out.Skills)
	return nil, out, nil
}

func (s *Server) handlePrerequisiteAck(ctx context.Context, _ *mcp.CallToolRequest, in PrerequisiteAckInput) (*mcp.CallToolResult, PrerequisiteAckOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, PrerequisiteAckOutput{}, err
	}
	c, err := s.loadContext(ctx, p, in.ContextID)
	if err != nil {
		return nil, PrerequisiteAckOutput{}, err
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status != "retrieved" && status != "completed" {
		return nil, PrerequisiteAckOutput{}, errors.New("status must be retrieved or completed")
	}
	sk, err := s.visibleSkill(ctx, p, auth.CapRead, in.SkillID)
	if err != nil {
		return nil, PrerequisiteAckOutput{}, err
	}
	if sk.Workspace != c.Workspace {
		return nil, PrerequisiteAckOutput{}, errors.New("skill is not in the context's workspace")
	}
	ack := store.PrerequisiteAck{ContextID: c.ID, SkillID: sk.ID, SkillVersion: sk.ActiveVersion, Status: status, Evidence: in.Evidence}
	if err := s.store.SaveAck(ctx, ack, p.TokenID); err != nil {
		return nil, PrerequisiteAckOutput{}, err
	}
	acks, _ := s.store.ListAcks(ctx, c.ID)
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "prerequisite_ack", "skill", sk.ID, "ok", map[string]string{"context_id": c.ID, "status": status, "version": sk.ActiveVersion})
	return nil, PrerequisiteAckOutput{Ack: acks[sk.ID]}, nil
}

func (s *Server) handleSkillResolve(ctx context.Context, _ *mcp.CallToolRequest, in SkillResolveInput) (*mcp.CallToolResult, SkillResolveOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, SkillResolveOutput{}, err
	}
	if strings.TrimSpace(in.Task) == "" {
		return nil, SkillResolveOutput{}, errors.New("task is required")
	}
	ws, err := s.resolveWorkspace(ctx, p, in.Workspace, in.Project)
	if err != nil {
		return nil, SkillResolveOutput{}, err
	}
	max := in.MaxResults
	if max <= 0 || max > 50 {
		max = defaultMaxResults
	}
	domains := in.Domains
	if len(domains) == 0 {
		sugg, _ := s.suggestDomains(ctx, p, in.Task, ws, 3)
		for _, d := range sugg {
			if d.Score >= 1 {
				domains = append(domains, d.ID)
			}
		}
	}
	expanded, err := s.store.ExpandDomains(ctx, domains)
	if err != nil {
		return nil, SkillResolveOutput{}, err
	}
	acl := s.acl(ctx, p, auth.CapRead)
	out := SkillResolveOutput{Workspace: ws, Domains: nonNil(domains)}
	seen := map[string]bool{}
	run := func(f store.SkillFilter, why string) error {
		f.Workspace, f.ACL, f.Limit = ws, acl, max*2
		hits, err := s.store.SearchSkills(ctx, store.SearchSkillsFilter{Query: in.Task, SkillFilter: f})
		if err != nil {
			return err
		}
		for _, h := range hits {
			if len(out.Skills) >= max || seen[h.Skill.ID] || h.Skill.PublishStatus == "archived" {
				continue
			}
			seen[h.Skill.ID] = true
			reasons := []string{why}
			if len(h.MatchedTerms) > 0 {
				reasons = append(reasons, "matched: "+strings.Join(h.MatchedTerms, ", "))
			}
			out.Skills = append(out.Skills, s.itemFor(h.Skill, reasons...))
		}
		return nil
	}
	if len(expanded) > 0 {
		if err := run(store.SkillFilter{Domains: expanded}, "matches the task in domain "+strings.Join(domains, ", ")); err != nil {
			return nil, SkillResolveOutput{}, err
		}
	}
	if len(out.Skills) < max {
		if err := run(store.SkillFilter{}, "matches the task"); err != nil {
			return nil, SkillResolveOutput{}, err
		}
	}
	out.Skills = nonNil(out.Skills)
	out.Hint = "Read a skill with skill_get. For policies and prerequisites, use context_resolve."
	return nil, out, nil
}
