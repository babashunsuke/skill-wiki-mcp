package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// GraphCreateEntityInput registers an entity without facts.
type GraphCreateEntityInput struct {
	Workspace   string   `json:"workspace,omitempty" jsonschema:"Workspace (default: inferred from project or the token)"`
	Label       string   `json:"label" jsonschema:"Name, e.g. GStreamer"`
	LabelJA     string   `json:"label_ja,omitempty" jsonschema:"Japanese name"`
	Class       string   `json:"class" jsonschema:"Class, e.g. swo:Framework (ontology_list_classes)"`
	Description string   `json:"description,omitempty" jsonschema:"Short description"`
	Aliases     []string `json:"aliases,omitempty" jsonschema:"Synonyms and spelling variants"`
	Project     string   `json:"project,omitempty" jsonschema:"Limit visibility to a project (default: whole workspace)"`
	SameAs      string   `json:"same_as,omitempty" jsonschema:"External IRI of the same thing (owl:sameAs)"`
}

// GraphCreateEntityOutput returns the new or existing entity.
type GraphCreateEntityOutput struct {
	store.CreateEntityResult
	Next string `json:"next"`
}

// GraphUpdateEntityInput edits an entity. Omitted fields are kept.
type GraphUpdateEntityInput struct {
	EntityID string `json:"entity_id" jsonschema:"Entity to edit (its ID never changes)"`
	store.EntityUpdate
}

func (s *Server) registerGraphEntityTools() {
	addTool(s, auth.CapContribute, &mcp.Tool{Name: "graph_create_entity",
		Description: "Register an entity (technology, hardware, failure, ...) without facts, as a proposal. An existing entity with the same name or synonym and a compatible class is returned instead of a duplicate."}, s.handleGraphCreateEntity)
	addTool(s, auth.CapEdit, &mcp.Tool{Name: "graph_update_entity",
		Description: "Edit an entity's label, Japanese label, description, class, or aliases (editor). The ID never changes; the old label is kept as an alias. Class changes that break existing facts are refused with reasons. Entities mirrored from skills or wiki articles accept alias changes only."}, s.handleGraphUpdateEntity)
}

func (s *Server) handleGraphCreateEntity(ctx context.Context, _ *mcp.CallToolRequest, in GraphCreateEntityInput) (*mcp.CallToolResult, GraphCreateEntityOutput, error) {
	p, err := requireAny(ctx, auth.CapContribute)
	if err != nil {
		return nil, GraphCreateEntityOutput{}, err
	}
	ws, err := s.resolveWorkspace(ctx, p, in.Workspace, in.Project)
	if err != nil {
		return nil, GraphCreateEntityOutput{}, err
	}
	if !s.allowed(ctx, p, auth.CapContribute, ws, in.Project) {
		return nil, GraphCreateEntityOutput{}, permissionDenied(auth.CapContribute)
	}
	res, err := s.store.CreateEntity(ctx, ws, store.EntityRef{Label: in.Label, LabelJA: in.LabelJA, Class: in.Class, Description: in.Description,
		Aliases: in.Aliases, Project: in.Project, SameAs: in.SameAs}, p.Name, s.acl(ctx, p, auth.CapRead))
	if err != nil {
		return nil, GraphCreateEntityOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "graph_create_entity", "graph_entity", res.Entity.ID, "ok", map[string]any{"created": res.Created})
	out := GraphCreateEntityOutput{CreateEntityResult: *res}
	if res.Created {
		out.Next = "The entity is a proposal: a reviewer approves it with graph_review_facts (entity_ids). Add facts about it with graph_propose_facts."
	} else {
		out.Next = "Reuse the existing entity ID in graph_propose_facts."
	}
	return nil, out, nil
}

func (s *Server) handleGraphUpdateEntity(ctx context.Context, _ *mcp.CallToolRequest, in GraphUpdateEntityInput) (*mcp.CallToolResult, store.UpdateEntityResult, error) {
	p, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, store.UpdateEntityResult{}, err
	}
	readACL := s.acl(ctx, p, auth.CapRead)
	e, err := s.store.GetEntity(ctx, in.EntityID, readACL)
	if err != nil {
		return nil, store.UpdateEntityResult{}, fmt.Errorf("entity %s: %w", in.EntityID, errNotFound)
	}
	if e.ID != in.EntityID {
		return nil, store.UpdateEntityResult{}, fmt.Errorf("entity %s was merged into %s; edit that entity", in.EntityID, e.ID)
	}
	if !s.allowed(ctx, p, auth.CapEdit, e.Workspace, e.Project) {
		return nil, store.UpdateEntityResult{}, permissionDenied(auth.CapEdit)
	}
	res, err := s.store.UpdateEntity(ctx, in.EntityID, in.EntityUpdate, p.Name, readACL)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, store.UpdateEntityResult{}, fmt.Errorf("entity %s: %w", in.EntityID, errNotFound)
		}
		return nil, store.UpdateEntityResult{}, err
	}
	if len(res.Changed) > 0 {
		_ = s.store.RecordAudit(ctx, p.TokenID, string(p.Role), "graph_update_entity", "graph_entity", e.ID, "ok", map[string]any{
			"changed": res.Changed, "before": map[string]string{"label": e.Label, "label_ja": e.LabelJA, "class": e.Class, "description": e.Description}, "update": in.EntityUpdate})
	}
	return nil, *res, nil
}
