package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// knowledgeTokens covers the role and workspace combinations for workspace isolation and RBAC.
func knowledgeTokens() []config.TokenConfig {
	return []config.TokenConfig{
		{ID: "root", Name: "root", TokenHash: hashToken("tok-root"), Role: "admin", Workspaces: []string{"*"}, TrustedEnvironment: true},
		{ID: "p-editor", Name: "personal-editor", TokenHash: hashToken("tok-p-editor"), Role: "editor", Workspaces: []string{"personal"}},
		{ID: "c-author", Name: "corp-author", TokenHash: hashToken("tok-c-author"), Role: "editor", Workspaces: []string{"corporate"}, TrustedEnvironment: true},
		{ID: "c-reviewer", Name: "corp-reviewer", TokenHash: hashToken("tok-c-reviewer"), Role: "reviewer", Workspaces: []string{"corporate"}, TrustedEnvironment: true},
		{ID: "c-untrusted", Name: "corp-untrusted", TokenHash: hashToken("tok-c-untrusted"), Role: "reader", Workspaces: []string{"corporate"}},
		{ID: "mixed", Name: "mixed", TokenHash: hashToken("tok-mixed"), Role: "reader", Workspaces: []string{"default"},
			Grants: []config.GrantConfig{{Workspace: "personal", Role: "contributor"}}},
	}
}

func mustCall[Out any](t *testing.T, s *mcp.ClientSession, name string, args any) Out {
	t.Helper()
	out, isErr := callToolJSON[Out](t, s, name, args)
	if isErr {
		t.Fatalf("%s failed: %s", name, toolErrorText(t, s, name, args))
	}
	return out
}

func toolErrorText(t *testing.T, s *mcp.ClientSession, name string, args any) string {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func skillMD(name, desc, body string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body + "\n"
}

// rpc sends a raw JSON-RPC request (used for Skills Extension methods).
func rpc(t *testing.T, baseURL, token, method string, params any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: bad JSON %s", method, raw)
	}
	return out
}

func TestDesignKnowledgeModel(t *testing.T) {
	httpSrv, cleanup := startTestServerWithTokens(t, t.TempDir(), knowledgeTokens())
	defer cleanup()
	root := connectMCPClient(t, httpSrv.URL, "tok-root")
	pEditor := connectMCPClient(t, httpSrv.URL, "tok-p-editor")
	author := connectMCPClient(t, httpSrv.URL, "tok-c-author")
	reviewer := connectMCPClient(t, httpSrv.URL, "tok-c-reviewer")
	untrusted := connectMCPClient(t, httpSrv.URL, "tok-c-untrusted")

	tr := true
	mustCall[mcpserver.WorkspaceWriteOutput](t, root, "workspace_create", mcpserver.WorkspaceWriteInput{Name: "personal", Projects: []string{"hobby"}})
	mustCall[mcpserver.WorkspaceWriteOutput](t, root, "workspace_create", mcpserver.WorkspaceWriteInput{Name: "corporate", RequireTrustedAgent: &tr, Projects: []string{"camera"}})

	// Knowledge domains: a tree with aliases.
	empty := ""
	for _, d := range []mcpserver.DomainWriteInput{
		{ID: "embedded-linux", Name: "Embedded Linux", ParentID: &empty},
		{ID: "yocto", Name: "Yocto", ParentID: strPtr("embedded-linux")},
		{ID: "video-processing", Name: "Video processing", Aliases: []string{"映像処理"}},
		{ID: "gstreamer", Name: "GStreamer", ParentID: strPtr("video-processing")},
		{ID: "azure-devops", Name: "Azure DevOps"},
	} {
		mustCall[mcpserver.DomainWriteOutput](t, root, "domain_create", d)
	}

	register := func(s *mcp.ClientSession, in mcpserver.SkillRegisterInput) mcpserver.SkillRegisterOutput {
		t.Helper()
		return mustCall[mcpserver.SkillRegisterOutput](t, s, "skill_register", in)
	}
	build := register(author, mcpserver.SkillRegisterInput{
		Project: "camera", Type: "procedure", Domains: []string{"yocto", "gstreamer"},
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: skillMD("yocto-gstreamer-build", "Build a GStreamer camera pipeline image with Yocto. Yoctoで映像処理パイプラインをビルドする手順。", "# Build\nbitbake camera-image")},
			{Path: "references/layers.md", Content: "meta-gstreamer1.0"},
		},
	})
	if build.Workspace != "corporate" {
		t.Fatalf("project camera must place the skill in corporate, got %q", build.Workspace)
	}
	hobby := register(pEditor, mcpserver.SkillRegisterInput{
		Project: "hobby", Domains: []string{"video-processing"},
		Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("hobby-video-edit", "Edit holiday videos with ffmpeg.", "# Edit")}},
	})

	t.Run("duplicate registration is idempotent", func(t *testing.T) {
		again := register(author, mcpserver.SkillRegisterInput{
			Project: "camera", Type: "procedure", Domains: []string{"yocto", "gstreamer"},
			Files: []mcpserver.FileInput{
				{Path: "SKILL.md", Content: skillMD("yocto-gstreamer-build", "Build a GStreamer camera pipeline image with Yocto. Yoctoで映像処理パイプラインをビルドする手順。", "# Build\nbitbake camera-image")},
				{Path: "references/layers.md", Content: "meta-gstreamer1.0"},
			},
		})
		if !again.AlreadyRegistered || again.SkillID != build.SkillID {
			t.Fatalf("expected the same skill to be reported as already registered: %+v", again)
		}
	})

	t.Run("multiple domains and cross-domain search", func(t *testing.T) {
		for _, dom := range []string{"embedded-linux", "video-processing", "映像処理"} {
			out := mustCall[mcpserver.SkillListOutput](t, reviewer, "skill_list", mcpserver.SkillListInput{Domains: []string{dom}})
			if !hasSkill(out.Skills, build.SkillID) {
				t.Fatalf("domain %s (with sub-domains/aliases) should include the multi-domain skill: %+v", dom, out.Skills)
			}
		}
	})

	t.Run("Japanese and English natural-language search", func(t *testing.T) {
		for _, q := range []string{"映像処理パイプラインのビルド手順を知りたい", "how do I build a gstreamer pipeline with yocto"} {
			out := mustCall[mcpserver.SkillSearchOutput](t, reviewer, "skill_search", mcpserver.SkillSearchInput{Query: q})
			if len(out.Results) == 0 || out.Results[0].Skill.ID != build.SkillID {
				t.Fatalf("query %q should find the build skill first: %+v", q, out.Results)
			}
		}
	})

	t.Run("workspace isolation", func(t *testing.T) {
		if _, isErr := callToolJSON[mcpserver.SkillGetOutput](t, pEditor, "skill_get", mcpserver.SkillGetInput{SkillID: build.SkillID}); !isErr {
			t.Fatal("personal editor must not read a corporate skill")
		}
		out := mustCall[mcpserver.SkillSearchOutput](t, pEditor, "skill_search", mcpserver.SkillSearchInput{Query: "gstreamer"})
		for _, r := range out.Results {
			if r.Skill.Workspace != "personal" {
				t.Fatalf("personal editor saw %s skill %s", r.Skill.Workspace, r.Skill.ID)
			}
		}
		// The corporate workspace requires a trusted agent environment.
		ws := mustCall[mcpserver.WorkspaceListOutput](t, untrusted, "workspace_list", mcpserver.WorkspaceListInput{})
		for _, w := range ws.Workspaces {
			if w.Name == "corporate" {
				t.Fatal("an untrusted agent must not see the corporate workspace")
			}
		}
		if _, isErr := callToolJSON[mcpserver.SkillGetOutput](t, untrusted, "skill_get", mcpserver.SkillGetInput{SkillID: build.SkillID}); !isErr {
			t.Fatal("an untrusted agent must not read corporate skills")
		}
		// Corporate users cannot read personal skills either.
		if _, isErr := callToolJSON[mcpserver.SkillGetOutput](t, reviewer, "skill_get", mcpserver.SkillGetInput{SkillID: hobby.SkillID}); !isErr {
			t.Fatal("corporate reviewer must not read personal skills")
		}
		// A wiki article cannot cite skills from another workspace.
		if _, isErr := callToolJSON[mcpserver.WikiWriteOutput](t, root, "wiki_create", mcpserver.WikiCreateInput{
			Slug: "mixed", Title: "Mixed", Content: "x",
			SourceRefs: []store.WikiSourceRef{{SkillID: build.SkillID, SkillVersion: "1.0.0"}, {SkillID: hobby.SkillID, SkillVersion: "1.0.0"}},
		}); !isErr {
			t.Fatal("wiki articles must not mix workspaces")
		}
		mustCall[mcpserver.WikiWriteOutput](t, author, "wiki_create", mcpserver.WikiCreateInput{
			Slug: "camera-build", Title: "Camera image build", Content: "Use bitbake.", Domains: []string{"yocto"},
			SourceRefs: []store.WikiSourceRef{{SkillID: build.SkillID, SkillVersion: "1.0.0"}},
		})
		idx := mustCall[mcpserver.WikiReadOutput](t, pEditor, "wiki_read", mcpserver.WikiReadInput{Slug: "index.md"})
		if strings.Contains(idx.Content, "camera-build") {
			t.Fatal("index.md must be rendered per caller and hide corporate articles")
		}
		if _, isErr := callToolJSON[mcpserver.WikiReadOutput](t, pEditor, "wiki_read", mcpserver.WikiReadInput{Slug: "camera-build"}); !isErr {
			t.Fatal("personal editor must not read a corporate wiki article")
		}
		hist := mustCall[mcpserver.WikiHistoryOutput](t, reviewer, "wiki_history", mcpserver.WikiHistoryInput{Slug: "camera-build"})
		if len(hist.Revisions) != 1 || hist.Revisions[0].Author != "corp-author" {
			t.Fatalf("unexpected wiki history: %+v", hist)
		}
	})

	t.Run("per-workspace grants", func(t *testing.T) {
		mixed := connectMCPClient(t, httpSrv.URL, "tok-mixed")
		// contributor in personal: may register there.
		register(mixed, mcpserver.SkillRegisterInput{Workspace: "personal", Project: "hobby",
			Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("mixed-note", "A note.", "x")}}})
		// reader in default: may not.
		if _, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, mixed, "skill_register", mcpserver.SkillRegisterInput{Project: "shared",
			Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("nope", "no", "x")}}}); !isErr {
			t.Fatal("reader grant on default must not allow registration")
		}
	})

	// Policies.
	policyA := register(author, mcpserver.SkillRegisterInput{
		Project: "camera", Type: "policy", Required: true, Priority: 10,
		AppliesTo: &store.AppliesTo{Domains: []string{"video-processing"}},
		Files:     []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("no-external-video-upload", "Never upload customer video to external services.", "# Policy")}},
	})

	t.Run("required policy that is not approved blocks the context", func(t *testing.T) {
		out := mustCall[mcpserver.ContextResolveOutput](t, author, "context_resolve", mcpserver.ContextResolveInput{
			Project: "camera", Task: "GStreamerで映像を変換したい", Domains: []string{"gstreamer"}})
		if !out.Blocked || len(out.BlockReasons) == 0 {
			t.Fatalf("expected blocked context: %+v", out)
		}
		// The author cannot approve their own policy.
		if _, isErr := callToolJSON[mcpserver.SkillReviewOutput](t, author, "skill_review", mcpserver.SkillReviewInput{SkillID: policyA.SkillID, Decision: "approve"}); !isErr {
			t.Fatal("an editor must not be able to approve policies")
		}
		mustCall[mcpserver.SkillReviewOutput](t, reviewer, "skill_review", mcpserver.SkillReviewInput{SkillID: policyA.SkillID, Decision: "approve"})
		out = mustCall[mcpserver.ContextResolveOutput](t, author, "context_resolve", mcpserver.ContextResolveInput{
			Project: "camera", Task: "GStreamerで映像を変換したい", Domains: []string{"gstreamer"}, MaxResults: 1})
		if out.Blocked || len(out.Policies) != 1 || out.Policies[0].SkillID != policyA.SkillID {
			t.Fatalf("approved policy should apply: %+v", out)
		}
		if len(out.Skills) == 0 || out.Skills[0].SkillID != build.SkillID || len(out.Skills[0].Reasons) == 0 {
			t.Fatalf("expected the build skill with reasons: %+v", out.Skills)
		}
		// Policies never apply outside their conditions.
		out = mustCall[mcpserver.ContextResolveOutput](t, author, "context_resolve", mcpserver.ContextResolveInput{
			Project: "camera", Task: "write release notes", Domains: []string{"azure-devops"}})
		if len(out.Policies) != 0 {
			t.Fatalf("policy must not apply to azure-devops: %+v", out.Policies)
		}
	})

	t.Run("policy priority and conflicts", func(t *testing.T) {
		policyB := register(author, mcpserver.SkillRegisterInput{
			Project: "camera", Type: "policy", Priority: 5,
			AppliesTo: &store.AppliesTo{Domains: []string{"video-processing"}},
			Files:     []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("allow-upload-for-debug", "Video may be uploaded for debugging.", "# Policy")}},
		})
		mustCall[mcpserver.SkillReviewOutput](t, reviewer, "skill_review", mcpserver.SkillReviewInput{SkillID: policyB.SkillID, Decision: "approve"})
		mustCall[mcpserver.SkillClassifyOutput](t, reviewer, "skill_classify", mcpserver.SkillClassifyInput{SkillID: policyB.SkillID, ConflictsWith: []string{policyA.SkillID}})
		out := mustCall[mcpserver.PolicyResolveOutput](t, author, "policy_resolve", mcpserver.PolicyResolveInput{Project: "camera", Domains: []string{"gstreamer"}})
		if out.Blocked || len(out.Policies) != 1 || out.Policies[0].SkillID != policyA.SkillID || len(out.Overridden) != 1 {
			t.Fatalf("higher priority policy must win: %+v", out)
		}
		// Equal priority: the server cannot choose, so it blocks.
		p := 10
		mustCall[mcpserver.SkillClassifyOutput](t, reviewer, "skill_classify", mcpserver.SkillClassifyInput{SkillID: policyB.SkillID, Priority: &p})
		out = mustCall[mcpserver.PolicyResolveOutput](t, author, "policy_resolve", mcpserver.PolicyResolveInput{Project: "camera", Domains: []string{"gstreamer"}})
		if !out.Blocked {
			t.Fatalf("equal-priority conflict must block: %+v", out)
		}
		mustCall[mcpserver.SkillReviewOutput](t, reviewer, "skill_review", mcpserver.SkillReviewInput{SkillID: policyB.SkillID, Decision: "reject"})
		// An editor changing an approved policy's conditions is refused.
		if _, isErr := callToolJSON[mcpserver.SkillClassifyOutput](t, author, "skill_classify", mcpserver.SkillClassifyInput{SkillID: policyA.SkillID, Required: new(bool)}); !isErr {
			t.Fatal("an editor must not change how an approved policy applies")
		}
	})

	t.Run("tool prerequisites and context acknowledgements", func(t *testing.T) {
		pre := register(author, mcpserver.SkillRegisterInput{
			Project: "camera", Type: "prerequisite", Required: true,
			ToolBindings: []store.ToolBinding{{Server: "edge-diagnostic", Tool: "restart_*", Operation: "write"}},
			Files:        []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("check-recording-before-restart", "Confirm no recording is running before restarting a service.", "# Check")}},
		})
		mustCall[mcpserver.SkillReviewOutput](t, reviewer, "skill_review", mcpserver.SkillReviewInput{SkillID: pre.SkillID, Decision: "approve"})
		ctx1 := mustCall[mcpserver.ContextResolveOutput](t, author, "context_resolve", mcpserver.ContextResolveInput{Project: "camera", Task: "restart the recorder"})
		ctx2 := mustCall[mcpserver.ContextResolveOutput](t, author, "context_resolve", mcpserver.ContextResolveInput{Project: "camera", Task: "restart the recorder"})
		if ctx1.ContextID == ctx2.ContextID {
			t.Fatal("each context_resolve must create its own context")
		}
		in := mcpserver.SkillResolveForToolInput{ContextID: ctx1.ContextID, Server: "edge-diagnostic", Tool: "restart_service", Operation: "write"}
		out := mustCall[mcpserver.SkillResolveForToolOutput](t, author, "skill_resolve_for_tool", in)
		if out.Ready || len(out.Prerequisites) != 1 || out.Prerequisites[0].SkillID != pre.SkillID {
			t.Fatalf("prerequisite must be pending: %+v", out)
		}
		// Read-only calls are not bound.
		ro := mustCall[mcpserver.SkillResolveForToolOutput](t, author, "skill_resolve_for_tool", mcpserver.SkillResolveForToolInput{ContextID: ctx1.ContextID, Server: "edge-diagnostic", Tool: "get_service_status", Operation: "read"})
		if !ro.Ready || len(ro.Prerequisites) != 0 {
			t.Fatalf("read tool must not need the prerequisite: %+v", ro)
		}
		// Contexts are used concurrently and independently.
		var wg sync.WaitGroup
		for _, c := range []string{ctx1.ContextID, ctx2.ContextID} {
			wg.Add(1)
			go func(id, status string) {
				defer wg.Done()
				_, _ = callToolJSON[mcpserver.PrerequisiteAckOutput](t, author, "prerequisite_ack", mcpserver.PrerequisiteAckInput{ContextID: id, SkillID: pre.SkillID, Status: status})
			}(c, map[bool]string{true: "completed", false: "retrieved"}[c == ctx1.ContextID])
		}
		wg.Wait()
		out = mustCall[mcpserver.SkillResolveForToolOutput](t, author, "skill_resolve_for_tool", in)
		if !out.Ready || out.Prerequisites[0].AckStatus != "completed" {
			t.Fatalf("completed prerequisite must make the tool ready: %+v", out)
		}
		in.ContextID = ctx2.ContextID
		out = mustCall[mcpserver.SkillResolveForToolOutput](t, author, "skill_resolve_for_tool", in)
		if out.Ready {
			t.Fatal("another context's acknowledgement must not leak")
		}
		// Contexts belong to their token.
		if _, isErr := callToolJSON[mcpserver.PrerequisiteAckOutput](t, reviewer, "prerequisite_ack", mcpserver.PrerequisiteAckInput{ContextID: ctx1.ContextID, SkillID: pre.SkillID, Status: "completed"}); !isErr {
			t.Fatal("a context must not be usable by another token")
		}
	})

	t.Run("dependencies and cycle detection", func(t *testing.T) {
		dep := register(author, mcpserver.SkillRegisterInput{Project: "camera", Domains: []string{"yocto"},
			Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("yocto-setup", "Set up a Yocto build host.", "# Setup")}}})
		mustCall[mcpserver.SkillClassifyOutput](t, author, "skill_classify", mcpserver.SkillClassifyInput{SkillID: build.SkillID, DependsOn: []string{dep.SkillID}})
		if _, isErr := callToolJSON[mcpserver.SkillClassifyOutput](t, author, "skill_classify", mcpserver.SkillClassifyInput{SkillID: dep.SkillID, DependsOn: []string{build.SkillID}}); !isErr {
			t.Fatal("a circular dependency must be rejected")
		}
		out := mustCall[mcpserver.SkillDependenciesOutput](t, reviewer, "skill_dependencies", mcpserver.SkillDependenciesInput{SkillID: build.SkillID})
		if len(out.Dependencies) != 1 || out.Dependencies[0].SkillID != dep.SkillID {
			t.Fatalf("unexpected dependencies: %+v", out)
		}
		rel := mustCall[mcpserver.SkillRelatedOutput](t, reviewer, "skill_related", mcpserver.SkillRelatedInput{SkillID: build.SkillID})
		if len(rel.Skills) == 0 {
			t.Fatal("expected related skills")
		}
	})

	t.Run("experiences start unverified and refuse secrets", func(t *testing.T) {
		if _, isErr := callToolJSON[mcpserver.ExperienceOutput](t, author, "experience_register", mcpserver.ExperienceRegisterInput{
			Project: "camera", Kind: "failure", Title: "leak", Content: "-----BEGIN OPENSSH PRIVATE KEY-----\nabc"}); !isErr {
			t.Fatal("experiences containing secrets must be refused")
		}
		e := mustCall[mcpserver.ExperienceOutput](t, author, "experience_register", mcpserver.ExperienceRegisterInput{
			Project: "camera", Kind: "fix", Title: "bitbake fails on Ubuntu 26.04",
			Content: "bitbake の do_fetch が失敗する。古いホストツールを使うと回避できる。", Domains: []string{"yocto"}})
		if e.Experience.Status != "unverified" {
			t.Fatalf("new experience must be unverified: %+v", e)
		}
		found := mustCall[mcpserver.ExperienceSearchOutput](t, reviewer, "experience_search", mcpserver.ExperienceSearchInput{Query: "bitbake 失敗"})
		if found.Count != 1 {
			t.Fatalf("expected the experience to be found: %+v", found)
		}
		if _, isErr := callToolJSON[mcpserver.ExperienceOutput](t, author, "experience_review", mcpserver.ExperienceReviewInput{ExperienceID: e.Experience.ID, Decision: "verified"}); !isErr {
			t.Fatal("an editor must not verify experiences")
		}
		v := mustCall[mcpserver.ExperienceOutput](t, reviewer, "experience_review", mcpserver.ExperienceReviewInput{ExperienceID: e.Experience.ID, Decision: "verified"})
		if v.Experience.Status != "verified" {
			t.Fatalf("unexpected review result: %+v", v)
		}
		if _, isErr := callToolJSON[mcpserver.ExperienceOutput](t, pEditor, "experience_get", mcpserver.ExperienceGetInput{ExperienceID: e.Experience.ID}); !isErr {
			t.Fatal("experiences are workspace scoped")
		}
	})

	t.Run("draft and published separation and Skills Extension conformance", func(t *testing.T) {
		list := rpc(t, httpSrv.URL, "tok-root", "skills/list", map[string]any{})
		res := list["result"].(map[string]any)
		if res["resultType"] != "complete" || res["ttlMs"] == nil || res["cacheScope"] == nil {
			t.Fatalf("skills/list result is missing required fields: %v", res)
		}
		if n := len(res["skills"].([]any)); n != 0 {
			t.Fatalf("drafts must not be listed, got %d", n)
		}
		// Publishing needs a publisher; the root admin publishes.
		if _, isErr := callToolJSON[mcpserver.SkillPublishOutput](t, reviewer, "skill_publish", mcpserver.SkillPublishInput{SkillID: build.SkillID, TargetStatus: "published"}); !isErr {
			t.Fatal("a reviewer must not publish")
		}
		mustCall[mcpserver.SkillPublishOutput](t, root, "skill_publish", mcpserver.SkillPublishInput{SkillID: build.SkillID, TargetStatus: "published"})

		res = rpc(t, httpSrv.URL, "tok-root", "skills/list", map[string]any{})["result"].(map[string]any)
		skills := res["skills"].([]any)
		if len(skills) != 1 {
			t.Fatalf("expected one published skill: %v", res)
		}
		entry := skills[0].(map[string]any)
		uri := entry["uri"].(string)
		fm := entry["frontmatter"].(map[string]any)
		if uri != "skill://camera/yocto-gstreamer-build/SKILL.md" || fm["name"] != "yocto-gstreamer-build" {
			t.Fatalf("entry URI/frontmatter mismatch: %v", entry)
		}
		digest := regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
		for _, r := range entry["resources"].([]any) {
			rm := r.(map[string]any)
			if !digest.MatchString(rm["digest"].(string)) || rm["size"] == nil {
				t.Fatalf("bad resource entry: %v", rm)
			}
		}
		// Untrusted and other-workspace callers do not see it.
		for _, tok := range []string{"tok-c-untrusted", "tok-p-editor"} {
			r := rpc(t, httpSrv.URL, tok, "skills/list", map[string]any{})["result"].(map[string]any)
			if len(r["skills"].([]any)) != 0 {
				t.Fatalf("%s must not see corporate skills", tok)
			}
			g := rpc(t, httpSrv.URL, tok, "skills/get", map[string]any{"uri": uri})
			if errObj, ok := g["error"].(map[string]any); !ok || errObj["code"].(float64) != -32602 {
				t.Fatalf("%s: skills/get must answer -32602 for an invisible skill: %v", tok, g)
			}
		}
		dir := rpc(t, httpSrv.URL, "tok-root", "resources/directory/read", map[string]any{"uri": "skill://camera/yocto-gstreamer-build"})["result"].(map[string]any)
		var names []string
		for _, r := range dir["resources"].([]any) {
			rm := r.(map[string]any)
			names = append(names, rm["name"].(string)+":"+rm["mimeType"].(string))
		}
		if strings.Join(names, ",") != "SKILL.md:text/markdown,references:inode/directory" {
			t.Fatalf("unexpected directory listing: %v", names)
		}

		// A new version stays a draft for standard clients until published again.
		cur := mustCall[mcpserver.SkillGetOutput](t, author, "skill_get", mcpserver.SkillGetInput{SkillID: build.SkillID})
		mustCall[mcpserver.SkillUpdateOutput](t, author, "skill_update", mcpserver.SkillUpdateInput{SkillID: build.SkillID, Version: "1.1.0", ExpectedRevision: cur.Skill.Revision,
			Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD("yocto-gstreamer-build", "Build v1.1.", "# Build v1.1 DRAFT")}}})
		read, err := root.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
		if err != nil || strings.Contains(read.Contents[0].Text, "DRAFT") {
			t.Fatalf("resources/read must serve the published version, err=%v", err)
		}
	})

	t.Run("publish validates the Agent Skills format", func(t *testing.T) {
		bad := register(author, mcpserver.SkillRegisterInput{Project: "camera", Name: "bad-skill",
			Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: "# no frontmatter"}}})
		if _, isErr := callToolJSON[mcpserver.SkillPublishOutput](t, root, "skill_publish", mcpserver.SkillPublishInput{SkillID: bad.SkillID, TargetStatus: "published"}); !isErr {
			t.Fatal("publishing a SKILL.md without frontmatter must fail")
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
			"/ui":                              "corporate",
			"/ui/domains":                      "video-processing",
			"/ui/policies?workspace=corporate": "no-external-video-upload",
			"/ui/experiences":                  "bitbake fails",
			"/ui/ingests":                      "camera-build",
			"/ui/skills?workspace=corporate&domain=embedded-linux&domain=azure-devops": "yocto-gstreamer-build",
			"/ui/skills/" + build.SkillID: "Dependencies",
			"/ui/wiki/camera-build":       "Revision History",
		} {
			code, body := get("tok-root", path)
			if code != http.StatusOK || !strings.Contains(body, want) {
				t.Errorf("GET %s: status %d, missing %q", path, code, want)
			}
		}
		code, body := get("tok-root", "/ui/skills?type=policy")
		if code != http.StatusOK || strings.Contains(body, "yocto-gstreamer-build") {
			t.Errorf("type filter did not exclude procedures")
		}
		if code, _ := get("tok-c-untrusted", "/ui/skills/"+build.SkillID); code != http.StatusNotFound {
			t.Errorf("untrusted agent got %d for a corporate skill page", code)
		}
		if _, body := get("tok-p-editor", "/ui/experiences"); strings.Contains(body, "bitbake fails") {
			t.Error("experiences page leaked another workspace")
		}
	})

	t.Run("tools are filtered by role", func(t *testing.T) {
		tools, err := untrusted.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tl := range tools.Tools {
			if strings.HasPrefix(tl.Name, "ingest_") || tl.Name == "skill_publish" || tl.Name == "workspace_create" {
				t.Fatalf("reader must not see %s", tl.Name)
			}
		}
	})

	t.Run("read tools are annotated read-only", func(t *testing.T) {
		tools, err := untrusted.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		additive := 0
		for _, tl := range tools.Tools {
			a := tl.Annotations
			if a == nil || a.OpenWorldHint == nil || *a.OpenWorldHint {
				t.Fatalf("%s: want openWorldHint false, got %+v", tl.Name, a)
			}
			if tl.Name == "context_resolve" || tl.Name == "prerequisite_ack" {
				additive++
				if a.ReadOnlyHint || a.DestructiveHint == nil || *a.DestructiveHint {
					t.Errorf("%s records state: want readOnly false, destructive false, got %+v", tl.Name, a)
				}
			} else if !a.ReadOnlyHint {
				t.Errorf("%s: want readOnlyHint true", tl.Name)
			}
		}
		if additive != 2 {
			t.Errorf("reader sees %d of context_resolve/prerequisite_ack, want 2", additive)
		}
	})
}

func strPtr(s string) *string { return &s }

func hasSkill(list []store.Skill, id string) bool {
	for _, s := range list {
		if s.ID == id {
			return true
		}
	}
	return false
}
