package mcpserver_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/migrations"
)

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b *bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if b.token != "" {
		clone.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.base.RoundTrip(clone)
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func startTestServer(t *testing.T, dataDir string) (*httptest.Server, func()) {
	t.Helper()
	return startTestServerWithTokens(t, dataDir, []config.TokenConfig{
		{ID: "admin-all", Name: "admin", TokenHash: hashToken("tok-admin"), Role: "admin", Projects: []string{"*"}},
		{ID: "editor-all", Name: "editor", TokenHash: hashToken("tok-editor"), Role: "editor", Projects: []string{"*"}},
		{ID: "ro-alpha", Name: "ro-alpha", TokenHash: hashToken("tok-ro-alpha"), Role: "readonly", Projects: []string{"alpha"}},
	})
}

func startTestServerWithTokens(t *testing.T, dataDir string, tokens []config.TokenConfig) (*httptest.Server, func()) {
	t.Helper()
	cfg := config.Default()
	cfg.Server.DataDir = dataDir
	cfg.Auth.Tokens = tokens
	// Apply the same defaults config.Load would.
	for i := range cfg.Auth.Tokens {
		tk := &cfg.Auth.Tokens[i]
		if len(tk.Workspaces) == 0 {
			tk.Workspaces = []string{"default"}
		}
		for j := range tk.Grants {
			if len(tk.Grants[j].Projects) == 0 {
				tk.Grants[j].Projects = []string{"*"}
			}
		}
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(context.Background(), migrations.All()...); err != nil {
		t.Fatal(err)
	}
	repo, err := storage.NewRepo(cfg.RepoDir(), true, cfg.Server.GitAuthorName, cfg.Server.GitAuthorEmail)
	if err != nil {
		t.Fatal(err)
	}
	authn, err := auth.NewAuthenticator(cfg.Auth)
	if err != nil {
		t.Fatal(err)
	}

	srv, err := mcpserver.New(cfg, st, repo)
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(srv.HTTPHandler(authn))
	cleanup := func() {
		httpSrv.CloseClientConnections()
		httpSrv.Close()
		_ = st.Close()
	}
	return httpSrv, cleanup
}

func connectMCPClient(t *testing.T, baseURL, token string) *mcp.ClientSession {
	t.Helper()
	httpClient := &http.Client{
		Transport: &bearerRoundTripper{
			token: token,
			base:  http.DefaultTransport,
		},
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint:   baseURL + "/mcp",
		HTTPClient: httpClient,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("connect MCP client: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callToolJSON[Out any](t *testing.T, session *mcp.ClientSession, name string, args any) (Out, bool) {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		// Tools above the caller's role are not listed, so calling one is
		// an "unknown tool" protocol error: treat it as a denial.
		if strings.Contains(err.Error(), "unknown tool") {
			var zero Out
			return zero, true
		}
		t.Fatalf("CallTool %s protocol error: %v", name, err)
	}
	var out Out
	if res.IsError {
		return out, true
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal structured content into %T: %v", out, err)
	}
	return out, false
}

func TestPhase1EndToEnd(t *testing.T) {
	dataDir := t.TempDir()
	httpSrv, cleanup := startTestServer(t, dataDir)

	editor := connectMCPClient(t, httpSrv.URL, "tok-editor")
	ctx := context.Background()

	// 1. Register multiple skills including Japanese content & related files.
	regOut, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:       "alpha",
		Name:          "deploy-check",
		Description:   "Pre-deployment verification checklist for Go services",
		Category:      "devops",
		Tags:          []string{"go", "deploy", "systemd"},
		SourceAgent:   "hermes",
		SourcePath:    ".agents/skills/deploy-check",
		RequiredTools: []string{"systemctl", "go"},
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: "# Deploy Check\nVerify systemd unit and Go binary health."},
			{Path: "scripts/check.sh", Content: "#!/usr/bin/env bash\necho ok\n"},
			{Path: "references/checklist.md", Content: "- Confirm healthz returns 200\n"},
		},
	})
	if isErr || regOut.AlreadyRegistered || regOut.FileCount != 3 {
		t.Fatalf("unexpected register output: %+v (isErr=%v)", regOut, isErr)
	}

	// 2. Same skill name in a different project ("beta") must be distinguished.
	regBeta, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "beta",
		Name:        "deploy-check",
		Description: "日本語のデプロイ前チェック手順書",
		Category:    "devops",
		Tags:        []string{"日本語", "確認"},
		SourceAgent: "kiro",
		SourcePath:  ".kiro/skills/deploy-check",
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: "# デプロイ確認\n本番反映前に疎通確認を実施する。"},
		},
	})
	if isErr || regBeta.SkillID == regOut.SkillID {
		t.Fatalf("expected distinct skill ID for beta project, got %+v (isErr=%v)", regBeta, isErr)
	}

	// 3. Duplicate registration prevention (same content -> already_registered=true).
	dupOut, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "alpha",
		Name:        "deploy-check",
		Description: "Pre-deployment verification checklist for Go services",
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: "# Deploy Check\nVerify systemd unit and Go binary health."},
			{Path: "scripts/check.sh", Content: "#!/usr/bin/env bash\necho ok\n"},
			{Path: "references/checklist.md", Content: "- Confirm healthz returns 200\n"},
		},
	})
	if isErr || !dupOut.AlreadyRegistered || dupOut.SkillID != regOut.SkillID {
		t.Fatalf("expected duplicate to return already_registered=true, got %+v (isErr=%v)", dupOut, isErr)
	}

	// 4. Reject secret & path traversal on registration.
	_, isErr = callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project: "alpha",
		Name:    "bad-secret",
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: "-----BEGIN OPENSSH PRIVATE KEY-----\nxxx"},
		},
	})
	if !isErr {
		t.Fatal("expected secret registration to fail")
	}

	_, isErr = callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project: "alpha",
		Name:    "bad-path",
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: "# ok"},
			{Path: "../../etc/passwd", Content: "nope"},
		},
	})
	if !isErr {
		t.Fatal("expected path traversal registration to fail")
	}

	// 5. Japanese and English search (including <3 rune fallback "Go").
	jpSearch, isErr := callToolJSON[mcpserver.SkillSearchOutput](t, editor, "skill_search", mcpserver.SkillSearchInput{
		Query: "デプロイ",
	})
	if isErr || jpSearch.Count != 1 || jpSearch.Results[0].Skill.Project != "beta" {
		t.Fatalf("unexpected Japanese search results: %+v (isErr=%v)", jpSearch, isErr)
	}

	shortSearch, isErr := callToolJSON[mcpserver.SkillSearchOutput](t, editor, "skill_search", mcpserver.SkillSearchInput{
		Query: "Go",
	})
	if isErr || shortSearch.Count == 0 {
		t.Fatalf("expected short-query fallback to find alpha skill, got %+v (isErr=%v)", shortSearch, isErr)
	}

	// 6. Read related file via skill_read_file and MCP Resource.
	fileOut, isErr := callToolJSON[mcpserver.SkillReadFileOutput](t, editor, "skill_read_file", mcpserver.SkillReadFileInput{
		SkillID:  regOut.SkillID,
		FilePath: "scripts/check.sh",
	})
	if isErr || !strings.Contains(fileOut.Content, "echo ok") {
		t.Fatalf("unexpected skill_read_file output: %+v (isErr=%v)", fileOut, isErr)
	}

	resRead, err := editor.ReadResource(ctx, &mcp.ReadResourceParams{
		URI: "skill://alpha/deploy-check/references/checklist.md",
	})
	if err != nil || len(resRead.Contents) != 1 || !strings.Contains(resRead.Contents[0].Text, "healthz") {
		t.Fatalf("unexpected ReadResource result: %+v, err=%v", resRead, err)
	}

	// 7. RBAC & Project ACL check: readonly token scoped to "alpha" cannot write or read "beta".
	roAlpha := connectMCPClient(t, httpSrv.URL, "tok-ro-alpha")
	_, isErr = callToolJSON[mcpserver.SkillRegisterOutput](t, roAlpha, "skill_register", mcpserver.SkillRegisterInput{
		Project: "alpha",
		Name:    "ro-attempt",
		Files:   []mcpserver.FileInput{{Path: "SKILL.md", Content: "# nope"}},
	})
	if !isErr {
		t.Fatal("expected readonly token to be denied write access")
	}

	roList, isErr := callToolJSON[mcpserver.SkillListOutput](t, roAlpha, "skill_list", mcpserver.SkillListInput{})
	if isErr || roList.Count != 1 || roList.Skills[0].Project != "alpha" {
		t.Fatalf("expected readonly alpha token to see only alpha skills, got %+v (isErr=%v)", roList, isErr)
	}

	// 8. Persistence across server restart.
	_ = editor.Close()
	_ = roAlpha.Close()
	cleanup()
	httpSrv2, cleanup2 := startTestServer(t, dataDir)
	defer cleanup2()

	editor2 := connectMCPClient(t, httpSrv2.URL, "tok-editor")
	defer func() { _ = editor2.Close() }()
	statusOut, isErr := callToolJSON[mcpserver.ServerStatusOutput](t, editor2, "server_status", mcpserver.ServerStatusInput{})
	if isErr || statusOut.SkillCount != 2 || statusOut.GitCommit == "" {
		t.Fatalf("expected persisted 2 skills and git commit after restart, got %+v (isErr=%v)", statusOut, isErr)
	}
}
