package mcpserver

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
	"github.com/babashunsuke/skill-wiki-mcp/internal/version"
)

// ---- Workspaces ----

type WorkspaceListInput struct{}

type WorkspaceListOutput struct {
	Workspaces []store.Workspace `json:"workspaces"`
}

type WorkspaceGetInput struct {
	Name string `json:"name" jsonschema:"Workspace name"`
}

type WorkspaceGetOutput struct {
	Workspace store.Workspace      `json:"workspace"`
	Projects  []store.ProjectCount `json:"projects"`
}

type WorkspaceWriteInput struct {
	Name                string   `json:"name" jsonschema:"Workspace name, e.g. personal, corporate"`
	Description         *string  `json:"description,omitempty" jsonschema:"Description"`
	RequireTrustedAgent *bool    `json:"require_trusted_agent,omitempty" jsonschema:"Only tokens with trusted_environment may access (for corporate data)"`
	Projects            []string `json:"projects,omitempty" jsonschema:"Projects to create in this workspace"`
}

type WorkspaceWriteOutput struct {
	Workspace store.Workspace `json:"workspace"`
}

// ---- Domains ----

type DomainListInput struct{}

type DomainListOutput struct {
	Domains []store.Domain `json:"domains"`
}

type DomainGetInput struct {
	ID string `json:"id" jsonschema:"Domain ID or alias"`
}

type DomainGetOutput struct {
	Domain   store.Domain   `json:"domain"`
	Children []store.Domain `json:"children"`
}

type DomainWriteInput struct {
	ID          string   `json:"id" jsonschema:"Domain ID (lowercase slug), e.g. video-processing"`
	Name        string   `json:"name,omitempty" jsonschema:"Display name"`
	ParentID    *string  `json:"parent_id,omitempty" jsonschema:"Parent domain ID ('' = top level)"`
	Description *string  `json:"description,omitempty" jsonschema:"Description"`
	Aliases     []string `json:"aliases,omitempty" jsonschema:"Alternative names (replaces the list)"`
	Related     []string `json:"related,omitempty" jsonschema:"Related domain IDs (replaces the list)"`
	LabelEN     *string  `json:"label_en,omitempty" jsonschema:"English preferred label (skos:prefLabel@en)"`
	LabelJA     *string  `json:"label_ja,omitempty" jsonschema:"Japanese preferred label (skos:prefLabel@ja)"`
}

type DomainWriteOutput struct {
	Domain store.Domain `json:"domain"`
}

type DomainDeleteInput struct {
	ID string `json:"id" jsonschema:"Domain ID or alias to delete (children move to its parent)"`
}

type DomainDeleteOutput struct {
	Deleted bool `json:"deleted"`
}

type DomainMergeInput struct {
	SourceID string `json:"source_id" jsonschema:"Duplicate domain to merge away"`
	TargetID string `json:"target_id" jsonschema:"Domain to keep"`
}

type DomainSuggestInput struct {
	Text      string `json:"text" jsonschema:"Task goal or skill text to classify"`
	Workspace string `json:"workspace,omitempty" jsonschema:"Workspace used to learn from existing skills"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum suggestions (default 5)"`
}

type DomainSuggestOutput struct {
	Suggestions []DomainSuggestion `json:"suggestions"`
}

// DomainSuggestion is a proposed domain with the reason it was suggested.
type DomainSuggestion struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Score  float64 `json:"score"`
	Reason string  `json:"reason"`
}

// ---- Skill classification and review ----

type SkillClassifyInput struct {
	SkillID          string              `json:"skill_id" jsonschema:"Target skill ID"`
	ExpectedRevision int                 `json:"expected_revision,omitempty" jsonschema:"Current revision (optimistic lock)"`
	Type             *string             `json:"type,omitempty" jsonschema:"Skill type"`
	Domains          []string            `json:"domains,omitempty" jsonschema:"Replace domains"`
	Priority         *int                `json:"priority,omitempty" jsonschema:"Higher wins"`
	Required         *bool               `json:"required,omitempty" jsonschema:"Always apply when conditions match"`
	AppliesTo        *store.AppliesTo    `json:"applies_to,omitempty" jsonschema:"Conditions: projects, domains, keywords, agents"`
	RequiredEnv      []string            `json:"required_env,omitempty" jsonschema:"Required runtime environment, e.g. ubuntu-24.04, yocto-scarthgap"`
	EffectiveAt      *time.Time          `json:"effective_at,omitempty" jsonschema:"Policy effective date (RFC 3339)"`
	ExpiresAt        *time.Time          `json:"expires_at,omitempty" jsonschema:"Expiry date (RFC 3339)"`
	ToolBindings     []store.ToolBinding `json:"tool_bindings,omitempty" jsonschema:"Replace MCP tool bindings: {server, tool, operation}"`
	DependsOn        []string            `json:"depends_on,omitempty" jsonschema:"Replace skill IDs this skill depends on"`
	Related          []string            `json:"related,omitempty" jsonschema:"Replace related skill IDs"`
	ConflictsWith    []string            `json:"conflicts_with,omitempty" jsonschema:"Replace skill IDs this one conflicts with (policies)"`
	Supersedes       []string            `json:"supersedes,omitempty" jsonschema:"Replace skill IDs this one supersedes"`
}

type SkillClassifyOutput struct {
	Skill         store.Skill `json:"skill"`
	Domains       []string    `json:"domains"`
	ApprovalReset bool        `json:"approval_reset,omitempty"`
}

type SkillReviewInput struct {
	SkillID  string `json:"skill_id" jsonschema:"Skill (policy, prerequisite, or draft) to review"`
	Decision string `json:"decision" jsonschema:"approve, reject, or pending"`
	Note     string `json:"note,omitempty" jsonschema:"Review note (recorded in the audit log)"`
}

type SkillReviewOutput struct {
	SkillID        string `json:"skill_id"`
	ApprovalStatus string `json:"approval_status"`
	ApprovedBy     string `json:"approved_by,omitempty"`
}

type SkillDependenciesInput struct {
	SkillID  string `json:"skill_id" jsonschema:"Skill whose dependencies to resolve"`
	MaxDepth int    `json:"max_depth,omitempty" jsonschema:"Traversal depth (default 10)"`
}

// DependencyItem is a resolved dependency.
type DependencyItem struct {
	SkillID   string `json:"skill_id"`
	Name      string `json:"name,omitempty"`
	Version   string `json:"version,omitempty"`
	URI       string `json:"uri,omitempty"`
	Depth     int    `json:"depth"`
	Via       string `json:"via,omitempty"`
	Available bool   `json:"available"`
}

type SkillDependenciesOutput struct {
	SkillID      string           `json:"skill_id"`
	Dependencies []DependencyItem `json:"dependencies"`
	Cycles       [][]string       `json:"cycles,omitempty"`
	Unavailable  int              `json:"unavailable"`
}

type SkillRelatedInput struct {
	SkillID string `json:"skill_id" jsonschema:"Starting skill"`
	Limit   int    `json:"limit,omitempty" jsonschema:"Maximum skills (default 10)"`
}

// RelatedSkill is a skill related to another, with the reason.
type RelatedSkill struct {
	SkillID string `json:"skill_id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Reason  string `json:"reason"`
}

type SkillRelatedOutput struct {
	Skills []RelatedSkill         `json:"skills"`
	Wiki   []store.RelatedWikiRef `json:"wiki"`
}

type ServerCapabilitiesInput struct{}

type ServerCapabilitiesOutput struct {
	Service         string `json:"service"`
	Version         string `json:"version"`
	MCPSDK          string `json:"mcp_sdk"`
	SkillsExtension struct {
		ID             string `json:"id"`
		Spec           string `json:"spec"`
		BaseProtocol   string `json:"base_protocol"`
		DirectoryRead  bool   `json:"directory_read"`
		ServesStatuses string `json:"serves"`
	} `json:"skills_extension"`
	YourRole       string   `json:"your_role"`
	YourWorkspaces []string `json:"your_workspaces"`
	SkillTypes     []string `json:"skill_types"`
	Roles          []string `json:"roles"`
	Semantic       bool     `json:"semantic_search"`
	Notes          []string `json:"notes"`
}

func (s *Server) registerKnowledgeTools() {
	addTool(s, auth.CapRead, &mcp.Tool{Name: "workspace_list", Description: "List workspaces you can access with project and skill counts."}, s.handleWorkspaceList)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "workspace_get", Description: "Get a workspace and its projects."}, s.handleWorkspaceGet)
	addTool(s, auth.CapAdmin, &mcp.Tool{Name: "workspace_create", Description: "Create a workspace (independent access-control unit). Admin only."}, s.handleWorkspaceCreate)
	addTool(s, auth.CapAdmin, &mcp.Tool{Name: "workspace_update", Description: "Update a workspace description, trust requirement, or add projects. Admin only."}, s.handleWorkspaceUpdate)

	addTool(s, auth.CapRead, &mcp.Tool{Name: "domain_list", Description: "List knowledge domains as a tree (parent_id), with aliases, related domains, and visible skill counts."}, s.handleDomainList)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "domain_get", Description: "Get a knowledge domain (by ID or alias) and its sub-domains."}, s.handleDomainGet)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "domain_suggest", Description: "Suggest knowledge domains for a task goal or skill text (for classification)."}, s.handleDomainSuggest)
	addTool(s, auth.CapEdit, &mcp.Tool{Name: "domain_create", Description: "Create a knowledge domain (optionally under a parent)."}, s.handleDomainCreate)
	addTool(s, auth.CapEdit, &mcp.Tool{Name: "domain_update", Description: "Rename, move, describe, alias, or relate a knowledge domain."}, s.handleDomainUpdate)
	addTool(s, auth.CapEdit, &mcp.Tool{Name: "domain_delete", Description: "Delete a knowledge domain; children move up, skills only lose the label."}, s.handleDomainDelete)
	addTool(s, auth.CapEdit, &mcp.Tool{Name: "domain_merge", Description: "Merge a duplicate domain into another; the old ID becomes an alias."}, s.handleDomainMerge)

	addTool(s, auth.CapEdit, &mcp.Tool{Name: "skill_classify", Description: "Set a skill's type, domains, conditions, priority, MCP tool bindings, and dependency/related links (SKILL.md is untouched)."}, s.handleSkillClassify)
	addTool(s, auth.CapReview, &mcp.Tool{Name: "skill_review", Description: "Approve or reject a policy, prerequisite, or draft skill. Reviewer role."}, s.handleSkillReview)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "skill_dependencies", Description: "Resolve a skill's transitive depends_on skills and report circular dependencies."}, s.handleSkillDependencies)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "skill_related", Description: "Find skills related by explicit links, shared domains, or shared wiki articles."}, s.handleSkillRelated)
	addTool(s, auth.CapRead, &mcp.Tool{Name: "server_capabilities", Description: "Show supported specs, SDK versions, your role and workspaces, and skill types."}, s.handleServerCapabilities)
}

func (s *Server) handleWorkspaceList(ctx context.Context, _ *mcp.CallToolRequest, _ WorkspaceListInput) (*mcp.CallToolResult, WorkspaceListOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, WorkspaceListOutput{}, err
	}
	ws, err := s.store.ListWorkspaces(ctx, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, WorkspaceListOutput{}, err
	}
	return nil, WorkspaceListOutput{Workspaces: nonNil(ws)}, nil
}

func (s *Server) handleWorkspaceGet(ctx context.Context, _ *mcp.CallToolRequest, in WorkspaceGetInput) (*mcp.CallToolResult, WorkspaceGetOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, WorkspaceGetOutput{}, err
	}
	if !s.allowed(ctx, p, auth.CapRead, in.Name, "") {
		return nil, WorkspaceGetOutput{}, fmt.Errorf("workspace %q: %w", in.Name, errNotFound)
	}
	w, err := s.store.GetWorkspace(ctx, in.Name)
	if err != nil {
		return nil, WorkspaceGetOutput{}, fmt.Errorf("workspace %q: %w", in.Name, errNotFound)
	}
	all, err := s.store.ListProjects(ctx, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, WorkspaceGetOutput{}, err
	}
	var projects []store.ProjectCount
	for _, pc := range all {
		if pc.Workspace == in.Name {
			projects = append(projects, pc)
		}
	}
	return nil, WorkspaceGetOutput{Workspace: *w, Projects: nonNil(projects)}, nil
}

func (s *Server) handleWorkspaceCreate(ctx context.Context, _ *mcp.CallToolRequest, in WorkspaceWriteInput) (*mcp.CallToolResult, WorkspaceWriteOutput, error) {
	p, err := requireAny(ctx, auth.CapAdmin)
	if err != nil {
		return nil, WorkspaceWriteOutput{}, err
	}
	name := strings.TrimSpace(in.Name)
	// Creating a workspace requires admin over it (a "*" grant or an explicit one).
	if !p.Can(auth.CapAdmin, name, "") {
		return nil, WorkspaceWriteOutput{}, permissionDenied(auth.CapAdmin)
	}
	w, err := s.store.CreateWorkspace(ctx, store.WorkspaceInput{Name: name, Description: in.Description, RequireTrustedAgent: in.RequireTrustedAgent})
	if err != nil {
		return nil, WorkspaceWriteOutput{}, err
	}
	for _, proj := range in.Projects {
		if err := s.store.CreateProject(ctx, strings.TrimSpace(proj), name); err != nil {
			return nil, WorkspaceWriteOutput{}, err
		}
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "workspace_create", "workspace", name, "ok", in)
	w, _ = s.store.GetWorkspace(ctx, name)
	return nil, WorkspaceWriteOutput{Workspace: *w}, nil
}

func (s *Server) handleWorkspaceUpdate(ctx context.Context, _ *mcp.CallToolRequest, in WorkspaceWriteInput) (*mcp.CallToolResult, WorkspaceWriteOutput, error) {
	p, err := requireAny(ctx, auth.CapAdmin)
	if err != nil {
		return nil, WorkspaceWriteOutput{}, err
	}
	if !s.allowed(ctx, p, auth.CapAdmin, in.Name, "") {
		return nil, WorkspaceWriteOutput{}, permissionDenied(auth.CapAdmin)
	}
	w, err := s.store.UpdateWorkspace(ctx, store.WorkspaceInput{Name: in.Name, Description: in.Description, RequireTrustedAgent: in.RequireTrustedAgent})
	if err != nil {
		return nil, WorkspaceWriteOutput{}, err
	}
	for _, proj := range in.Projects {
		if err := s.store.CreateProject(ctx, strings.TrimSpace(proj), in.Name); err != nil {
			return nil, WorkspaceWriteOutput{}, err
		}
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "workspace_update", "workspace", in.Name, "ok", in)
	w, _ = s.store.GetWorkspace(ctx, in.Name)
	return nil, WorkspaceWriteOutput{Workspace: *w}, nil
}

func (s *Server) handleDomainList(ctx context.Context, _ *mcp.CallToolRequest, _ DomainListInput) (*mcp.CallToolResult, DomainListOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, DomainListOutput{}, err
	}
	ds, err := s.store.ListDomains(ctx, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, DomainListOutput{}, err
	}
	return nil, DomainListOutput{Domains: nonNil(ds)}, nil
}

func (s *Server) handleDomainGet(ctx context.Context, _ *mcp.CallToolRequest, in DomainGetInput) (*mcp.CallToolResult, DomainGetOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, DomainGetOutput{}, err
	}
	d, children, err := s.store.GetDomain(ctx, in.ID, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, DomainGetOutput{}, err
	}
	return nil, DomainGetOutput{Domain: *d, Children: nonNil(children)}, nil
}

func (s *Server) handleDomainCreate(ctx context.Context, _ *mcp.CallToolRequest, in DomainWriteInput) (*mcp.CallToolResult, DomainWriteOutput, error) {
	p, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, DomainWriteOutput{}, err
	}
	d, err := s.store.CreateDomain(ctx, store.DomainInput{ID: in.ID, Name: in.Name, ParentID: in.ParentID, Description: in.Description, Aliases: in.Aliases, Related: in.Related, LabelEN: in.LabelEN, LabelJA: in.LabelJA})
	if err != nil {
		return nil, DomainWriteOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "domain_create", "domain", d.ID, "ok", in)
	return nil, DomainWriteOutput{Domain: *d}, nil
}

func (s *Server) handleDomainUpdate(ctx context.Context, _ *mcp.CallToolRequest, in DomainWriteInput) (*mcp.CallToolResult, DomainWriteOutput, error) {
	p, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, DomainWriteOutput{}, err
	}
	d, err := s.store.UpdateDomain(ctx, store.DomainInput{ID: in.ID, Name: in.Name, ParentID: in.ParentID, Description: in.Description, Aliases: in.Aliases, Related: in.Related, LabelEN: in.LabelEN, LabelJA: in.LabelJA})
	if err != nil {
		return nil, DomainWriteOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "domain_update", "domain", d.ID, "ok", in)
	return nil, DomainWriteOutput{Domain: *d}, nil
}

func (s *Server) handleDomainDelete(ctx context.Context, _ *mcp.CallToolRequest, in DomainDeleteInput) (*mcp.CallToolResult, DomainDeleteOutput, error) {
	p, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, DomainDeleteOutput{}, err
	}
	if err := s.store.DeleteDomain(ctx, in.ID); err != nil {
		return nil, DomainDeleteOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "domain_delete", "domain", in.ID, "ok", nil)
	return nil, DomainDeleteOutput{Deleted: true}, nil
}

func (s *Server) handleDomainMerge(ctx context.Context, _ *mcp.CallToolRequest, in DomainMergeInput) (*mcp.CallToolResult, DomainWriteOutput, error) {
	p, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, DomainWriteOutput{}, err
	}
	d, err := s.store.MergeDomains(ctx, in.SourceID, in.TargetID)
	if err != nil {
		return nil, DomainWriteOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "domain_merge", "domain", d.ID, "ok", in)
	return nil, DomainWriteOutput{Domain: *d}, nil
}

func (s *Server) handleDomainSuggest(ctx context.Context, _ *mcp.CallToolRequest, in DomainSuggestInput) (*mcp.CallToolResult, DomainSuggestOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, DomainSuggestOutput{}, err
	}
	limit := in.Limit
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	sugg, err := s.suggestDomains(ctx, p, in.Text, in.Workspace, limit)
	if err != nil {
		return nil, DomainSuggestOutput{}, err
	}
	return nil, DomainSuggestOutput{Suggestions: nonNil(sugg)}, nil
}

// suggestDomains proposes domains for text by matching its terms against
// domain IDs, names, aliases, and descriptions, and against the domains of
// visible skills that match the text.
func (s *Server) suggestDomains(ctx context.Context, p *auth.Principal, text, workspace string, limit int) ([]DomainSuggestion, error) {
	terms := store.ExtractTerms(text)
	if len(terms) == 0 {
		return nil, nil
	}
	acl := s.acl(ctx, p, auth.CapRead)
	domains, err := s.store.ListDomains(ctx, acl)
	if err != nil {
		return nil, err
	}
	byID := map[string]store.Domain{}
	scores := map[string]float64{}
	reasons := map[string][]string{}
	for _, d := range domains {
		byID[d.ID] = d
		hay := strings.ToLower(d.ID + " " + d.Name + " " + strings.Join(d.Aliases, " ") + " " + d.Description)
		for _, t := range terms {
			if strings.Contains(hay, t.Text) {
				scores[d.ID] += 3 * t.Weight
				reasons[d.ID] = append(reasons[d.ID], fmt.Sprintf("matches %q", t.Text))
			}
		}
	}
	// Learn from existing skills: domains of the best matching skills.
	hits, err := s.store.SearchSkills(ctx, store.SearchSkillsFilter{
		Query:       text,
		SkillFilter: store.SkillFilter{Workspace: workspace, ACL: acl, Limit: 10},
	})
	if err == nil {
		for _, h := range hits {
			for _, d := range h.Domains {
				scores[d] += 1
				if len(reasons[d]) < 4 {
					reasons[d] = append(reasons[d], "used by skill "+h.Skill.Slug)
				}
			}
		}
	}
	// A matching sub-domain also suggests its parent.
	for id, sc := range scores {
		if parent := byID[id].ParentID; parent != "" && sc > 0 {
			if _, ok := scores[parent]; !ok {
				scores[parent] = sc / 2
				reasons[parent] = append(reasons[parent], "parent of "+id)
			}
		}
	}
	var out []DomainSuggestion
	for id, sc := range scores {
		d, ok := byID[id]
		if !ok || sc <= 0 {
			continue
		}
		out = append(out, DomainSuggestion{ID: id, Name: d.Name, Score: float64(int(sc*100)) / 100, Reason: strings.Join(dedupe(reasons[id]), ", ")})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func dedupe(in []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, s := range in {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func isGoverned(sk *store.Skill) bool {
	return sk.SkillType == store.TypePolicy || sk.SkillType == store.TypePrerequisite
}

func (s *Server) handleSkillClassify(ctx context.Context, _ *mcp.CallToolRequest, in SkillClassifyInput) (*mcp.CallToolResult, SkillClassifyOutput, error) {
	p, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, SkillClassifyOutput{}, err
	}
	sk, err := s.visibleSkill(ctx, p, auth.CapEdit, in.SkillID)
	if err != nil {
		return nil, SkillClassifyOutput{}, err
	}
	if in.Type != nil && !store.ValidSkillType(*in.Type) {
		return nil, SkillClassifyOutput{}, fmt.Errorf("invalid type %q (valid: %s)", *in.Type, strings.Join(store.SkillTypes, ", "))
	}
	canReview := s.allowed(ctx, p, auth.CapReview, sk.Workspace, sk.Project)
	governedChange := in.Type != nil || in.Required != nil || in.AppliesTo != nil || in.Priority != nil ||
		in.EffectiveAt != nil || in.ExpiresAt != nil || in.ToolBindings != nil || in.ConflictsWith != nil
	if isGoverned(sk) && sk.ApprovalStatus == "approved" && governedChange && !canReview {
		return nil, SkillClassifyOutput{}, errors.New("permission denied: this policy/prerequisite is approved; only a reviewer can change how it applies")
	}
	willBeGoverned := isGoverned(sk) || (in.Type != nil && (*in.Type == store.TypePolicy || *in.Type == store.TypePrerequisite))
	// A non-reviewer change to how a governed skill applies sends it back to review.
	reset := willBeGoverned && governedChange && !canReview
	if in.Type != nil && !isGoverned(sk) && willBeGoverned && sk.ApprovalStatus != "approved" {
		reset = true
	}

	// Relation targets must be visible to the caller.
	var rels []store.SkillRelation
	var relTypes []string
	addRels := func(ids []string, rel string) error {
		if ids == nil {
			return nil
		}
		relTypes = append(relTypes, rel)
		for _, id := range ids {
			if _, err := s.visibleSkill(ctx, p, auth.CapRead, id); err != nil {
				return fmt.Errorf("%s target: %w", rel, err)
			}
			rels = append(rels, store.SkillRelation{TargetSkillID: id, Relation: rel})
		}
		return nil
	}
	for _, r := range []struct {
		ids []string
		rel string
	}{{in.DependsOn, store.RelDependsOn}, {in.Related, store.RelRelated}, {in.ConflictsWith, store.RelConflictsWith}, {in.Supersedes, store.RelSupersedes}} {
		if err := addRels(r.ids, r.rel); err != nil {
			return nil, SkillClassifyOutput{}, err
		}
	}

	updated, err := s.store.UpdateSkillMetadata(ctx, store.SkillMetadataUpdate{
		SkillID:          sk.ID,
		ExpectedRevision: in.ExpectedRevision,
		SkillType:        in.Type,
		Priority:         in.Priority,
		Required:         in.Required,
		AppliesTo:        in.AppliesTo,
		RequiredEnv:      in.RequiredEnv,
		EffectiveAt:      in.EffectiveAt,
		ExpiresAt:        in.ExpiresAt,
		Domains:          in.Domains,
		ResetApproval:    reset,
	})
	if err != nil {
		return nil, SkillClassifyOutput{}, err
	}
	if len(relTypes) > 0 {
		if err := s.store.SetSkillRelations(ctx, sk.ID, rels, relTypes); err != nil {
			return nil, SkillClassifyOutput{}, err
		}
	}
	if in.ToolBindings != nil {
		if err := s.store.SetToolBindings(ctx, sk.ID, in.ToolBindings, uuid.NewString); err != nil {
			return nil, SkillClassifyOutput{}, err
		}
	}
	doms, _ := s.store.SkillDomainsMap(ctx, []string{sk.ID})
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "skill_classify", "skill", sk.ID, "ok", in)
	return nil, SkillClassifyOutput{Skill: *updated, Domains: nonNil(doms[sk.ID]), ApprovalReset: reset}, nil
}

func (s *Server) handleSkillReview(ctx context.Context, _ *mcp.CallToolRequest, in SkillReviewInput) (*mcp.CallToolResult, SkillReviewOutput, error) {
	p, err := requireAny(ctx, auth.CapReview)
	if err != nil {
		return nil, SkillReviewOutput{}, err
	}
	sk, err := s.visibleSkill(ctx, p, auth.CapReview, in.SkillID)
	if err != nil {
		return nil, SkillReviewOutput{}, err
	}
	var status string
	switch strings.ToLower(strings.TrimSpace(in.Decision)) {
	case "approve", "approved":
		status = "approved"
	case "reject", "rejected":
		status = "rejected"
	case "pending":
		status = "pending"
	default:
		return nil, SkillReviewOutput{}, errors.New("decision must be approve, reject, or pending")
	}
	// Separation of duties: the author of the active version cannot approve it (admins excepted).
	if status == "approved" && !s.allowed(ctx, p, auth.CapAdmin, sk.Workspace, sk.Project) {
		if ver, _, err := s.store.GetSkillVersion(ctx, sk.ID, sk.ActiveVersion); err == nil && ver.CreatedBy == p.Name {
			return nil, SkillReviewOutput{}, errors.New("permission denied: you registered this version; another reviewer must approve it")
		}
	}
	updated, err := s.store.SetSkillApproval(ctx, sk.ID, status, p.Name)
	if err != nil {
		return nil, SkillReviewOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "skill_review", "skill", sk.ID, "ok", map[string]string{"decision": status, "note": in.Note, "version": sk.ActiveVersion})
	return nil, SkillReviewOutput{SkillID: sk.ID, ApprovalStatus: updated.ApprovalStatus, ApprovedBy: updated.ApprovedBy}, nil
}

func (s *Server) handleSkillDependencies(ctx context.Context, _ *mcp.CallToolRequest, in SkillDependenciesInput) (*mcp.CallToolResult, SkillDependenciesOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, SkillDependenciesOutput{}, err
	}
	sk, err := s.visibleSkill(ctx, p, auth.CapRead, in.SkillID)
	if err != nil {
		return nil, SkillDependenciesOutput{}, err
	}
	items, cycles, unavailable, err := s.resolveDeps(ctx, p, []string{sk.ID}, in.MaxDepth)
	if err != nil {
		return nil, SkillDependenciesOutput{}, err
	}
	return nil, SkillDependenciesOutput{SkillID: sk.ID, Dependencies: nonNil(items), Cycles: cycles, Unavailable: unavailable}, nil
}

// resolveDeps resolves transitive dependencies; ones the caller cannot see
// are reported as unavailable without revealing their names.
func (s *Server) resolveDeps(ctx context.Context, p *auth.Principal, roots []string, maxDepth int) ([]DependencyItem, [][]string, int, error) {
	nodes, cycles, err := s.store.ResolveDependencies(ctx, roots, maxDepth)
	if err != nil {
		return nil, nil, 0, err
	}
	var items []DependencyItem
	unavailable := 0
	for _, n := range nodes {
		it := DependencyItem{SkillID: n.SkillID, Depth: n.Depth, Via: n.Via}
		if d, err := s.store.GetSkillByID(ctx, n.SkillID); err == nil && s.allowed(ctx, p, auth.CapRead, d.Workspace, d.Project) {
			it.Name = d.Name
			it.Version = d.ActiveVersion
			it.URI = skillURI(d.Project, d.Slug, "SKILL.md")
			it.Available = true
		} else {
			it.SkillID = ""
			unavailable++
		}
		items = append(items, it)
	}
	// Only report cycles made entirely of visible skills.
	var visibleCycles [][]string
	for _, c := range cycles {
		ok := true
		for _, id := range c {
			if d, err := s.store.GetSkillByID(ctx, id); err != nil || !s.allowed(ctx, p, auth.CapRead, d.Workspace, d.Project) {
				ok = false
				break
			}
		}
		if ok {
			visibleCycles = append(visibleCycles, c)
		}
	}
	return items, visibleCycles, unavailable, nil
}

func (s *Server) handleSkillRelated(ctx context.Context, _ *mcp.CallToolRequest, in SkillRelatedInput) (*mcp.CallToolResult, SkillRelatedOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, SkillRelatedOutput{}, err
	}
	sk, err := s.visibleSkill(ctx, p, auth.CapRead, in.SkillID)
	if err != nil {
		return nil, SkillRelatedOutput{}, err
	}
	limit := in.Limit
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	seen := map[string]bool{sk.ID: true}
	var out []RelatedSkill
	add := func(id, reason string) {
		if seen[id] || len(out) >= limit {
			return
		}
		o, err := s.store.GetSkillByID(ctx, id)
		if err != nil || !s.allowed(ctx, p, auth.CapRead, o.Workspace, o.Project) {
			return
		}
		seen[id] = true
		out = append(out, RelatedSkill{SkillID: o.ID, Name: o.Name, Type: o.SkillType, Reason: reason})
	}
	rels, _ := s.store.ListSkillRelations(ctx, sk.ID)
	for _, r := range rels {
		if r.SkillID == sk.ID {
			add(r.TargetSkillID, r.Relation)
		} else {
			add(r.SkillID, r.Relation+" (incoming)")
		}
	}
	doms, _ := s.store.SkillDomainsMap(ctx, []string{sk.ID})
	if len(doms[sk.ID]) > 0 {
		same, _ := s.store.ListSkills(ctx, store.SkillFilter{Domains: doms[sk.ID], Workspace: sk.Workspace, ACL: s.acl(ctx, p, auth.CapRead), Limit: limit * 2})
		for _, o := range same {
			add(o.ID, "shares domain")
		}
	}
	wikiRefs := s.visibleWikiRefs(ctx, p, sk.ID)
	for _, w := range wikiRefs {
		_, refs, _, err := s.visibleWiki(ctx, p, auth.CapRead, "", "", w.WikiID)
		if err != nil {
			continue
		}
		for _, r := range refs {
			add(r.SkillID, "cited together in wiki "+w.Slug)
		}
	}
	return nil, SkillRelatedOutput{Skills: nonNil(out), Wiki: nonNil(wikiRefs)}, nil
}

func (s *Server) handleServerCapabilities(ctx context.Context, _ *mcp.CallToolRequest, _ ServerCapabilitiesInput) (*mcp.CallToolResult, ServerCapabilitiesOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, ServerCapabilitiesOutput{}, err
	}
	var out ServerCapabilitiesOutput
	out.Service = "skill-wiki-mcp"
	out.Version = version.String()
	out.MCPSDK = "github.com/modelcontextprotocol/go-sdk v1.9.1"
	out.SkillsExtension.ID = sep2640ExtensionID
	out.SkillsExtension.Spec = "SEP-2640 (Final); ext-skills specification/beta"
	out.SkillsExtension.BaseProtocol = "2026-07-28"
	out.SkillsExtension.DirectoryRead = true
	out.SkillsExtension.ServesStatuses = "published skills you can read"
	out.YourRole = string(p.Role)
	ws, _ := s.store.ListWorkspaces(ctx, s.acl(ctx, p, auth.CapRead))
	for _, w := range ws {
		out.YourWorkspaces = append(out.YourWorkspaces, w.Name)
	}
	out.YourWorkspaces = nonNil(out.YourWorkspaces)
	out.SkillTypes = store.SkillTypes
	out.Roles = []string{"reader", "contributor", "editor", "reviewer", "publisher", "admin"}
	out.Semantic = s.embedder != nil
	out.Notes = []string{
		"Context, workspaces, and domains are provided by context_resolve and related tools, not by the Skills Extension.",
		"tools/list shows only the tools your highest role can use.",
		"This server does not enforce calls to other MCP servers; use agent hooks or an MCP gateway for enforcement.",
	}
	return nil, out, nil
}
