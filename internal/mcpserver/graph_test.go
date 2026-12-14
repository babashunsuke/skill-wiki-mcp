package mcpserver_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

func graphTokens() []config.TokenConfig {
	return []config.TokenConfig{
		{ID: "root", Name: "root", TokenHash: hashToken("tok-root"), Role: "admin", Workspaces: []string{"*"}, TrustedEnvironment: true},
		{ID: "g-rev", Name: "global-reviewer", TokenHash: hashToken("tok-g-rev"), Role: "reviewer", Workspaces: []string{"*"}},
		{ID: "g-pub", Name: "global-publisher", TokenHash: hashToken("tok-g-pub"), Role: "publisher", Workspaces: []string{"*"}},
		{ID: "a-author", Name: "alpha-author", TokenHash: hashToken("tok-a-author"), Role: "editor", Workspaces: []string{"alpha"}},
		{ID: "a-rev", Name: "alpha-reviewer", TokenHash: hashToken("tok-a-rev"), Role: "reviewer", Workspaces: []string{"alpha"}},
		{ID: "b-reader", Name: "beta-reader", TokenHash: hashToken("tok-b-reader"), Role: "reader", Workspaces: []string{"beta"}},
		{ID: "a-reader", Name: "alpha-reader", TokenHash: hashToken("tok-a-reader"), Role: "reader", Workspaces: []string{"alpha"}},
	}
}

func TestOntologyAndKnowledgeGraph(t *testing.T) {
	httpSrv, cleanup := startTestServerWithTokens(t, t.TempDir(), graphTokens())
	defer cleanup()
	root := connectMCPClient(t, httpSrv.URL, "tok-root")
	gRev := connectMCPClient(t, httpSrv.URL, "tok-g-rev")
	gPub := connectMCPClient(t, httpSrv.URL, "tok-g-pub")
	author := connectMCPClient(t, httpSrv.URL, "tok-a-author")
	aRev := connectMCPClient(t, httpSrv.URL, "tok-a-rev")
	bReader := connectMCPClient(t, httpSrv.URL, "tok-b-reader")
	aReader := connectMCPClient(t, httpSrv.URL, "tok-a-reader")

	mustCall[mcpserver.WorkspaceWriteOutput](t, root, "workspace_create", mcpserver.WorkspaceWriteInput{Name: "alpha", Projects: []string{"cam"}})
	mustCall[mcpserver.WorkspaceWriteOutput](t, root, "workspace_create", mcpserver.WorkspaceWriteInput{Name: "beta", Projects: []string{"secret"}})

	reg := func(project, name, desc, typ string) string {
		t.Helper()
		out := mustCall[mcpserver.SkillRegisterOutput](t, root, "skill_register", mcpserver.SkillRegisterInput{Project: project, Type: typ,
			Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD(name, desc, "# "+name)}}})
		return out.SkillID
	}
	pipeline := reg("cam", "deepstream-pipeline", "Build a DeepStream video analytics pipeline.", "procedure")
	setup := reg("cam", "gstreamer-setup", "Install and configure GStreamer plugins.", "procedure")
	devPolicy := reg("cam", "device-access-policy", "Rules for touching camera devices.", "policy")
	secret := reg("secret", "beta-secret", "Beta-only DeepStream tuning notes.", "knowledge")
	mustCall[mcpserver.SkillClassifyOutput](t, root, "skill_classify", mcpserver.SkillClassifyInput{SkillID: pipeline, DependsOn: []string{setup}})
	mustCall[mcpserver.SkillClassifyOutput](t, root, "skill_classify", mcpserver.SkillClassifyInput{SkillID: devPolicy,
		ToolBindings: []store.ToolBinding{{Server: "edge-diagnostic", Tool: "restart_service", Operation: "write"}}})

	sync := mustCall[mcpserver.GraphSyncOutput](t, root, "graph_sync", mcpserver.GraphSyncInput{})
	if len(sync.Results) < 2 {
		t.Fatalf("sync should cover every workspace: %+v", sync)
	}

	t.Run("schema and SKOS", func(t *testing.T) {
		sch := mustCall[mcpserver.OntologyGetSchemaOutput](t, aReader, "ontology_get_schema", mcpserver.OntologyGetSchemaInput{})
		if len(sch.Classes) < 18 || len(sch.Properties) < 13 {
			t.Fatalf("seed ontology incomplete: %d classes, %d properties", len(sch.Classes), len(sch.Properties))
		}
		ttl := mustCall[mcpserver.OntologyGetSchemaOutput](t, aReader, "ontology_get_schema", mcpserver.OntologyGetSchemaInput{Format: "turtle", IncludeDomains: true})
		for _, want := range []string{"owl:TransitiveProperty", "rdfs:subClassOf", "skos:ConceptScheme", "skos:Concept"} {
			if !strings.Contains(ttl.Turtle, want) {
				t.Fatalf("turtle missing %s", want)
			}
		}
		cls := mustCall[mcpserver.OntologyListClassesOutput](t, aReader, "ontology_list_classes", mcpserver.OntologyListClassesInput{Parent: "swo:Technology"})
		ids := []string{}
		for _, c := range cls.Classes {
			ids = append(ids, c.ID)
		}
		if !strings.Contains(strings.Join(ids, ","), "swo:Framework") || strings.Contains(strings.Join(ids, ","), "swo:Skill") {
			t.Fatalf("class hierarchy filter wrong: %v", ids)
		}
		props := mustCall[mcpserver.OntologyListPropertiesOutput](t, aReader, "ontology_list_properties", mcpserver.OntologyListPropertiesInput{Query: "依存"})
		if len(props.Properties) != 1 || props.Properties[0].ID != "swo:dependsOn" {
			t.Fatalf("Japanese label search failed: %+v", props.Properties)
		}
	})

	var gst, ds string
	t.Run("propose, validate, review facts", func(t *testing.T) {
		out := mustCall[mcpserver.GraphProposeFactsOutput](t, author, "graph_propose_facts", mcpserver.GraphProposeFactsInput{Workspace: "alpha", Facts: []store.FactInput{
			{Subject: store.EntityRef{ID: "alpha:skill/" + pipeline}, Predicate: "swo:uses", Object: &store.EntityRef{Label: "DeepStream", Class: "swo:Framework"},
				Provenance: store.Provenance{SourceKind: "skill", SourceID: pipeline, SourceVersion: "1.0.0", Evidence: "SKILL.md: DeepStream pipeline"}},
			{Subject: store.EntityRef{Label: "DeepStream"}, Predicate: "swo:dependsOn", Object: &store.EntityRef{Label: "GStreamer", Class: "swo:Framework", LabelJA: "ジーストリーマー", Aliases: []string{"gst"}}},
			{Subject: store.EntityRef{Label: "gst"}, Predicate: "swo:conflictsWith", Object: &store.EntityRef{Label: "Ubuntu 20.04", Class: "swo:Platform"},
				Provenance: store.Provenance{SoftwareVersions: []string{"GStreamer 1.24"}, Conditions: map[string]string{"plugin": "nvv4l2"}}},
			{Subject: store.EntityRef{ID: "alpha:skill/" + setup}, Predicate: "swo:about", Object: &store.EntityRef{Label: "GStreamer"}},
			{Subject: store.EntityRef{Label: "GStreamer"}, Predicate: "swo:governedBy", Object: &store.EntityRef{Label: "DeepStream"}}, // range violation
		}})
		got := []string{}
		for _, f := range out.Result.Facts {
			got = append(got, f.Result)
		}
		if strings.Join(got, ",") != "created,created,created,created,rejected" {
			t.Fatalf("unexpected results %v: %+v", got, out.Result.Facts)
		}
		for _, e := range out.Result.Entities {
			switch e.Ref {
			case "GStreamer":
				if e.Created {
					gst = e.EntityID
				}
			case "DeepStream":
				if e.Created {
					ds = e.EntityID
				}
			}
		}
		if gst == "" || ds == "" {
			t.Fatalf("entities not created: %+v", out.Result.Entities)
		}
		// Unreviewed facts are hidden from default reads.
		ent := mustCall[mcpserver.GraphEntityOutput](t, aReader, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: ds})
		if len(ent.Outgoing) != 0 {
			t.Fatalf("proposed facts must not be shown as approved: %+v", ent.Outgoing)
		}
		val := mustCall[mcpserver.OntologyValidateOutput](t, aReader, "ontology_validate", mcpserver.OntologyValidateInput{Workspace: "alpha"})
		if len(val.SchemaIssues) != 0 {
			t.Fatalf("seed schema has issues: %+v", val.SchemaIssues)
		}
		// Self-approval is refused; the workspace reviewer approves.
		var ids []string
		for _, f := range out.Result.Facts {
			if f.FactID != "" {
				ids = append(ids, f.FactID)
			}
		}
		if _, isErr := callToolJSON[mcpserver.GraphReviewFactsOutput](t, author, "graph_review_facts", mcpserver.GraphReviewFactsInput{FactIDs: ids, Decision: "approve"}); !isErr {
			t.Fatal("an editor must not review facts")
		}
		mustCall[mcpserver.GraphReviewFactsOutput](t, aRev, "graph_review_facts", mcpserver.GraphReviewFactsInput{FactIDs: ids, Decision: "approve", Verification: "verified"})
	})

	t.Run("traversal, path, inference explanation", func(t *testing.T) {
		search := mustCall[mcpserver.GraphSearchOutput](t, aReader, "graph_search", mcpserver.GraphSearchInput{Query: "ジーストリーマー"})
		if len(search.Entities) == 0 || search.Entities[0].ID != gst {
			t.Fatalf("Japanese synonym search failed: %+v", search.Entities)
		}
		cross := mustCall[mcpserver.GraphSearchOutput](t, aReader, "graph_search", mcpserver.GraphSearchInput{Query: "gstreamer", Classes: []string{"swo:Technology"}})
		if len(cross.Entities) != 1 {
			t.Fatalf("class filter (with subclasses) failed: %+v", cross.Entities)
		}
		nb := mustCall[mcpserver.GraphNeighborsOutput](t, aReader, "graph_get_neighbors", mcpserver.GraphNeighborsInput{EntityID: "alpha:skill/" + pipeline, Depth: 3, Direction: "out"})
		if _, ok := nb.Entities[gst]; !ok {
			t.Fatalf("GStreamer should be reachable from the pipeline skill: %+v", nb.Edges)
		}
		path := mustCall[mcpserver.GraphFindPathOutput](t, aReader, "graph_find_path", mcpserver.GraphFindPathInput{From: "alpha:skill/" + pipeline, To: gst})
		if !path.Found || len(path.Path) == 0 {
			t.Fatal("path not found")
		}
		// conflictsWith is symmetric: the reverse is inferred and explainable.
		q := mustCall[mcpserver.GraphQueryOutput](t, aReader, "graph_query", mcpserver.GraphQueryInput{Workspace: "alpha", IncludeInferred: true,
			Patterns: []store.Pattern{{S: "?os", P: "swo:conflictsWith", O: gst}}})
		if len(q.Rows) != 1 {
			t.Fatalf("symmetric inference missing: %+v", q.Rows)
		}
		ent := mustCall[mcpserver.GraphEntityOutput](t, aReader, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: q.Rows[0]["?os"]})
		var inferredID string
		for _, f := range ent.Outgoing {
			if f.Inferred {
				inferredID = f.ID
			}
		}
		ex := mustCall[mcpserver.GraphExplainOutput](t, aReader, "graph_explain", mcpserver.GraphExplainInput{FactID: inferredID})
		if len(ex.Steps) != 2 || ex.Steps[0].Rule == "" || ex.Steps[1].Fact == nil || ex.Steps[1].Fact.Conditions == "" {
			t.Fatalf("explanation should show the rule and the conditioned premise: %+v", ex)
		}
		// dependsOn is transitive: pipeline -> setup (system) and DeepStream -> GStreamer (agent).
		q = mustCall[mcpserver.GraphQueryOutput](t, aReader, "graph_query", mcpserver.GraphQueryInput{Workspace: "alpha",
			Patterns: []store.Pattern{{S: "alpha:skill/" + pipeline, P: "swo:dependsOn", O: "?x"}}})
		if len(q.Rows) != 1 || q.Rows[0]["?x"] != "alpha:skill/"+setup {
			t.Fatalf("system dependency not in graph: %+v", q.Rows)
		}
	})

	t.Run("semantic context resolution", func(t *testing.T) {
		res := mustCall[mcpserver.ContextResolveOutput](t, aReader, "context_resolve", mcpserver.ContextResolveInput{
			Workspace: "alpha", Task: "DeepStream のパイプラインを組みたい", Environment: []string{"Ubuntu 20.04"}})
		if res.Graph == nil || len(res.Graph.Matched) == 0 {
			t.Fatalf("graph context missing: %+v", res.Graph)
		}
		joined := strings.Join(res.Warnings, "\n")
		if !strings.Contains(joined, "conflicts with Ubuntu 20.04") {
			t.Fatalf("environment conflict not reported: %v / %+v", res.Warnings, res.Graph.Compatibility)
		}
		found := false
		for _, s := range res.Skills {
			if s.SkillID == pipeline || s.SkillID == setup {
				found = true
			}
		}
		if !found {
			t.Fatalf("graph should surface related skills: %+v", res.Skills)
		}
		for _, r := range res.Graph.Related {
			if len(r.Path) == 0 || r.Reason == "" {
				t.Fatalf("related item without path or reason: %+v", r)
			}
		}
		// Policies are never added from the graph.
		for _, s := range res.Skills {
			if s.SkillID == devPolicy {
				t.Fatal("graph must not add policies as reference skills")
			}
		}
		ss := mustCall[mcpserver.SkillSearchOutput](t, aReader, "skill_search", mcpserver.SkillSearchInput{Query: "GStreamer", ExpandGraph: true})
		if len(ss.GraphRelated) == 0 {
			t.Fatal("skill_search expand_graph returned nothing")
		}
	})

	t.Run("workspace isolation", func(t *testing.T) {
		out := mustCall[mcpserver.GraphSearchOutput](t, bReader, "graph_search", mcpserver.GraphSearchInput{Query: "DeepStream"})
		for _, e := range out.Entities {
			if !strings.HasPrefix(e.ID, "beta:") {
				t.Fatalf("beta reader saw %s", e.ID)
			}
		}
		if _, isErr := callToolJSON[mcpserver.GraphEntityOutput](t, bReader, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: gst}); !isErr {
			t.Fatal("beta reader must not read alpha entities")
		}
		if _, isErr := callToolJSON[mcpserver.GraphExportOutput](t, bReader, "graph_export", mcpserver.GraphExportInput{Workspace: "alpha"}); !isErr {
			t.Fatal("beta reader must not export alpha")
		}
		if _, isErr := callToolJSON[mcpserver.GraphQueryOutput](t, bReader, "graph_query", mcpserver.GraphQueryInput{Workspace: "alpha", Patterns: []store.Pattern{{S: "?s", P: "?p", O: "?o"}}}); !isErr {
			t.Fatal("beta reader must not query alpha")
		}
		q := mustCall[mcpserver.GraphQueryOutput](t, bReader, "graph_query", mcpserver.GraphQueryInput{Patterns: []store.Pattern{{S: "?s", P: "?p", O: "?o"}}, IncludeInferred: true})
		for _, r := range q.Rows {
			if !strings.HasPrefix(r["?s"], "beta:") {
				t.Fatalf("query leaked %v", r)
			}
		}
		if _, isErr := callToolJSON[mcpserver.GraphProposeFactsOutput](t, author, "graph_propose_facts", mcpserver.GraphProposeFactsInput{Workspace: "beta",
			Facts: []store.FactInput{{Subject: store.EntityRef{ID: "beta:skill/" + secret}, Predicate: "swo:relatedTo", Object: &store.EntityRef{ID: gst}}}}); !isErr {
			t.Fatal("alpha author must not write to beta")
		}
		res := mustCall[mcpserver.GraphProposeFactsOutput](t, root, "graph_propose_facts", mcpserver.GraphProposeFactsInput{Workspace: "beta",
			Facts: []store.FactInput{{Subject: store.EntityRef{ID: "beta:skill/" + secret}, Predicate: "swo:relatedTo", Object: &store.EntityRef{ID: gst}}}})
		if res.Result.Facts[0].Result != "rejected" {
			t.Fatal("facts must not link entities across workspaces")
		}
	})

	t.Run("ontology governance", func(t *testing.T) {
		payload := mustJSON(t, `{"id":"swo:Camera","label_en":"Camera","label_ja":"カメラ","parents":["swo:Hardware"]}`)
		if _, isErr := callToolJSON[mcpserver.OntologyProposeOutput](t, author, "ontology_propose", mcpserver.OntologyProposeInput{Kind: "add_class", Payload: payload}); !isErr {
			t.Fatal("schema proposals need a rationale")
		}
		prop := mustCall[mcpserver.OntologyProposeOutput](t, author, "ontology_propose", mcpserver.OntologyProposeInput{Kind: "add_class", Payload: payload, Rationale: "cameras are central to this domain"})
		// A workspace-scoped reviewer cannot change the shared schema.
		if _, isErr := callToolJSON[mcpserver.OntologyReviewOutput](t, aRev, "ontology_review", mcpserver.OntologyReviewInput{ProposalID: prop.Proposal.ID, Decision: "approve"}); !isErr {
			t.Fatal("schema review needs a global reviewer")
		}
		mustCall[mcpserver.OntologyReviewOutput](t, gRev, "ontology_review", mcpserver.OntologyReviewInput{ProposalID: prop.Proposal.ID, Decision: "approve"})
		dry := mustCall[mcpserver.OntologyPublishOutput](t, gPub, "ontology_publish", mcpserver.OntologyPublishInput{DryRun: true})
		if len(dry.Pending) != 1 {
			t.Fatalf("dry run should list the approved proposal: %+v", dry)
		}
		pub := mustCall[mcpserver.OntologyPublishOutput](t, gPub, "ontology_publish", mcpserver.OntologyPublishInput{Note: "cameras"})
		if pub.Result.Version != 1 {
			t.Fatalf("publish: %+v", pub.Result)
		}
		cls := mustCall[mcpserver.OntologyListClassesOutput](t, aReader, "ontology_list_classes", mcpserver.OntologyListClassesInput{Query: "カメラ"})
		if len(cls.Classes) != 1 || !strings.Contains(strings.Join(cls.Classes[0].Ancestors, ","), "swo:Technology") {
			t.Fatalf("published class not visible: %+v", cls.Classes)
		}
		// Synonym proposal (instance level) is reviewed in the workspace and applied on approval.
		syn := mustCall[mcpserver.OntologyProposeOutput](t, author, "ontology_propose", mcpserver.OntologyProposeInput{Kind: "add_synonym", Workspace: "alpha",
			Payload: map[string]any{"entity": ds, "aliases": []string{"NVIDIA DeepStream SDK"}}})
		mustCall[mcpserver.OntologyReviewOutput](t, aRev, "ontology_review", mcpserver.OntologyReviewInput{ProposalID: syn.Proposal.ID, Decision: "approve"})
		s := mustCall[mcpserver.GraphSearchOutput](t, aReader, "graph_search", mcpserver.GraphSearchInput{Query: "NVIDIA DeepStream SDK"})
		if len(s.Entities) == 0 || s.Entities[0].ID != ds {
			t.Fatalf("approved synonym not searchable: %+v", s.Entities)
		}
		// Beta cannot see alpha's instance proposals.
		lp := mustCall[mcpserver.OntologyListProposalsOutput](t, bReader, "ontology_list_proposals", mcpserver.OntologyListProposalsInput{Status: "all"})
		for _, p := range lp.Proposals {
			if p.Workspace == "alpha" {
				t.Fatal("instance proposals leaked across workspaces")
			}
		}
	})

	t.Run("turtle export and import", func(t *testing.T) {
		exp := mustCall[mcpserver.GraphExportOutput](t, aReader, "graph_export", mcpserver.GraphExportInput{Workspace: "alpha", IncludeProvenance: true, IncludeInferred: true})
		if !strings.Contains(exp.Turtle, "swo:conflictsWith") || !strings.Contains(exp.Turtle, "prov:wasDerivedFrom") || !strings.Contains(exp.Turtle, "swo:inferredByRule") {
			t.Fatalf("export incomplete:\n%s", exp.Turtle)
		}
		ttl := `@prefix swo: <urn:skill-wiki:onto:> .
@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
@prefix ex: <http://example.org/> .
ex:jetson a swo:Hardware ; rdfs:label "Jetson Orin" ; swo:compatibleWith ex:jp6 ; ex:unknownProp "x" .
ex:jp6 a swo:Software ; rdfs:label "JetPack 6" .`
		rep := mustCall[store.ImportReport](t, author, "graph_import", mcpserver.GraphImportInput{Workspace: "alpha", Turtle: ttl})
		if rep.Proposed == nil || len(rep.Proposed.Facts) != 1 || rep.Proposed.Facts[0].Result != "created" || len(rep.Skipped) != 1 {
			t.Fatalf("import report: %+v", rep)
		}
	})

	t.Run("web UI pages", func(t *testing.T) {
		get := func(token, path string) (int, string) {
			req, _ := http.NewRequest(http.MethodGet, httpSrv.URL+path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(b)
		}
		for path, want := range map[string]string{
			"/ui/ontology":               "swo:Framework",
			"/ui/ontology.ttl":           "skos:ConceptScheme",
			"/ui/graph?q=GStreamer":      "GStreamer",
			"/ui/graph/entity?id=" + gst: "<svg",
			"/ui/graph/review":           "Possible duplicates",
			"/ui/skills/" + pipeline:     "Knowledge graph",
		} {
			code, body := get("tok-a-reader", path)
			if code != http.StatusOK || !strings.Contains(body, want) {
				t.Errorf("GET %s: status %d, missing %q", path, code, want)
			}
		}
		if code, _ := get("tok-b-reader", "/ui/graph/entity?id="+gst); code != http.StatusNotFound {
			t.Errorf("beta reader got %d for an alpha entity page", code)
		}
		if _, body := get("tok-b-reader", "/ui/graph?q=GStreamer"); strings.Contains(body, gst) {
			t.Error("graph search page leaked another workspace")
		}
		if _, body := get("tok-b-reader", "/ui/ontology"); strings.Contains(body, "NVIDIA DeepStream SDK") {
			t.Error("ontology page leaked an instance proposal")
		}
	})

	t.Run("hidden tools by role", func(t *testing.T) {
		if _, isErr := callToolJSON[mcpserver.OntologyPublishOutput](t, aRev, "ontology_publish", mcpserver.OntologyPublishInput{DryRun: true}); !isErr {
			t.Fatal("reviewers must not publish")
		}
		if _, isErr := callToolJSON[mcpserver.GraphProposeFactsOutput](t, aReader, "graph_propose_facts", mcpserver.GraphProposeFactsInput{}); !isErr {
			t.Fatal("readers must not propose facts")
		}
	})
}

func mustJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}
