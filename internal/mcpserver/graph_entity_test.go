package mcpserver_test

import (
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

func TestGraphEntityEditing(t *testing.T) {
	tokens := []config.TokenConfig{
		{ID: "root", Name: "root", TokenHash: hashToken("tok-root"), Role: "admin", Workspaces: []string{"*"}, TrustedEnvironment: true},
		{ID: "author", Name: "author", TokenHash: hashToken("tok-author"), Role: "contributor", Workspaces: []string{"alpha"}, Projects: []string{"*"}},
		{ID: "editor", Name: "editor", TokenHash: hashToken("tok-editor"), Role: "editor", Workspaces: []string{"alpha"}, Projects: []string{"*"}},
		{ID: "cam-ed", Name: "cam-editor", TokenHash: hashToken("tok-cam-ed"), Role: "reader", Workspaces: []string{"alpha"}, Projects: []string{"*"},
			Grants: []config.GrantConfig{{Workspace: "alpha", Role: "editor", Projects: []string{"cam"}}}},
	}
	httpSrv, cleanup := startTestServerWithTokens(t, t.TempDir(), tokens)
	defer cleanup()
	root := connectMCPClient(t, httpSrv.URL, "tok-root")
	author := connectMCPClient(t, httpSrv.URL, "tok-author")
	editor := connectMCPClient(t, httpSrv.URL, "tok-editor")
	camEd := connectMCPClient(t, httpSrv.URL, "tok-cam-ed")
	str := func(s string) *string { return &s }

	mustCall[mcpserver.WorkspaceWriteOutput](t, root, "workspace_create", mcpserver.WorkspaceWriteInput{Name: "alpha", Projects: []string{"cam", "ops"}})
	opsSkill := mustCall[mcpserver.SkillRegisterOutput](t, root, "skill_register", mcpserver.SkillRegisterInput{Project: "ops", Type: "procedure",
		Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("ops-runbook", "Ops runbook.", "# ops")}}}).SkillID

	// Contributor creates an entity without facts; a reviewer-free duplicate is avoided.
	c := mustCall[mcpserver.GraphCreateEntityOutput](t, author, "graph_create_entity", mcpserver.GraphCreateEntityInput{Workspace: "alpha", Label: "Jetson Orin", Class: "swo:Hardware", Aliases: []string{"Orin"}})
	if !c.Created || c.Entity.Status != store.GraphProposed {
		t.Fatalf("create: %+v", c)
	}
	dup := mustCall[mcpserver.GraphCreateEntityOutput](t, author, "graph_create_entity", mcpserver.GraphCreateEntityInput{Workspace: "alpha", Label: "orin", Class: "swo:Hardware"})
	if dup.Created || dup.Entity.ID != c.Entity.ID {
		t.Fatalf("duplicate created: %+v", dup)
	}
	camHW := mustCall[mcpserver.GraphCreateEntityOutput](t, author, "graph_create_entity", mcpserver.GraphCreateEntityInput{Workspace: "alpha", Project: "ops", Label: "Ops rack", Class: "swo:Hardware"})

	// Contributors cannot edit (the tool is not offered to them).
	if _, isErr := callToolJSON[store.UpdateEntityResult](t, author, "graph_update_entity", mcpserver.GraphUpdateEntityInput{EntityID: c.Entity.ID, EntityUpdate: store.EntityUpdate{Label: str("x")}}); !isErr {
		t.Fatal("contributor edited an entity")
	}
	u := mustCall[store.UpdateEntityResult](t, editor, "graph_update_entity", mcpserver.GraphUpdateEntityInput{EntityID: c.Entity.ID,
		EntityUpdate: store.EntityUpdate{Label: str("NVIDIA Jetson AGX Orin"), LabelJA: str("ジェットソン"), IfUpdatedAt: &c.Entity.UpdatedAt}})
	if u.Entity.ID != c.Entity.ID || !slices.Contains(u.Entity.Aliases, "Jetson Orin") {
		t.Fatalf("rename: %+v", u)
	}
	// Stale edit conflicts.
	if _, isErr := callToolJSON[store.UpdateEntityResult](t, editor, "graph_update_entity", mcpserver.GraphUpdateEntityInput{EntityID: c.Entity.ID,
		EntityUpdate: store.EntityUpdate{Description: str("x"), IfUpdatedAt: &c.Entity.UpdatedAt}}); !isErr {
		t.Fatal("stale edit accepted")
	}
	// A cam-only editor cannot edit an ops entity, and system entities refuse label changes.
	if _, isErr := callToolJSON[store.UpdateEntityResult](t, camEd, "graph_update_entity", mcpserver.GraphUpdateEntityInput{EntityID: camHW.Entity.ID, EntityUpdate: store.EntityUpdate{Label: str("x")}}); !isErr {
		t.Fatal("cam-only editor edited an ops entity")
	}
	msg := toolErrorText(t, editor, "graph_update_entity", mcpserver.GraphUpdateEntityInput{EntityID: "alpha:skill/" + opsSkill, EntityUpdate: store.EntityUpdate{Label: str("Renamed")}})
	if !strings.Contains(msg, "skill") {
		t.Fatalf("system entity edit should explain where to change it: %s", msg)
	}
	mustCall[store.UpdateEntityResult](t, editor, "graph_update_entity", mcpserver.GraphUpdateEntityInput{EntityID: "alpha:skill/" + opsSkill, EntityUpdate: store.EntityUpdate{AddAliases: []string{"runbook"}}})

	// Web UI: the edit form is shown to editors and applies the change.
	do := func(token, method, path string, form url.Values) (int, string) {
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, _ := http.NewRequest(method, httpSrv.URL+path, body)
		req.Header.Set("Authorization", "Bearer "+token)
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	page := "/ui/graph/entity?id=" + url.QueryEscape(c.Entity.ID)
	if _, body := do("tok-editor", http.MethodGet, page, nil); !strings.Contains(body, `action="/ui/graph/entity/edit"`) {
		t.Fatal("edit form missing for an editor")
	}
	if _, body := do("tok-author", http.MethodGet, page, nil); strings.Contains(body, `action="/ui/graph/entity/edit"`) {
		t.Fatal("edit form shown to a contributor")
	}
	form := url.Values{"id": {c.Entity.ID}, "label": {"Jetson AGX Orin"}, "label_ja": {"ジェットソン"}, "class": {"swo:Hardware"}, "description": {"Edge AI module"}, "aliases": {"Orin\r\nJetson Orin\r\nAGX"}}
	if code, body := do("tok-author", http.MethodPost, "/ui/graph/entity/edit", form); code != http.StatusForbidden {
		t.Fatalf("contributor POST: %d %s", code, body)
	}
	if code, body := do("tok-editor", http.MethodPost, "/ui/graph/entity/edit", form); code != http.StatusSeeOther {
		t.Fatalf("editor POST: %d %s", code, body)
	}
	e := mustCall[mcpserver.GraphEntityOutput](t, editor, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: c.Entity.ID})
	if e.Entity.Label != "Jetson AGX Orin" || e.Entity.Description != "Edge AI module" || !slices.Contains(e.Entity.Aliases, "AGX") ||
		!slices.Contains(e.Entity.Aliases, "NVIDIA Jetson AGX Orin") { // the renamed-from label is kept as a synonym
		t.Fatalf("web edit not applied: %+v", e.Entity)
	}

	// Synonyms may contain commas: the form uses one per line.
	mustCall[store.UpdateEntityResult](t, editor, "graph_update_entity", mcpserver.GraphUpdateEntityInput{EntityID: c.Entity.ID, EntityUpdate: store.EntityUpdate{AddAliases: []string{"NVIDIA, Inc. module"}}})
	e = mustCall[mcpserver.GraphEntityOutput](t, editor, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: c.Entity.ID})
	aliases := strings.Join(e.Entity.Aliases, "\r\n")
	// A browser posts textarea newlines as CRLF.
	form = url.Values{"id": {c.Entity.ID}, "label": {e.Entity.Label}, "label_ja": {e.Entity.LabelJA}, "class": {e.Entity.Class},
		"description": {"Edge AI module\r\nfor robots"}, "aliases": {aliases}}
	if code, body := do("tok-editor", http.MethodPost, "/ui/graph/entity/edit", form); code != http.StatusSeeOther {
		t.Fatalf("editor POST: %d %s", code, body)
	}
	e2 := mustCall[mcpserver.GraphEntityOutput](t, editor, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: c.Entity.ID})
	if !slices.Equal(e2.Entity.Aliases, e.Entity.Aliases) || e2.Entity.Description != "Edge AI module\nfor robots" {
		t.Fatalf("comma synonym split or CRLF stored: %q %q", e2.Entity.Aliases, e2.Entity.Description)
	}
	// Saving the same form again changes nothing (CRLF compares equal to the stored LF).
	if code, _ := do("tok-editor", http.MethodPost, "/ui/graph/entity/edit", form); code != http.StatusSeeOther {
		t.Fatalf("second POST: %d", code)
	}
	if e3 := mustCall[mcpserver.GraphEntityOutput](t, editor, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: c.Entity.ID}); !e3.Entity.UpdatedAt.Equal(e2.Entity.UpdatedAt) {
		t.Fatalf("unchanged form recorded a change: %v -> %v", e2.Entity.UpdatedAt, e3.Entity.UpdatedAt)
	}

	// An entity whose class was deprecated keeps it when the form is saved.
	prop := mustCall[mcpserver.OntologyProposeOutput](t, root, "ontology_propose", mcpserver.OntologyProposeInput{Kind: "add_class",
		Payload: mustJSON(t, `{"id":"swo:Board","label_en":"Board","parents":["swo:Hardware"]}`), Rationale: "boards"})
	mustCall[mcpserver.OntologyReviewOutput](t, root, "ontology_review", mcpserver.OntologyReviewInput{ProposalID: prop.Proposal.ID, Decision: "approve"})
	mustCall[mcpserver.OntologyPublishOutput](t, root, "ontology_publish", mcpserver.OntologyPublishInput{Note: "boards"})
	board := mustCall[mcpserver.GraphCreateEntityOutput](t, author, "graph_create_entity", mcpserver.GraphCreateEntityInput{Workspace: "alpha", Label: "Carrier board", Class: "swo:Board"})
	prop = mustCall[mcpserver.OntologyProposeOutput](t, root, "ontology_propose", mcpserver.OntologyProposeInput{Kind: "deprecate_class",
		Payload: mustJSON(t, `{"id":"swo:Board","replaced_by":"swo:Hardware"}`), Rationale: "use Hardware"})
	mustCall[mcpserver.OntologyReviewOutput](t, root, "ontology_review", mcpserver.OntologyReviewInput{ProposalID: prop.Proposal.ID, Decision: "approve"})
	mustCall[mcpserver.OntologyPublishOutput](t, root, "ontology_publish", mcpserver.OntologyPublishInput{Note: "deprecate boards"})
	if _, body := do("tok-editor", http.MethodGet, "/ui/graph/entity?id="+url.QueryEscape(board.Entity.ID), nil); !strings.Contains(body, `<option value="swo:Board" selected>`) {
		t.Fatal("the deprecated current class is not the selected option")
	}
	form = url.Values{"id": {board.Entity.ID}, "label": {"Carrier board"}, "label_ja": {""}, "class": {"swo:Board"}, "description": {"Dev kit board"}, "aliases": {""}}
	if code, body := do("tok-editor", http.MethodPost, "/ui/graph/entity/edit", form); code != http.StatusSeeOther {
		t.Fatalf("POST: %d %s", code, body)
	}
	if b := mustCall[mcpserver.GraphEntityOutput](t, editor, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: board.Entity.ID}); b.Entity.Class != "swo:Board" || b.Entity.Description != "Dev kit board" {
		t.Fatalf("saving the form changed the deprecated class: %+v", b.Entity)
	}
}
