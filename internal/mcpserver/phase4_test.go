package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
)

func TestPhase4WebUIAndSEP2640(t *testing.T) {
	dataDir := t.TempDir()
	httpSrv, cleanup := startTestServer(t, dataDir)
	defer cleanup()

	editor := connectMCPClient(t, httpSrv.URL, "tok-editor")
	defer func() { _ = editor.Close() }()

	regOut, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "alpha",
		Name:        "webui-demo",
		Description: "Skill for Web UI and SEP-2640 testing",
		Category:    "devops",
		OriginType:  "wiki_generated",
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: "---\nname: webui-demo\ndescription: Skill for Web UI and SEP-2640 testing\n---\n# WebUI Demo\nTest content for UI."},
		},
	})
	if isErr {
		t.Fatal("failed to register skill")
	}

	// 1. Web UI requires Bearer auth.
	resp, err := http.Get(httpSrv.URL + "/ui")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /ui, got %d", resp.StatusCode)
	}

	// 2. Authenticated Web UI routes render expected content.
	client := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	for _, path := range []string{"/ui", "/ui/skills", "/ui/skills/" + regOut.SkillID, "/ui/wiki", "/ui/conflicts"} {
		req, _ := http.NewRequest(http.MethodGet, httpSrv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer tok-admin")
		r, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d: %s", path, r.StatusCode, string(body))
		}
	}

	// 3. Admin can toggle publish status via Web UI POST.
	form := url.Values{"target_status": {"published"}}
	postReq, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/ui/skills/"+regOut.SkillID+"/publish", strings.NewReader(form.Encode()))
	postReq.Header.Set("Authorization", "Bearer tok-admin")
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postResp, err := client.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after publish, got %d", postResp.StatusCode)
	}

	// 3b. Browser cookie login + CSRF protection on /ui/login and /ui/skills/{id}/publish.
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{
		Jar:           jar,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	loginForm := url.Values{"token": {"tok-admin"}}
	loginResp, err := browser.PostForm(httpSrv.URL+"/ui/login", loginForm)
	if err != nil {
		t.Fatal(err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 after /ui/login, got %d", loginResp.StatusCode)
	}

	uiDash, err := browser.Get(httpSrv.URL + "/ui")
	if err != nil {
		t.Fatal(err)
	}
	_ = uiDash.Body.Close()
	if uiDash.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on cookie-authenticated /ui, got %d", uiDash.StatusCode)
	}

	// POST without CSRF token must be rejected with 403.
	noCSRFResp, err := browser.PostForm(httpSrv.URL+"/ui/skills/"+regOut.SkillID+"/publish", url.Values{"target_status": {"draft"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = noCSRFResp.Body.Close()
	if noCSRFResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when CSRF token is missing, got %d", noCSRFResp.StatusCode)
	}

	// /ui/audit is admin-only: admin gets 200, editor gets 403.
	auditAdminResp, err := browser.Get(httpSrv.URL + "/ui/audit")
	if err != nil {
		t.Fatal(err)
	}
	_ = auditAdminResp.Body.Close()
	if auditAdminResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /ui/audit for admin, got %d", auditAdminResp.StatusCode)
	}
	edReq, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/ui/audit", nil)
	edReq.Header.Set("Authorization", "Bearer tok-editor")
	edResp, err := client.Do(edReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = edResp.Body.Close()
	if edResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on /ui/audit for editor, got %d", edResp.StatusCode)
	}

	// 4. SEP-2640 skills/list and skills/get over Streamable HTTP JSON-RPC.
	initReqPayload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "sep2640-test", "version": "1.0.0"},
		},
	}
	initBytes, _ := json.Marshal(initReqPayload)
	initReq, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/mcp", bytes.NewReader(initBytes))
	initReq.Header.Set("Authorization", "Bearer tok-editor")
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	initResp, err := client.Do(initReq)
	if err != nil {
		t.Fatal(err)
	}
	initBody, _ := io.ReadAll(initResp.Body)
	_ = initResp.Body.Close()
	sessionID := initResp.Header.Get("Mcp-Session-Id")
	if initResp.StatusCode != http.StatusOK || !strings.Contains(string(initBody), "io.modelcontextprotocol/skills") {
		t.Fatalf("expected SEP-2640 capability in initialize response, status=%d body=%s", initResp.StatusCode, string(initBody))
	}

	listPayload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "skills/list",
		"params":  map[string]any{},
	})
	listReq, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/mcp", bytes.NewReader(listPayload))
	listReq.Header.Set("Authorization", "Bearer tok-editor")
	listReq.Header.Set("Content-Type", "application/json")
	listReq.Header.Set("Accept", "application/json, text/event-stream")
	if sessionID != "" {
		listReq.Header.Set("Mcp-Session-Id", sessionID)
	}
	listResp, err := client.Do(listReq)
	if err != nil {
		t.Fatal(err)
	}
	listBody, _ := io.ReadAll(listResp.Body)
	_ = listResp.Body.Close()
	if listResp.StatusCode != http.StatusOK || !strings.Contains(string(listBody), "skill://alpha/webui-demo/SKILL.md") {
		t.Fatalf("expected skills/list to return skill:// URI, status=%d body=%s", listResp.StatusCode, string(listBody))
	}
}
