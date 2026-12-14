package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/ingest"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

func TestPhase2WikiAndIngestWorkflow(t *testing.T) {
	dataDir := t.TempDir()
	httpSrv, cleanup := startTestServer(t, dataDir)
	defer cleanup()

	editor := connectMCPClient(t, httpSrv.URL, "tok-editor")
	defer func() { _ = editor.Close() }()

	// 1. Register two skills from different projects.
	sk1, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "alpha",
		Name:        "systemd-deploy",
		Description: "Deploy Go services with systemd",
		Files:       []mcpserver.FileInput{{Path: "SKILL.md", Content: "# Systemd Deploy\nAlways run daemon-reload before restart."}},
	})
	if isErr {
		t.Fatal("failed to register skill 1")
	}

	sk2, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "beta",
		Name:        "service-restart",
		Description: "Zero-downtime service restart guide",
		Files:       []mcpserver.FileInput{{Path: "SKILL.md", Content: "# Service Restart\nCheck /healthz after systemctl restart."}},
	})
	if isErr {
		t.Fatal("failed to register skill 2")
	}

	// 2. Transactional ingest: begin -> context -> stage wiki_create -> commit.
	beginOut, isErr := callToolJSON[mcpserver.IngestBeginOutput](t, editor, "ingest_begin", mcpserver.IngestBeginInput{
		SkillIDs:  []string{sk1.SkillID, sk2.SkillID},
		AgentName: "hermes",
	})
	if isErr || beginOut.IngestID == "" || !strings.Contains(beginOut.SchemaMD, "SCHEMA.md") {
		t.Fatalf("unexpected ingest_begin output: %+v (isErr=%v)", beginOut, isErr)
	}

	ctxOut, isErr := callToolJSON[mcpserver.IngestContextOutput](t, editor, "ingest_context", mcpserver.IngestContextInput{
		IngestID: beginOut.IngestID,
	})
	if isErr || len(ctxOut.TargetSkills) != 2 {
		t.Fatalf("unexpected ingest_context output: %+v (isErr=%v)", ctxOut, isErr)
	}

	// Stage two cross-linked Wiki articles.
	stage1, isErr := callToolJSON[mcpserver.WikiWriteOutput](t, editor, "wiki_create", mcpserver.WikiCreateInput{
		Slug:         "systemd-operations",
		Title:        "Systemd Operations Guide",
		Category:     "workflows",
		Summary:      "Unified systemd deployment and restart checklist",
		Content:      "# Systemd Operations\nRun `daemon-reload` and verify `/healthz`. See [[healthcheck-patterns]].",
		SourceRefs:   []store.WikiSourceRef{{SkillID: sk1.SkillID, SkillVersion: sk1.Version}, {SkillID: sk2.SkillID, SkillVersion: sk2.Version}},
		RelatedSlugs: []string{"healthcheck-patterns"},
		IngestID:     beginOut.IngestID,
	})
	if isErr || !stage1.Staged {
		t.Fatalf("expected staged create, got %+v (isErr=%v)", stage1, isErr)
	}

	// Before commit, live wiki_read must not see the staged article.
	_, notLiveYet := callToolJSON[mcpserver.WikiReadOutput](t, editor, "wiki_read", mcpserver.WikiReadInput{
		Slug: "systemd-operations",
	})
	if !notLiveYet {
		t.Fatal("staged article should not be visible before ingest_commit")
	}

	// Commit transaction.
	commitOut, isErr := callToolJSON[mcpserver.IngestCommitOutput](t, editor, "ingest_commit", mcpserver.IngestCommitInput{
		IngestID:      beginOut.IngestID,
		CommitMessage: "wiki: synthesize systemd operations",
	})
	if isErr || len(commitOut.CommittedWikiIDs) != 1 || commitOut.GitCommit == "" {
		t.Fatalf("unexpected ingest_commit output: %+v (isErr=%v)", commitOut, isErr)
	}

	// Verify live Wiki article, source attribution, and wiki:// resource.
	readOut, isErr := callToolJSON[mcpserver.WikiReadOutput](t, editor, "wiki_read", mcpserver.WikiReadInput{
		Slug: "systemd-operations",
	})
	if isErr || readOut.Revision != 1 || len(readOut.SourceRefs) != 2 {
		t.Fatalf("unexpected wiki_read after commit: %+v (isErr=%v)", readOut, isErr)
	}
	if !strings.Contains(readOut.Content, sk1.SkillID) {
		t.Fatalf("expected source skill ID in frontmatter, got:\n%s", readOut.Content)
	}

	resRead, err := editor.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "wiki://article/systemd-operations",
	})
	if err != nil || len(resRead.Contents) != 1 || !strings.Contains(resRead.Contents[0].Text, "Systemd Operations") {
		t.Fatalf("unexpected wiki://article resource read: %+v, err=%v", resRead, err)
	}

	// 3. Optimistic locking: update with stale revision must fail; current revision succeeds.
	_, staleErr := callToolJSON[mcpserver.WikiWriteOutput](t, editor, "wiki_update", mcpserver.WikiUpdateInput{
		Slug:             "systemd-operations",
		ExpectedRevision: 99,
		Title:            "Stale Update",
		Category:         "workflows",
		Content:          "Should fail",
		SourceRefs:       []store.WikiSourceRef{{SkillID: sk1.SkillID, SkillVersion: sk1.Version}},
	})
	if !staleErr {
		t.Fatal("expected stale expected_revision update to fail")
	}

	updOut, isErr := callToolJSON[mcpserver.WikiWriteOutput](t, editor, "wiki_update", mcpserver.WikiUpdateInput{
		Slug:             "systemd-operations",
		ExpectedRevision: 1,
		Title:            "Systemd Operations Guide (Updated)",
		Category:         "workflows",
		Content:          "Updated with [[missing-target]] link.",
		SourceRefs:       []store.WikiSourceRef{{SkillID: sk1.SkillID, SkillVersion: sk1.Version}},
	})
	if isErr || updOut.Revision != 2 {
		t.Fatalf("expected revision 2 after update, got %+v (isErr=%v)", updOut, isErr)
	}

	// 4. Ingest abort rollback test.
	abortBegin, isErr := callToolJSON[mcpserver.IngestBeginOutput](t, editor, "ingest_begin", mcpserver.IngestBeginInput{
		SkillIDs: []string{sk1.SkillID},
	})
	if isErr {
		t.Fatal("ingest_begin for abort test failed")
	}
	_, isErr = callToolJSON[mcpserver.WikiWriteOutput](t, editor, "wiki_create", mcpserver.WikiCreateInput{
		Slug:       "aborted-article",
		Title:      "Should Not Exist",
		Content:    "Draft content",
		SourceRefs: []store.WikiSourceRef{{SkillID: sk1.SkillID, SkillVersion: sk1.Version}},
		IngestID:   abortBegin.IngestID,
	})
	if isErr {
		t.Fatal("staging for abort test failed")
	}
	abortOut, isErr := callToolJSON[mcpserver.IngestAbortOutput](t, editor, "ingest_abort", mcpserver.IngestAbortInput{
		IngestID: abortBegin.IngestID,
		Reason:   "agent interrupted",
	})
	if isErr || !abortOut.Aborted {
		t.Fatalf("expected aborted=true, got %+v (isErr=%v)", abortOut, isErr)
	}
	_, stillMissing := callToolJSON[mcpserver.WikiReadOutput](t, editor, "wiki_read", mcpserver.WikiReadInput{
		Slug: "aborted-article",
	})
	if !stillMissing {
		t.Fatal("aborted article must not exist in live Wiki")
	}

	// 5. Conflict detection & wiki_lint verification.
	confBegin, _ := callToolJSON[mcpserver.IngestBeginOutput](t, editor, "ingest_begin", mcpserver.IngestBeginInput{
		SkillIDs: []string{sk1.SkillID, sk2.SkillID},
	})
	_, isErr = callToolJSON[mcpserver.IngestCommitOutput](t, editor, "ingest_commit", mcpserver.IngestCommitInput{
		IngestID: confBegin.IngestID,
		ConflictsDetected: []ingest.ConflictInput{{
			WikiSlug:            "systemd-operations",
			Description:         "Alpha requires daemon-reload while Beta skips it",
			ConflictingSkillIDs: []string{sk1.SkillID, sk2.SkillID},
		}},
	})
	if isErr {
		t.Fatal("ingest_commit with conflicts_detected failed")
	}

	lintOut, isErr := callToolJSON[mcpserver.WikiLintOutput](t, editor, "wiki_lint", mcpserver.WikiLintInput{
		Scope: "all",
	})
	if isErr || lintOut.Count < 2 {
		t.Fatalf("expected lint to detect broken link and open conflict, got %+v (isErr=%v)", lintOut, isErr)
	}
}
