package mcpserver

// Experiences: what agents learned while working, such as a
// failed procedure, a workaround, or an environment difference. They start
// unverified and never become skills or policies automatically: a reviewer
// verifies or rejects them, and a person incorporates verified ones into a
// skill or wiki article.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// ExperienceRegisterInput records an experience.
type ExperienceRegisterInput struct {
	Workspace        string            `json:"workspace,omitempty" jsonschema:"Workspace (defaults to the project's or context's)"`
	Project          string            `json:"project,omitempty" jsonschema:"Project"`
	ContextID        string            `json:"context_id,omitempty" jsonschema:"Context the experience came from"`
	Kind             string            `json:"kind" jsonschema:"success, failure, fix, test-result, config, parameter, hardware-note, version-issue, tool-usage, or improvement"`
	Title            string            `json:"title" jsonschema:"One-line title"`
	Summary          string            `json:"summary,omitempty" jsonschema:"Short summary"`
	Content          string            `json:"content" jsonschema:"What happened, what was tried, and the result (Markdown)"`
	Environment      map[string]string `json:"environment,omitempty" jsonschema:"Environment, e.g. {os: ubuntu-24.04}"`
	Evidence         string            `json:"evidence,omitempty" jsonschema:"Evidence such as log excerpts (no secrets)"`
	Domains          []string          `json:"domains,omitempty" jsonschema:"Knowledge domains"`
	Tags             []string          `json:"tags,omitempty" jsonschema:"Tags"`
	RelatedSkillIDs  []string          `json:"related_skill_ids,omitempty" jsonschema:"Skills this experience is about"`
	RelatedWikiSlugs []string          `json:"related_wiki_slugs,omitempty" jsonschema:"Wiki articles this experience is about"`
	Agent            string            `json:"agent,omitempty" jsonschema:"Agent name"`
}

// ExperienceOutput returns one experience.
type ExperienceOutput struct {
	Experience store.Experience `json:"experience"`
	Notice     string           `json:"notice,omitempty"`
}

// ExperienceSearchInput searches experiences.
type ExperienceSearchInput struct {
	Query     string   `json:"query,omitempty" jsonschema:"Natural-language query"`
	Workspace string   `json:"workspace,omitempty" jsonschema:"Workspace"`
	Project   string   `json:"project,omitempty" jsonschema:"Project"`
	Kind      string   `json:"kind,omitempty" jsonschema:"Kind"`
	Status    []string `json:"status,omitempty" jsonschema:"Statuses (default: unverified, verified, incorporated)"`
	Domains   []string `json:"domains,omitempty" jsonschema:"Knowledge domains (includes sub-domains)"`
	SkillID   string   `json:"skill_id,omitempty" jsonschema:"Only experiences about this skill"`
	Limit     int      `json:"limit,omitempty" jsonschema:"Maximum results (default 10)"`
}

// ExperienceSearchOutput lists experiences.
type ExperienceSearchOutput struct {
	Experiences []store.Experience `json:"experiences"`
	Count       int                `json:"count"`
}

// ExperienceGetInput names an experience.
type ExperienceGetInput struct {
	ExperienceID string `json:"experience_id" jsonschema:"Experience ID"`
}

// ExperienceReviewInput reviews an experience.
type ExperienceReviewInput struct {
	ExperienceID string `json:"experience_id" jsonschema:"Experience ID"`
	Decision     string `json:"decision" jsonschema:"verified, rejected, or incorporated (reflected in a skill/wiki)"`
	Note         string `json:"note,omitempty" jsonschema:"Review note"`
}

func (s *Server) registerExperienceTools() {
	addTool(s, auth.CapContribute, &mcp.Tool{
		Name:        "experience_register",
		Description: "Record what you learned (failure, workaround, environment difference, improvement). Stored as unverified; it never changes skills or policies by itself.",
	}, s.handleExperienceRegister)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "experience_search",
		Description: "Search recorded experiences (natural language, Japanese or English). Unverified ones are marked as such.",
	}, s.handleExperienceSearch)
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "experience_get",
		Description: "Get one experience in full.",
	}, s.handleExperienceGet)
	addTool(s, auth.CapReview, &mcp.Tool{
		Name:        "experience_review",
		Description: "Mark an experience verified, rejected, or incorporated. Reviewer role.",
	}, s.handleExperienceReview)
}

const unverifiedNotice = "This experience is unverified: an agent's report that no reviewer has checked. Do not treat it as a procedure or policy."

func (s *Server) handleExperienceRegister(ctx context.Context, _ *mcp.CallToolRequest, in ExperienceRegisterInput) (*mcp.CallToolResult, ExperienceOutput, error) {
	p, err := requireAny(ctx, auth.CapContribute)
	if err != nil {
		return nil, ExperienceOutput{}, err
	}
	if !store.ValidExperienceKind(in.Kind) {
		return nil, ExperienceOutput{}, fmt.Errorf("invalid kind %q (valid: %s)", in.Kind, strings.Join(store.ExperienceKinds, ", "))
	}
	if strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Content) == "" {
		return nil, ExperienceOutput{}, errors.New("title and content are required")
	}
	ws, project := in.Workspace, in.Project
	if in.ContextID != "" {
		c, err := s.loadContext(ctx, p, in.ContextID)
		if err != nil {
			return nil, ExperienceOutput{}, err
		}
		ws = nz(ws, c.Workspace)
		project = nz(project, c.Project)
		if len(in.Domains) == 0 {
			in.Domains = c.Domains
		}
	}
	if ws, err = s.resolveWorkspace(ctx, p, ws, project); err != nil {
		return nil, ExperienceOutput{}, err
	}
	if !s.allowed(ctx, p, auth.CapContribute, ws, project) {
		return nil, ExperienceOutput{}, permissionDenied(auth.CapContribute)
	}
	// Secrets must never be stored.
	for name, text := range map[string]string{"title": in.Title, "summary": in.Summary, "content": in.Content, "evidence": in.Evidence} {
		if err := security.ScanSecrets([]byte(text), name); err != nil {
			return nil, ExperienceOutput{}, fmt.Errorf("refused: %w; remove the secret and try again", err)
		}
	}
	for k, v := range in.Environment {
		if err := security.ScanSecrets([]byte(k+"="+v), "environment"); err != nil {
			return nil, ExperienceOutput{}, fmt.Errorf("refused: %w", err)
		}
	}
	for _, id := range in.RelatedSkillIDs {
		sk, err := s.visibleSkill(ctx, p, auth.CapRead, id)
		if err != nil {
			return nil, ExperienceOutput{}, fmt.Errorf("related skill: %w", err)
		}
		if sk.Workspace != ws {
			return nil, ExperienceOutput{}, errors.New("related skills must be in the experience's workspace")
		}
	}
	var domains []string
	for _, d := range in.Domains {
		id, err := s.store.ResolveDomainID(ctx, d)
		if err != nil {
			return nil, ExperienceOutput{}, fmt.Errorf("domain %q: %w", d, err)
		}
		domains = append(domains, id)
	}
	now := time.Now().UTC()
	e := store.Experience{
		ID: uuid.NewString(), Workspace: ws, Project: project, Agent: nz(in.Agent, p.Name), Kind: in.Kind,
		Title: in.Title, Summary: in.Summary, Content: in.Content, Environment: in.Environment, Evidence: in.Evidence,
		Domains: domains, Tags: in.Tags, RelatedSkillIDs: in.RelatedSkillIDs, RelatedWikiSlugs: in.RelatedWikiSlugs,
		Status: "unverified", CreatedBy: p.Name, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.CreateExperience(ctx, e); err != nil {
		return nil, ExperienceOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "experience_register", "experience", e.ID, "ok", map[string]string{"workspace": ws, "kind": e.Kind})
	got, err := s.store.GetExperience(ctx, e.ID)
	if err != nil {
		return nil, ExperienceOutput{}, err
	}
	return nil, ExperienceOutput{Experience: *got, Notice: "Recorded as unverified. A reviewer must verify it before it is relied on."}, nil
}

// visibleExperience loads an experience the caller may read.
func (s *Server) visibleExperience(ctx context.Context, p *auth.Principal, c auth.Capability, id string) (*store.Experience, error) {
	e, err := s.store.GetExperience(ctx, id)
	if err != nil || !s.allowed(ctx, p, c, e.Workspace, e.Project) {
		return nil, fmt.Errorf("experience %s: %w", id, errNotFound)
	}
	return e, nil
}

func (s *Server) handleExperienceSearch(ctx context.Context, _ *mcp.CallToolRequest, in ExperienceSearchInput) (*mcp.CallToolResult, ExperienceSearchOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, ExperienceSearchOutput{}, err
	}
	domains, err := s.store.ExpandDomains(ctx, in.Domains)
	if err != nil {
		return nil, ExperienceSearchOutput{}, err
	}
	statuses := in.Status
	if len(statuses) == 0 {
		statuses = []string{"unverified", "verified", "incorporated"}
	}
	limit := in.Limit
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	exps, err := s.store.SearchExperiences(ctx, store.ExperienceFilter{
		Query: in.Query, Workspace: in.Workspace, Project: in.Project, Kind: in.Kind, Statuses: statuses,
		Domains: domains, SkillID: in.SkillID, ACL: s.acl(ctx, p, auth.CapRead), Limit: limit,
	})
	if err != nil {
		return nil, ExperienceSearchOutput{}, err
	}
	return nil, ExperienceSearchOutput{Experiences: nonNil(exps), Count: len(exps)}, nil
}

func (s *Server) handleExperienceGet(ctx context.Context, _ *mcp.CallToolRequest, in ExperienceGetInput) (*mcp.CallToolResult, ExperienceOutput, error) {
	p, err := requireRead(ctx)
	if err != nil {
		return nil, ExperienceOutput{}, err
	}
	e, err := s.visibleExperience(ctx, p, auth.CapRead, in.ExperienceID)
	if err != nil {
		return nil, ExperienceOutput{}, err
	}
	out := ExperienceOutput{Experience: *e}
	if e.Status == "unverified" {
		out.Notice = unverifiedNotice
	}
	return nil, out, nil
}

func (s *Server) handleExperienceReview(ctx context.Context, _ *mcp.CallToolRequest, in ExperienceReviewInput) (*mcp.CallToolResult, ExperienceOutput, error) {
	p, err := requireAny(ctx, auth.CapReview)
	if err != nil {
		return nil, ExperienceOutput{}, err
	}
	e, err := s.visibleExperience(ctx, p, auth.CapReview, in.ExperienceID)
	if err != nil {
		return nil, ExperienceOutput{}, err
	}
	status := strings.ToLower(strings.TrimSpace(in.Decision))
	switch status {
	case "verified", "rejected", "incorporated":
	case "verify", "approve":
		status = "verified"
	case "reject":
		status = "rejected"
	default:
		return nil, ExperienceOutput{}, errors.New("decision must be verified, rejected, or incorporated")
	}
	if status == "incorporated" && e.Status != "verified" && e.Status != "incorporated" {
		return nil, ExperienceOutput{}, errors.New("only a verified experience can be marked incorporated")
	}
	updated, err := s.store.ReviewExperience(ctx, e.ID, status, p.Name, in.Note)
	if err != nil {
		return nil, ExperienceOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "experience_review", "experience", e.ID, "ok", map[string]string{"decision": status, "note": in.Note})
	return nil, ExperienceOutput{Experience: *updated}, nil
}
