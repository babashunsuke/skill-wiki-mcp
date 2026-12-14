package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
	"github.com/babashunsuke/skill-wiki-mcp/internal/rdf"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/migrations"
)

func openGraphStore(t *testing.T) (*store.Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx, migrations.All()...); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	for _, q := range []string{
		`INSERT INTO workspaces (name, created_at) VALUES ('other', CURRENT_TIMESTAMP)`,
		`INSERT INTO projects (name, workspace, created_at) VALUES ('alpha', 'default', CURRENT_TIMESTAMP), ('beta', 'default', CURRENT_TIMESTAMP), ('gamma', 'other', CURRENT_TIMESTAMP)`,
		`INSERT INTO skills (id, workspace, project, name, slug, category, skill_type, publish_status, active_version, created_at, updated_at) VALUES
		  ('s-build', 'default', 'alpha', 'Build pipeline', 'build', 'devops', 'procedure', 'published', '1.0.0', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		  ('s-env',   'default', 'alpha', 'Prepare env', 'env', 'devops', 'prerequisite', 'published', '1.0.0', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		  ('s-base',  'default', 'beta',  'Secret base', 'base', 'devops', 'knowledge', 'private', '1.0.0', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		  ('s-other', 'other',   'gamma', 'Other skill', 'other', 'devops', 'policy', 'published', '1.0.0', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO skill_relations (skill_id, target_skill_id, relation) VALUES ('s-build', 's-env', 'depends_on'), ('s-env', 's-base', 'depends_on')`,
		`INSERT INTO tool_bindings (id, skill_id, server, tool, operation) VALUES ('tb1', 's-env', 'github', 'create_pr', 'write'), ('tb2', 's-env', '*', '*', '*')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return st, ctx
}

func aclFor(ws string, projects ...string) *store.ACL {
	if len(projects) == 0 {
		projects = []string{"*"}
	}
	return &store.ACL{Scopes: []store.ACLScope{{Workspace: ws, Projects: projects}}}
}

func TestSystemGraphSyncAndVisibility(t *testing.T) {
	st, ctx := openGraphStore(t)
	res, err := st.SyncSystemGraph(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("expected 2 workspaces, got %+v", res)
	}
	full, err := st.LoadGraph(ctx, aclFor("default"), "", store.GraphLoadOptions{IncludeInferred: true})
	if err != nil {
		t.Fatal(err)
	}
	build, env, base := "default:skill/s-build", "default:skill/s-env", "default:skill/s-base"
	if full.Entities[env] == nil || full.Entities[env].Class != "swo:Prerequisite" {
		t.Fatalf("prerequisite skill not mirrored: %+v", full.Entities[env])
	}
	if full.Entities["default:mcp-tool/github/create_pr"] == nil {
		t.Fatal("tool binding not mirrored")
	}
	if full.Entities["other:skill/s-other"] != nil {
		t.Fatal("other workspace leaked into the view")
	}
	// Transitive inference build -> base exists for a full-access caller.
	path := full.FindPath(build, base, store.TraverseOptions{Direction: "out", Predicates: []string{"swo:dependsOn"}, Depth: 1})
	if len(path) != 1 || !path[0].Inferred {
		t.Fatalf("expected one inferred dependsOn edge, got %+v", path)
	}
	if ex := full.Explain(path[0].FactID); ex == nil || len(ex.Premises) != 2 || ex.Rule == "" {
		t.Fatalf("bad explanation: %+v", ex)
	}

	// A caller limited to project alpha sees neither the beta skill nor the inference through it.
	alpha, err := st.LoadGraph(ctx, aclFor("default", "alpha"), "", store.GraphLoadOptions{IncludeInferred: true})
	if err != nil {
		t.Fatal(err)
	}
	if alpha.Entities[base] != nil {
		t.Fatal("project-scoped entity leaked")
	}
	for _, f := range alpha.Facts {
		if f.Subject == base || f.Object == base {
			t.Fatalf("fact about hidden entity leaked: %+v", f)
		}
	}
	if p := alpha.FindPath(build, env, store.TraverseOptions{Direction: "out"}); len(p) != 1 {
		t.Fatalf("visible dependency missing: %+v", p)
	}
	stats, err := st.GraphStatistics(ctx, aclFor("default", "alpha"), "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.ByClass["swo:Skill"] != 1 { // only s-build; s-base is hidden
		t.Fatalf("counts leak hidden entities: %+v", stats.ByClass)
	}
	if _, err := st.GetEntity(ctx, base, aclFor("default", "alpha")); err == nil {
		t.Fatal("GetEntity must hide project-scoped entities")
	}

	// Sync is idempotent and removes entities of deleted records.
	if _, err := st.DB().ExecContext(ctx, `DELETE FROM skills WHERE id = 's-base'`); err != nil {
		t.Fatal(err)
	}
	res, err = st.SyncSystemGraph(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Removed != 1 {
		t.Fatalf("expected the deleted skill to be removed: %+v", res)
	}
}

func TestProposeReviewAndInfer(t *testing.T) {
	st, ctx := openGraphStore(t)
	acl := aclFor("default")
	str := func(s string) *string { return &s }
	res, err := st.ProposeFacts(ctx, "default", []store.FactInput{
		{Subject: store.EntityRef{Label: "DeepStream", Class: "swo:Framework"}, Predicate: "swo:dependsOn", Object: &store.EntityRef{Label: "GStreamer", Class: "swo:Framework", Aliases: []string{"gst"}},
			Provenance: store.Provenance{SourceKind: "wiki", SourceID: "w1", Evidence: "DeepStream is built on GStreamer", SoftwareVersions: []string{"DeepStream 7.1"}}},
		{Subject: store.EntityRef{Label: "gst", Class: "swo:Software"}, Predicate: "swo:runsOn", Object: &store.EntityRef{Label: "Ubuntu 24.04", Class: "swo:Platform"}},
		{Subject: store.EntityRef{Label: "GStreamer"}, Predicate: "swo:governedBy", Object: &store.EntityRef{Label: "Ubuntu 24.04"}}, // range violation
		{Subject: store.EntityRef{Label: "GStreamer"}, Predicate: "swo:dependsOn", Object: &store.EntityRef{Label: "DeepStream"}},    // cycle
		{Subject: store.EntityRef{Label: "GStreamer"}, Predicate: "swo:likes", Object: &store.EntityRef{Label: "DeepStream"}},        // unknown property
		{Subject: store.EntityRef{Label: "DeepStream"}, Predicate: "swo:dependsOn", Object: &store.EntityRef{Label: "GStreamer"}},    // duplicate
		{Subject: store.EntityRef{Label: "GStreamer"}, Predicate: "swo:version", Literal: str("1.24")},
	}, "agent-x", acl)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"created", "created", "rejected", "rejected", "rejected", "duplicate", "created"}
	for i, f := range res.Facts {
		if f.Result != want[i] {
			t.Errorf("fact %d: got %s %v, want %s", i, f.Result, f.Errors, want[i])
		}
	}
	// "gst" resolved to the same entity as "GStreamer" (synonym), not a new one.
	var gst string
	for _, e := range res.Entities {
		if e.Ref == "GStreamer" && e.Created {
			gst = e.EntityID
		}
	}
	for _, e := range res.Entities {
		if e.Ref == "gst" && e.EntityID != gst {
			t.Fatalf("synonym created a duplicate entity: %+v", res.Entities)
		}
	}
	if !strings.Contains(strings.Join(res.Facts[2].Errors, " "), "range") {
		t.Errorf("range violation not explained: %v", res.Facts[2].Errors)
	}
	// Proposed facts are not used for inference and are hidden by default.
	// (System facts mirrored from skills are approved; count agent facts only.)
	g, _ := st.LoadGraph(ctx, acl, "default", store.GraphLoadOptions{})
	for _, f := range g.Facts {
		if !strings.HasPrefix(f.ID, "sys-") {
			t.Fatalf("proposed fact visible as approved: %+v", f)
		}
	}
	ids := []string{res.Facts[0].FactID, res.Facts[1].FactID}
	if _, n, err := st.ReviewFacts(ctx, ids, "approve", "verified", "reviewer-1"); err != nil || n != 2 {
		t.Fatalf("review: %d %v", n, err)
	}
	g, _ = st.LoadGraph(ctx, acl, "default", store.GraphLoadOptions{IncludeInferred: true})
	if g.Entities[gst] == nil || g.Entities[gst].Status != store.GraphApproved {
		t.Fatal("approving a fact must approve its proposed entities")
	}
	f := g.Fact(res.Facts[0].FactID)
	if f == nil || f.Evidence == "" || f.SourceID != "w1" || len(f.SoftwareVersions) != 1 || f.ReviewedBy != "reviewer-1" {
		t.Fatalf("provenance lost: %+v", f)
	}
	// Workspace isolation: another workspace cannot reference these entities.
	_, err = st.ProposeFacts(ctx, "other", []store.FactInput{{Subject: store.EntityRef{ID: gst}, Predicate: "swo:relatedTo", Object: &store.EntityRef{Label: "x", Class: "swo:Technology"}}}, "a", aclFor("*"))
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := st.ProposeFacts(ctx, "other", []store.FactInput{{Subject: store.EntityRef{ID: gst}, Predicate: "swo:relatedTo", Object: &store.EntityRef{Label: "x", Class: "swo:Technology"}}}, "a", aclFor("*"))
	if r2.Facts[0].Result != "rejected" {
		t.Fatal("cross-workspace entity reference must be rejected")
	}
}

func TestOntologyGovernance(t *testing.T) {
	st, ctx := openGraphStore(t)
	payload := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	en := "GPU"
	parents := []string{"swo:Hardware"}
	p, warns, err := st.CreateProposal(ctx, store.OntoProposal{Kind: store.PropAddClass, Payload: payload(store.ClassChange{ID: "swo:GPU", LabelEN: &en, Parents: &parents}), ProposedBy: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	// Near-duplicate of an existing class is flagged.
	hw := "Hardware"
	_, warns, err = st.CreateProposal(ctx, store.OntoProposal{Kind: store.PropAddClass, Payload: payload(store.ClassChange{ID: "swo:HardwareDevice", LabelEN: &hw})})
	if err != nil || len(warns) == 0 {
		t.Fatalf("expected a similar-term warning: %v %v", warns, err)
	}
	// Invalid proposals are refused.
	bad := []string{"swo:GPU"}
	if _, _, err := st.CreateProposal(ctx, store.OntoProposal{Kind: store.PropUpdateClass, Payload: payload(store.ClassChange{ID: "swo:Technology", Parents: &bad})}); err == nil {
		t.Fatal("unknown parent must be refused")
	}
	// Approved but unpublished changes are drafts: not in the schema yet.
	if _, err := st.DecideProposal(ctx, p.ID, true, "rev", ""); err != nil {
		t.Fatal(err)
	}
	schema, _ := st.LoadSchema(ctx)
	if _, ok := schema.Classes["swo:GPU"]; ok {
		t.Fatal("approved proposal applied before publish")
	}
	pub, err := st.PublishOntology(ctx, "pub", "add GPU", 0)
	if err != nil || pub.Version != 1 || len(pub.Applied) != 1 {
		t.Fatalf("publish: %+v %v", pub, err)
	}
	schema, _ = st.LoadSchema(ctx)
	if !schema.IsSubClassOf("swo:GPU", "swo:Technology") {
		t.Fatal("published class not in hierarchy")
	}
	// Deprecate a property with migration of existing facts.
	if _, err := st.ProposeFacts(ctx, "default", []store.FactInput{{Subject: store.EntityRef{Label: "A", Class: "swo:Software"}, Predicate: "swo:uses", Object: &store.EntityRef{Label: "B", Class: "swo:Software"}}}, "a", aclFor("default")); err != nil {
		t.Fatal(err)
	}
	imp, err := st.OntologyImpact(ctx, "swo:uses", aclFor("default"))
	if err != nil || imp.Facts != 1 {
		t.Fatalf("impact: %+v %v", imp, err)
	}
	if imp2, _ := st.OntologyImpact(ctx, "swo:uses", aclFor("other")); imp2.Facts != 0 {
		t.Fatal("impact counts leak other workspaces")
	}
	dp, _, err := st.CreateProposal(ctx, store.OntoProposal{Kind: store.PropDeprecateProperty, Payload: payload(store.PropertyChange{ID: "swo:uses", ReplacedBy: "swo:dependsOn", Migrate: true})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DecideProposal(ctx, dp.ID, true, "rev", ""); err != nil {
		t.Fatal(err)
	}
	pub, err = st.PublishOntology(ctx, "pub", "", 0)
	if err != nil || pub.MigratedFacts != 1 {
		t.Fatalf("migration: %+v %v", pub, err)
	}
	// Rollback restores version 1 (GPU kept, uses approved again).
	pub, err = st.PublishOntology(ctx, "pub", "", 1)
	if err != nil || pub.Version != 3 || pub.RolledBackTo != 1 {
		t.Fatalf("rollback: %+v %v", pub, err)
	}
	schema, _ = st.LoadSchema(ctx)
	if schema.Properties["swo:uses"].Status != ontology.StatusApproved {
		t.Fatal("rollback did not restore the property")
	}
	vs, _ := st.ListOntologyVersions(ctx)
	if len(vs) != 3 {
		t.Fatalf("versions: %+v", vs)
	}
}

func TestMergeAndTurtleRoundTrip(t *testing.T) {
	st, ctx := openGraphStore(t)
	acl := aclFor("*")
	res, err := st.ProposeFacts(ctx, "default", []store.FactInput{
		{Subject: store.EntityRef{Label: "NVIDIA Jetson Orin", Class: "swo:Hardware"}, Predicate: "swo:compatibleWith", Object: &store.EntityRef{Label: "JetPack 6", Class: "swo:Software"}},
		{Subject: store.EntityRef{Label: "Jetson AGX Orin", Class: "swo:Hardware"}, Predicate: "swo:runsOn", Object: &store.EntityRef{Label: "Ubuntu 22.04", Class: "swo:Platform", LabelJA: "ウブントゥ 22.04"}},
	}, "agent", acl)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ReviewFacts(ctx, []string{res.Facts[0].FactID, res.Facts[1].FactID}, "approve", "", "rev"); err != nil {
		t.Fatal(err)
	}
	a, b := res.Entities[0].EntityID, res.Entities[2].EntityID
	m, _ := json.Marshal(store.MergeChange{Target: a, Sources: []string{b}})
	p, _, err := st.CreateProposal(ctx, store.OntoProposal{Kind: store.PropMergeEntities, Payload: m, Workspace: "default"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DecideProposal(ctx, p.ID, true, "rev", ""); err != nil {
		t.Fatal(err)
	}
	e, err := st.GetEntity(ctx, b, acl)
	if err != nil || e.ID != a || len(e.Aliases) == 0 {
		t.Fatalf("merged entity should redirect to target with alias: %+v %v", e, err)
	}
	g, _ := st.LoadGraph(ctx, acl, "default", store.GraphLoadOptions{IncludeInferred: true})
	if len(g.Out(a)) != 2 {
		t.Fatalf("facts not repointed: %+v", g.Out(a))
	}
	schema, _ := st.LoadSchema(ctx)
	ttl := store.ExportTurtle(store.GraphTriples(schema, g, store.GraphExportOptions{IncludeProvenance: true, IncludeInferred: true}), nil)
	if !strings.Contains(ttl, "rdf:Statement") || !strings.Contains(ttl, "ウブントゥ") {
		t.Fatalf("export missing provenance or labels:\n%s", ttl)
	}
	if _, _, err := rdf.ParseTurtle(ttl); err != nil {
		t.Fatalf("export is not valid Turtle: %v\n%s", err, ttl)
	}
	// Import into another workspace: facts become proposals; entities matched by label.
	rep, err := st.ImportGraphTurtle(ctx, "other", ttl, "importer", acl)
	if err != nil {
		t.Fatal(err)
	}
	created := 0
	for _, f := range rep.Proposed.Facts {
		if f.Result == "created" {
			created++
		}
	}
	// Every approved explicit fact (compatibleWith, runsOn, and the system
	// facts mirrored from skills) is imported; the inferred symmetric statement
	// is reified, not plain, and its provenance is not imported as facts.
	explicit := 0
	for _, f := range g.Facts {
		if !f.Inferred && f.Status == store.GraphApproved {
			explicit++
		}
	}
	if created != explicit || explicit < 2 {
		t.Fatalf("import created %d facts: %+v skipped=%v", created, rep.Proposed.Facts, rep.Skipped)
	}
	// Re-import is idempotent (duplicates).
	rep, _ = st.ImportGraphTurtle(ctx, "other", ttl, "importer", acl)
	for _, f := range rep.Proposed.Facts {
		if f.Result != "duplicate" {
			t.Fatalf("re-import should only find duplicates: %+v", f)
		}
	}
	// Schema and SKOS exports parse.
	ds, _ := st.ListDomains(ctx, nil)
	for _, ts := range [][]rdf.Triple{store.SchemaTriples(schema), store.DomainTriples(ds)} {
		out := store.ExportTurtle(ts, nil)
		if _, _, err := rdf.ParseTurtle(out); err != nil {
			t.Fatalf("invalid Turtle: %v\n%s", err, out)
		}
	}
}

func TestSystemGraphRefreshOnRead(t *testing.T) {
	st, ctx := openGraphStore(t)
	db := st.DB()
	dirty := func() map[string]bool {
		t.Helper()
		rows, err := db.QueryContext(ctx, `SELECT workspace FROM graph_sync_dirty`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var w string
			_ = rows.Scan(&w)
			out[w] = true
		}
		return out
	}
	if d := dirty(); !d["default"] || !d["other"] {
		t.Fatalf("source writes should mark both workspaces: %v", d)
	}
	if _, err := st.SyncSystemGraph(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if d := dirty(); len(d) != 0 {
		t.Fatalf("sync should clear the marks: %v", d)
	}
	// A write marks only its own workspace (relation rows find it through the skill).
	if _, err := db.ExecContext(ctx, `INSERT INTO skill_relations (skill_id, target_skill_id, relation) VALUES ('s-base', 's-build', 'related')`); err != nil {
		t.Fatal(err)
	}
	if d := dirty(); !d["default"] || d["other"] {
		t.Fatalf("relation should mark default only: %v", d)
	}
	g, err := st.LoadGraph(ctx, aclFor("default"), "default", store.GraphLoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range g.Out("default:skill/s-base") {
		found = found || (f.Predicate == "swo:relatedTo" && f.Object == "default:skill/s-build")
	}
	if !found {
		t.Fatal("relation written after the last sync is missing at the next read")
	}
	if d := dirty(); len(d) != 0 {
		t.Fatalf("read should clear the mark it refreshed: %v", d)
	}
	// Deletes (including cascaded rows) are reflected too.
	if _, err := db.ExecContext(ctx, `DELETE FROM skills WHERE id = 's-env'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetEntity(ctx, "default:skill/s-env", aclFor("default")); err == nil {
		t.Fatal("deleted skill still in the graph")
	}
	// A wiki article in another workspace refreshes on a cross-workspace read.
	if _, err := db.ExecContext(ctx, `INSERT INTO wiki_articles (id, workspace, slug, title, storage_path, created_at, updated_at) VALUES ('w-o', 'other', 'other-note', 'Other note', 'wiki/x.md', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	g, err = st.LoadGraph(ctx, aclFor("other"), "", store.GraphLoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if g.Entities["other:wiki/other-note"] == nil {
		t.Fatal("wiki article not mirrored at the next read")
	}
}

func TestReviewScopes(t *testing.T) {
	st, ctx := openGraphStore(t)
	res, err := st.ProposeFacts(ctx, "default", []store.FactInput{
		{Subject: store.EntityRef{ID: "default:skill/s-build"}, Predicate: "swo:relatedTo", Object: &store.EntityRef{ID: "default:skill/s-base"}},
	}, "agent", aclFor("default"))
	if err != nil || res.Facts[0].FactID == "" {
		t.Fatalf("propose: %+v %v", res, err)
	}
	scopes, err := st.ReviewScopes(ctx, []string{res.Facts[0].FactID}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []store.ReviewScope{{Workspace: "default"}, {Workspace: "default", Project: "alpha"}, {Workspace: "default", Project: "beta"}}
	if len(scopes) != len(want) {
		t.Fatalf("scopes: %+v", scopes)
	}
	for i := range want {
		if scopes[i] != want[i] {
			t.Fatalf("scopes: %+v, want %+v", scopes, want)
		}
	}
	if _, err := st.ReviewScopes(ctx, []string{"no-such-fact"}, nil, nil); err == nil {
		t.Fatal("unknown fact should be not found")
	}
}

func TestCreateAndUpdateEntity(t *testing.T) {
	st, ctx := openGraphStore(t)
	acl := aclFor("default")
	str := func(s string) *string { return &s }

	// Create without facts; a synonym with a compatible class reuses it.
	c, err := st.CreateEntity(ctx, "default", store.EntityRef{Label: "GStreamer", Class: "swo:Framework", Aliases: []string{"gst"}}, "agent", acl)
	if err != nil || !c.Created || c.Entity.Status != store.GraphProposed {
		t.Fatalf("create: %+v %v", c, err)
	}
	id := c.Entity.ID
	again, err := st.CreateEntity(ctx, "default", store.EntityRef{Label: "gst", Class: "swo:Software"}, "agent", acl)
	if err != nil || again.Created || again.Entity.ID != id || len(again.Warnings) == 0 {
		t.Fatalf("synonym should reuse the entity: %+v %v", again, err)
	}
	if _, err := st.CreateEntity(ctx, "default", store.EntityRef{Label: "X"}, "agent", acl); err == nil {
		t.Fatal("class should be required")
	}

	// Rename: the ID is stable and the old label stays searchable.
	u, err := st.UpdateEntity(ctx, id, store.EntityUpdate{Label: str("GStreamer 1.x"), LabelJA: str("ジーストリーマー"), Description: str("Multimedia framework")}, "editor", acl)
	if err != nil || u.Entity.ID != id || u.Entity.Label != "GStreamer 1.x" {
		t.Fatalf("rename: %+v %v", u, err)
	}
	if !slices.Contains(u.Entity.Aliases, "GStreamer") || !slices.Contains(u.Changed, "label") || !slices.Contains(u.Changed, "description") {
		t.Fatalf("old label not kept or changes not reported: %+v", u)
	}
	if r, _ := st.CreateEntity(ctx, "default", store.EntityRef{Label: "GStreamer", Class: "swo:Framework"}, "agent", acl); r == nil || r.Entity.ID != id {
		t.Fatalf("old label no longer resolves: %+v", r)
	}

	// Aliases: remove one; nothing-to-change is reported.
	u, err = st.UpdateEntity(ctx, id, store.EntityUpdate{RemoveAliases: []string{"GST"}}, "editor", acl)
	if err != nil || slices.Contains(u.Entity.Aliases, "gst") {
		t.Fatalf("alias not removed: %+v %v", u, err)
	}
	if u, _ = st.UpdateEntity(ctx, id, store.EntityUpdate{Label: str("GStreamer 1.x")}, "editor", acl); len(u.Changed) != 0 {
		t.Fatalf("unchanged label reported as a change: %+v", u)
	}

	// Class change: refused when an existing fact would break its range.
	res, err := st.ProposeFacts(ctx, "default", []store.FactInput{{Subject: store.EntityRef{ID: "default:skill/s-build"}, Predicate: "swo:uses", Object: &store.EntityRef{ID: id}}}, "agent", acl)
	if err != nil || res.Facts[0].Result != "created" {
		t.Fatalf("propose: %+v %v", res, err)
	}
	_, err = st.UpdateEntity(ctx, id, store.EntityUpdate{Class: str("swo:Failure")}, "editor", acl)
	var ec *store.ErrEntityChange
	if !errors.As(err, &ec) || !strings.Contains(err.Error(), res.Facts[0].FactID) {
		t.Fatalf("breaking class change should be refused with the fact: %v", err)
	}
	if u, err = st.UpdateEntity(ctx, id, store.EntityUpdate{Class: str("swo:Software")}, "editor", acl); err != nil || u.Entity.Class != "swo:Software" {
		t.Fatalf("compatible class change: %+v %v", u, err)
	}
	if _, err = st.UpdateEntity(ctx, id, store.EntityUpdate{Class: str("swo:Nope")}, "editor", acl); !errors.As(err, &ec) {
		t.Fatalf("unknown class should be refused: %v", err)
	}

	// Optimistic lock.
	old := u.Entity.UpdatedAt.Add(-time.Second)
	if _, err = st.UpdateEntity(ctx, id, store.EntityUpdate{Description: str("x"), IfUpdatedAt: &old}, "editor", acl); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale edit should conflict: %v", err)
	}

	// System entities: aliases only.
	sys := "default:skill/s-build"
	if _, err = st.UpdateEntity(ctx, sys, store.EntityUpdate{Label: str("Renamed")}, "editor", acl); !errors.As(err, &ec) {
		t.Fatalf("system entity label edit should be refused: %v", err)
	}
	if u, err = st.UpdateEntity(ctx, sys, store.EntityUpdate{AddAliases: []string{"CI build"}}, "editor", acl); err != nil || !slices.Contains(u.Entity.Aliases, "CI build") {
		t.Fatalf("system entity alias: %+v %v", u, err)
	}
	// Sync keeps the alias.
	if _, err := st.SyncSystemGraph(ctx, "default"); err != nil {
		t.Fatal(err)
	}
	if e, _ := st.GetEntity(ctx, sys, acl); e == nil || !slices.Contains(e.Aliases, "CI build") {
		t.Fatalf("sync dropped the alias: %+v", e)
	}

	// Invisible entities are not found.
	if _, err = st.UpdateEntity(ctx, "default:skill/s-base", store.EntityUpdate{AddAliases: []string{"x"}}, "editor", aclFor("default", "alpha")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("hidden entity should be not found: %v", err)
	}
}

func TestEntityEditReviewFixes(t *testing.T) {
	st, ctx := openGraphStore(t)
	acl := aclFor("default")
	str := func(s string) *string { return &s }
	db := st.DB()

	// Pre-existing range violations do not block a class change.
	c, err := st.CreateEntity(ctx, "default", store.EntityRef{Label: "Bad link", Class: "swo:Software"}, "agent", acl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.ProposeFacts(ctx, "default", []store.FactInput{{Subject: store.EntityRef{ID: "default:skill/s-build"}, Predicate: "swo:uses", Object: &store.EntityRef{ID: c.Entity.ID}}}, "agent", acl)
	if err != nil || res.Facts[0].Result != "created" {
		t.Fatalf("propose: %+v %v", res, err)
	}
	// Simulate an entity that already violates the range (e.g. the ontology changed later).
	if _, err := db.ExecContext(ctx, `UPDATE graph_entities SET class_id = 'swo:Failure' WHERE id = ?`, c.Entity.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateEntity(ctx, c.Entity.ID, store.EntityUpdate{Class: str("swo:Solution")}, "editor", acl); err != nil {
		t.Fatalf("a change that keeps an existing violation should not be blocked by it: %v", err)
	}
	if u, err := st.UpdateEntity(ctx, c.Entity.ID, store.EntityUpdate{Class: str("swo:Software")}, "editor", acl); err != nil || u.Entity.Class != "swo:Software" {
		t.Fatalf("a change that fixes the violation: %+v %v", u, err)
	}
	var ec *store.ErrEntityChange
	if _, err := st.UpdateEntity(ctx, c.Entity.ID, store.EntityUpdate{Class: str("swo:Failure")}, "editor", acl); !errors.As(err, &ec) {
		t.Fatalf("a newly introduced violation must still be refused: %v", err)
	}

	// CRLF descriptions compare equal to the stored LF text.
	if _, err := st.UpdateEntity(ctx, c.Entity.ID, store.EntityUpdate{Description: str("a\nb")}, "editor", acl); err != nil {
		t.Fatal(err)
	}
	if u, _ := st.UpdateEntity(ctx, c.Entity.ID, store.EntityUpdate{Description: str("a\r\nb\r\n")}, "editor", acl); u == nil || len(u.Changed) != 0 {
		t.Fatalf("CRLF description recorded as a change: %+v", u)
	}

	// Sync advances updated_at only when a mirrored value changes, never backwards.
	sys := "default:skill/s-build"
	if _, err := st.SyncSystemGraph(ctx, "default"); err != nil {
		t.Fatal(err)
	}
	u, err := st.UpdateEntity(ctx, sys, store.EntityUpdate{AddAliases: []string{"CI"}}, "editor", acl)
	if err != nil {
		t.Fatal(err)
	}
	stamp := u.Entity.UpdatedAt
	if _, err := st.SyncSystemGraph(ctx, "default"); err != nil {
		t.Fatal(err)
	}
	if e, _ := st.GetEntity(ctx, sys, acl); !e.UpdatedAt.Equal(stamp) {
		t.Fatalf("sync without changes moved updated_at: %v -> %v", stamp, e.UpdatedAt)
	}
	if _, err := st.UpdateEntity(ctx, sys, store.EntityUpdate{RemoveAliases: []string{"CI"}, IfUpdatedAt: &stamp}, "editor", acl); err != nil {
		t.Fatalf("an up-to-date edit after a no-op sync should pass: %v", err)
	}
	e, _ := st.GetEntity(ctx, sys, acl)
	stamp = e.UpdatedAt
	time.Sleep(10 * time.Millisecond)
	if _, err := db.ExecContext(ctx, `UPDATE skills SET name = 'Build pipeline v2' WHERE id = 's-build'`); err != nil {
		t.Fatal(err)
	}
	if e, _ = st.GetEntity(ctx, sys, acl); e.Label != "Build pipeline v2" || !e.UpdatedAt.After(stamp) {
		t.Fatalf("a mirrored change should advance updated_at: %+v", e)
	}
	if _, err := st.UpdateEntity(ctx, sys, store.EntityUpdate{AddAliases: []string{"x"}, IfUpdatedAt: &stamp}, "editor", acl); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("an edit based on the pre-change entity must conflict: %v", err)
	}
}
