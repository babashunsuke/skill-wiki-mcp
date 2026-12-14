package mcpserver_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
)

func TestPhase3SkillLifecycleAndPublish(t *testing.T) {
	dataDir := t.TempDir()
	httpSrv, cleanup := startTestServer(t, dataDir)
	defer cleanup()

	editor := connectMCPClient(t, httpSrv.URL, "tok-editor")
	defer func() { _ = editor.Close() }()
	admin := connectMCPClient(t, httpSrv.URL, "tok-admin")
	defer func() { _ = admin.Close() }()

	// 1. Register v1.0.0 of a wiki-generated draft skill.
	regOut, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "shared",
		Name:        "k8s-rollout",
		Description: "Kubernetes rollout safety check",
		OriginType:  "wiki_generated",
		Version:     "1.0.0",
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: "# K8s Rollout v1\nCheck kubectl rollout status."},
		},
	})
	if isErr {
		t.Fatal("failed to register initial skill")
	}

	// Verify initial publish_status is draft.
	getV1, isErr := callToolJSON[mcpserver.SkillGetOutput](t, editor, "skill_get", mcpserver.SkillGetInput{
		SkillID: regOut.SkillID,
	})
	if isErr || getV1.Skill.PublishStatus != "draft" || getV1.Skill.OriginType != "wiki_generated" {
		t.Fatalf("expected draft wiki_generated skill, got %+v (isErr=%v)", getV1.Skill, isErr)
	}

	// 2. Update to v2.0.0 with optimistic locking.
	updOut, isErr := callToolJSON[mcpserver.SkillUpdateOutput](t, editor, "skill_update", mcpserver.SkillUpdateInput{
		SkillID:          regOut.SkillID,
		ExpectedRevision: getV1.Skill.Revision,
		Version:          "2.0.0",
		Description:      "Kubernetes rollout safety check v2",
		Changelog:        "Added canary health verification",
		Files: []mcpserver.FileInput{
			{Path: "SKILL.md", Content: "---\nname: k8s-rollout\ndescription: Check canary metrics and rollout status.\n---\n# K8s Rollout v2\nCheck canary metrics and rollout status."},
		},
	})
	if isErr || updOut.NewVersion != "2.0.0" || updOut.Revision != 2 {
		t.Fatalf("unexpected skill_update output: %+v (isErr=%v)", updOut, isErr)
	}

	// 3. Check skill_history shows both versions and v1.0.0 raw file is untouched.
	histOut, isErr := callToolJSON[mcpserver.SkillHistoryOutput](t, editor, "skill_history", mcpserver.SkillHistoryInput{
		SkillID: regOut.SkillID,
	})
	if isErr || len(histOut.Versions) != 2 || histOut.ActiveVersion != "2.0.0" {
		t.Fatalf("unexpected skill_history output: %+v (isErr=%v)", histOut, isErr)
	}
	v1RawPath := filepath.Join(dataDir, "repo", "raw", "skills", "shared", "k8s-rollout", "v1.0.0", "SKILL.md")
	v1Data, err := os.ReadFile(v1RawPath)
	if err != nil || !strings.Contains(string(v1Data), "K8s Rollout v1") {
		t.Fatalf("expected immutable v1.0.0 raw file to remain intact, err=%v", err)
	}

	// 4. Editor cannot publish; Admin can publish to published/skills/.
	_, editorDenied := callToolJSON[mcpserver.SkillPublishOutput](t, editor, "skill_publish", mcpserver.SkillPublishInput{
		SkillID:      regOut.SkillID,
		TargetStatus: "published",
	})
	if !editorDenied {
		t.Fatal("expected editor to be denied skill_publish")
	}

	pubOut, isErr := callToolJSON[mcpserver.SkillPublishOutput](t, admin, "skill_publish", mcpserver.SkillPublishInput{
		SkillID:      regOut.SkillID,
		TargetStatus: "published",
		ReviewNote:   "Approved for cross-team reuse",
	})
	if isErr || pubOut.PublishStatus != "published" || pubOut.PublishedPath == "" {
		t.Fatalf("unexpected skill_publish output: %+v (isErr=%v)", pubOut, isErr)
	}
	pubFile := filepath.Join(dataDir, "repo", filepath.FromSlash(pubOut.PublishedPath), "SKILL.md")
	if _, err := os.Stat(pubFile); err != nil {
		t.Fatalf("expected published SKILL.md at %s: %v", pubFile, err)
	}

	// 5. Admin rolls back to v1.0.0.
	rbOut, isErr := callToolJSON[mcpserver.SkillRollbackOutput](t, admin, "skill_rollback", mcpserver.SkillRollbackInput{
		SkillID:       regOut.SkillID,
		TargetVersion: "1.0.0",
		Reason:        "Revert canary check",
	})
	if isErr || rbOut.ActiveVersion != "1.0.0" {
		t.Fatalf("unexpected skill_rollback output: %+v (isErr=%v)", rbOut, isErr)
	}

	getAfterRB, isErr := callToolJSON[mcpserver.SkillGetOutput](t, editor, "skill_get", mcpserver.SkillGetInput{
		SkillID: regOut.SkillID,
	})
	if isErr || getAfterRB.Version != "1.0.0" || !strings.Contains(getAfterRB.SkillMD, "K8s Rollout v1") {
		t.Fatalf("expected active version v1.0.0 after rollback, got %+v (isErr=%v)", getAfterRB, isErr)
	}
}
