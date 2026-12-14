package mcpserver_test

import (
	"archive/zip"
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

func TestWebMaintenanceImportExportAndMerge(t *testing.T) {
	dataDir := t.TempDir()
	httpSrv, cleanup := startTestServer(t, dataDir)
	defer cleanup()

	editor := connectMCPClient(t, httpSrv.URL, "tok-editor")
	defer func() { _ = editor.Close() }()

	client := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}

	// 1. Non-admin (editor) is forbidden from /ui/maintenance.
	edReq, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/ui/maintenance", nil)
	edReq.Header.Set("Authorization", "Bearer tok-editor")
	edResp, err := client.Do(edReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = edResp.Body.Close()
	if edResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for editor on /ui/maintenance, got %d", edResp.StatusCode)
	}

	// 2. Admin can run integrity_check and optimize.
	for _, ep := range []string{"/ui/maintenance/integrity", "/ui/maintenance/optimize"} {
		req, _ := http.NewRequest(http.MethodPost, httpSrv.URL+ep, nil)
		req.Header.Set("Authorization", "Bearer tok-admin")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("POST %s expected 303, got %d", ep, resp.StatusCode)
		}
	}

	// 3. Export SQLite backup and Git repo archive.
	dbReq, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/ui/maintenance/export/db", nil)
	dbReq.Header.Set("Authorization", "Bearer tok-admin")
	dbResp, err := client.Do(dbReq)
	if err != nil {
		t.Fatal(err)
	}
	dbBytes, _ := io.ReadAll(dbResp.Body)
	_ = dbResp.Body.Close()
	if dbResp.StatusCode != http.StatusOK || !strings.HasPrefix(string(dbBytes), "SQLite format 3") {
		t.Fatalf("expected valid SQLite backup, status=%d len=%d", dbResp.StatusCode, len(dbBytes))
	}

	repoReq, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/ui/maintenance/export/repo", nil)
	repoReq.Header.Set("Authorization", "Bearer tok-admin")
	repoResp, err := client.Do(repoReq)
	if err != nil {
		t.Fatal(err)
	}
	repoBytes, _ := io.ReadAll(repoResp.Body)
	_ = repoResp.Body.Close()
	if repoResp.StatusCode != http.StatusOK || len(repoBytes) < 2 || repoBytes[0] != 0x1f || repoBytes[1] != 0x8b {
		t.Fatalf("expected valid gzip repo export, status=%d len=%d", repoResp.StatusCode, len(repoBytes))
	}

	// 4. Import Skill via .zip upload.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w1, _ := zw.Create("SKILL.md")
	_, _ = w1.Write([]byte("# Imported Skill\nUploaded via Web UI."))
	w2, _ := zw.Create("scripts/hello.sh")
	_, _ = w2.Write([]byte("echo hi\n"))
	_ = zw.Close()

	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	_ = mw.WriteField("project", "alpha")
	_ = mw.WriteField("name", "zip-imported")
	_ = mw.WriteField("category", "tools")
	_ = mw.WriteField("version", "1.0.0")
	fw, _ := mw.CreateFormFile("file", "skill.zip")
	_, _ = fw.Write(zipBuf.Bytes())
	_ = mw.Close()

	impReq, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/ui/maintenance/import", &formBuf)
	impReq.Header.Set("Authorization", "Bearer tok-admin")
	impReq.Header.Set("Content-Type", mw.FormDataContentType())
	impResp, err := client.Do(impReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = impResp.Body.Close()
	if impResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after zip import, got %d", impResp.StatusCode)
	}

	gotSkill, isErr := callToolJSON[mcpserver.SkillGetOutput](t, editor, "skill_get", mcpserver.SkillGetInput{
		Project: "alpha",
		Name:    "zip-imported",
	})
	if isErr || len(gotSkill.Files) != 2 {
		t.Fatalf("expected imported skill with 2 files, got %+v (isErr=%v)", gotSkill, isErr)
	}

	// 5. Wiki manual merge: create two Wiki articles and merge source into target.
	sk2, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "beta",
		Name:        "merge-src-skill",
		Description: "Second source skill",
		Files:       []mcpserver.FileInput{{Path: "SKILL.md", Content: "# Merge Src\nDetails."}},
	})
	if isErr {
		t.Fatal("failed to register second skill")
	}

	_, isErr = callToolJSON[mcpserver.WikiWriteOutput](t, editor, "wiki_create", mcpserver.WikiCreateInput{
		Slug:       "target-doc",
		Title:      "Target Doc",
		Category:   "concepts",
		Content:    "Target body",
		SourceRefs: []store.WikiSourceRef{{SkillID: gotSkill.Skill.ID, SkillVersion: "1.0.0"}},
	})
	if isErr {
		t.Fatal("failed to create target wiki")
	}
	_, isErr = callToolJSON[mcpserver.WikiWriteOutput](t, editor, "wiki_create", mcpserver.WikiCreateInput{
		Slug:       "source-doc",
		Title:      "Source Doc",
		Category:   "concepts",
		Content:    "Source body",
		SourceRefs: []store.WikiSourceRef{{SkillID: sk2.SkillID, SkillVersion: sk2.Version}},
	})
	if isErr {
		t.Fatal("failed to create source wiki")
	}

	mergeForm := url.Values{
		"target_slug": {"target-doc"},
		"source_slug": {"source-doc"},
		"title":       {"Merged Guide"},
		"summary":     {"Combined target and source"},
		"content":     {"# Merged Guide\nTarget + Source combined."},
	}
	mReq, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/ui/wiki-merge", strings.NewReader(mergeForm.Encode()))
	mReq.Header.Set("Authorization", "Bearer tok-admin")
	mReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	mResp, err := client.Do(mReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = mResp.Body.Close()
	if mResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 after wiki merge, got %d", mResp.StatusCode)
	}

	merged, isErr := callToolJSON[mcpserver.WikiReadOutput](t, editor, "wiki_read", mcpserver.WikiReadInput{
		Slug: "target-doc",
	})
	if isErr || len(merged.SourceRefs) != 2 || merged.Revision != 2 {
		t.Fatalf("expected merged wiki with 2 source refs and rev 2, got %+v (isErr=%v)", merged, isErr)
	}
	srcAfter, isErr := callToolJSON[mcpserver.WikiReadOutput](t, editor, "wiki_read", mcpserver.WikiReadInput{
		Slug: "source-doc",
	})
	if isErr || srcAfter.Article.Status != "archived" {
		t.Fatalf("expected source wiki to be archived, got %+v (isErr=%v)", srcAfter, isErr)
	}
}
