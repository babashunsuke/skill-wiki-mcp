package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// TestGraphFreshnessAndReviewScopes covers two graph guarantees:
//   - writes to skills (and their relations) are in the graph at the next read,
//     without graph_sync or the periodic sync;
//   - a reviewer limited to some projects cannot review facts, entities, or
//     instance proposals that touch other projects of the same workspace,
//     even when they can read them.
func TestGraphFreshnessAndReviewScopes(t *testing.T) {
	tokens := []config.TokenConfig{
		{ID: "root", Name: "root", TokenHash: hashToken("tok-root"), Role: "admin", Workspaces: []string{"*"}, TrustedEnvironment: true},
		{ID: "author", Name: "author", TokenHash: hashToken("tok-author"), Role: "contributor", Workspaces: []string{"alpha"}, Projects: []string{"*"}},
		{ID: "cam-rev", Name: "cam-reviewer", TokenHash: hashToken("tok-cam-rev"), Role: "reader", Workspaces: []string{"alpha"}, Projects: []string{"*"},
			Grants: []config.GrantConfig{{Workspace: "alpha", Role: "reviewer", Projects: []string{"cam"}}}},
		{ID: "all-rev", Name: "all-reviewer", TokenHash: hashToken("tok-all-rev"), Role: "reviewer", Workspaces: []string{"alpha"}, Projects: []string{"*"}},
	}
	httpSrv, cleanup := startTestServerWithTokens(t, t.TempDir(), tokens)
	defer cleanup()
	root := connectMCPClient(t, httpSrv.URL, "tok-root")
	author := connectMCPClient(t, httpSrv.URL, "tok-author")
	camRev := connectMCPClient(t, httpSrv.URL, "tok-cam-rev")
	allRev := connectMCPClient(t, httpSrv.URL, "tok-all-rev")

	mustCall[mcpserver.WorkspaceWriteOutput](t, root, "workspace_create", mcpserver.WorkspaceWriteInput{Name: "alpha", Projects: []string{"cam", "ops"}})
	reg := func(project, name string) string {
		t.Helper()
		return mustCall[mcpserver.SkillRegisterOutput](t, root, "skill_register", mcpserver.SkillRegisterInput{Project: project, Type: "procedure",
			Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD(name, "About "+name+".", "# "+name)}}}).SkillID
	}

	t.Run("writes are in the graph at the next read", func(t *testing.T) {
		pipe := reg("cam", "pipeline-fresh")
		setup := reg("cam", "setup-fresh")
		// No graph_sync: the entity exists right after skill_register.
		e := mustCall[mcpserver.GraphEntityOutput](t, author, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: "alpha:skill/" + pipe})
		if e.Entity.Class != "swo:Skill" || e.Entity.Origin != "system" {
			t.Fatalf("new skill not mirrored with its type: %+v", e.Entity)
		}
		mustCall[mcpserver.SkillClassifyOutput](t, root, "skill_classify", mcpserver.SkillClassifyInput{SkillID: pipe, DependsOn: []string{setup}})
		n := mustCall[mcpserver.GraphNeighborsOutput](t, author, "graph_get_neighbors", mcpserver.GraphNeighborsInput{EntityID: "alpha:skill/" + pipe, Direction: "out", Predicates: []string{"swo:dependsOn"}})
		if len(n.Edges) != 1 {
			t.Fatalf("new dependency not in the graph: %+v", n.Edges)
		}
		policy := "policy"
		mustCall[mcpserver.SkillClassifyOutput](t, root, "skill_classify", mcpserver.SkillClassifyInput{SkillID: setup, Type: &policy})
		e = mustCall[mcpserver.GraphEntityOutput](t, author, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: "alpha:skill/" + setup})
		if e.Entity.Class != "swo:Policy" {
			t.Fatalf("type change not reflected: %+v", e.Entity)
		}
	})

	camSkill := reg("cam", "cam-skill")
	opsSkill := reg("ops", "ops-skill")
	camID, opsID := "alpha:skill/"+camSkill, "alpha:skill/"+opsSkill

	t.Run("facts across projects need reviewer rights on both", func(t *testing.T) {
		out := mustCall[mcpserver.GraphProposeFactsOutput](t, author, "graph_propose_facts", mcpserver.GraphProposeFactsInput{Workspace: "alpha", Facts: []store.FactInput{
			{Subject: store.EntityRef{ID: camID}, Predicate: "swo:relatedTo", Object: &store.EntityRef{ID: opsID}},
			{Subject: store.EntityRef{ID: camID}, Predicate: "swo:runsOn", Object: &store.EntityRef{Label: "Jetson Orin", Class: "swo:Hardware"}},
		}})
		cross, local := out.Result.Facts[0].FactID, out.Result.Facts[1].FactID
		if cross == "" || local == "" {
			t.Fatalf("facts not created: %+v", out.Result.Facts)
		}
		// cam-reviewer can read the cross-project fact, but is a reviewer in cam only.
		if _, isErr := callToolJSON[mcpserver.GraphReviewFactsOutput](t, camRev, "graph_review_facts", mcpserver.GraphReviewFactsInput{FactIDs: []string{cross}, Decision: "approve"}); !isErr {
			t.Fatal("a cam-only reviewer approved a fact about an ops entity")
		}
		msg := toolErrorText(t, camRev, "graph_review_facts", mcpserver.GraphReviewFactsInput{FactIDs: []string{cross}, Decision: "reject"})
		if strings.Contains(msg, "ops") {
			t.Fatalf("denial names the other project: %s", msg)
		}
		// A fact between a cam entity and a workspace-wide entity is in scope.
		r := mustCall[mcpserver.GraphReviewFactsOutput](t, camRev, "graph_review_facts", mcpserver.GraphReviewFactsInput{FactIDs: []string{local}, Decision: "approve"})
		if r.Facts != 1 {
			t.Fatalf("in-scope review failed: %+v", r)
		}
		r = mustCall[mcpserver.GraphReviewFactsOutput](t, allRev, "graph_review_facts", mcpserver.GraphReviewFactsInput{FactIDs: []string{cross}, Decision: "approve"})
		if r.Facts != 1 {
			t.Fatalf("workspace reviewer could not approve: %+v", r)
		}
	})

	t.Run("rejecting an entity needs rights on its pending facts", func(t *testing.T) {
		out := mustCall[mcpserver.GraphProposeFactsOutput](t, author, "graph_propose_facts", mcpserver.GraphProposeFactsInput{Workspace: "alpha", Facts: []store.FactInput{
			{Subject: store.EntityRef{ID: opsID}, Predicate: "swo:uses", Object: &store.EntityRef{Label: "Prometheus", Class: "swo:Software"}},
		}})
		var prom string
		for _, e := range out.Result.Entities {
			if e.Created {
				prom = e.EntityID
			}
		}
		if prom == "" {
			t.Fatalf("entity not created: %+v", out.Result.Entities)
		}
		// Prometheus is workspace-wide, but rejecting it would reject a fact about an ops skill.
		if _, isErr := callToolJSON[mcpserver.GraphReviewFactsOutput](t, camRev, "graph_review_facts", mcpserver.GraphReviewFactsInput{EntityIDs: []string{prom}, Decision: "reject"}); !isErr {
			t.Fatal("a cam-only reviewer rejected an entity with a pending ops fact")
		}
		mustCall[mcpserver.GraphReviewFactsOutput](t, allRev, "graph_review_facts", mcpserver.GraphReviewFactsInput{EntityIDs: []string{prom}, Decision: "reject"})
	})

	t.Run("instance proposals need rights on every entity", func(t *testing.T) {
		p := mustCall[mcpserver.OntologyProposeOutput](t, author, "ontology_propose", mcpserver.OntologyProposeInput{Kind: "add_synonym", Workspace: "alpha",
			Payload: map[string]any{"entity": opsID, "aliases": []string{"ops runbook"}}})
		if _, isErr := callToolJSON[mcpserver.OntologyReviewOutput](t, camRev, "ontology_review", mcpserver.OntologyReviewInput{ProposalID: p.Proposal.ID, Decision: "approve"}); !isErr {
			t.Fatal("a cam-only reviewer approved a synonym for an ops entity")
		}
		mustCall[mcpserver.OntologyReviewOutput](t, allRev, "ontology_review", mcpserver.OntologyReviewInput{ProposalID: p.Proposal.ID, Decision: "approve"})

		p = mustCall[mcpserver.OntologyProposeOutput](t, author, "ontology_propose", mcpserver.OntologyProposeInput{Kind: "add_synonym", Workspace: "alpha",
			Payload: map[string]any{"entity": camID, "aliases": []string{"camera skill"}}})
		mustCall[mcpserver.OntologyReviewOutput](t, camRev, "ontology_review", mcpserver.OntologyReviewInput{ProposalID: p.Proposal.ID, Decision: "approve"})
	})
}
