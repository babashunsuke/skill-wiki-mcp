// Package wiki manages SCHEMA.md, index.md, changelog.md, and Markdown rendering for the LLM Wiki layer.
package wiki

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// DefaultSchemaMD defines the Karpathy LLM Wiki schema, rules, and ingest workflow.
const DefaultSchemaMD = `# Skill Wiki Schema (SCHEMA.md)

This Wiki follows the 3-layer LLM Wiki architecture:
1. **Raw Sources** (` + "`raw/skills/`" + `): Immutable original Agent Skills (` + "`SKILL.md`" + ` and related files).
2. **Wiki** (` + "`wiki/`" + `): Synthesized, cross-project knowledge articles maintained by AI agents.
3. **Published Skills** (` + "`published/skills/`" + `): Reviewed and approved reusable skills derived from the Wiki.

## Directory & Naming Rules
- Articles live under ` + "`wiki/<category>/<slug>.md`" + `.
- Categories: ` + "`concepts`" + `, ` + "`workflows`" + `, ` + "`tools`" + `, ` + "`troubleshooting`" + `, or domain-specific slugs.
- Cross-reference other articles using Markdown links: ` + "`[Article Title](wiki://<slug>)`" + ` or ` + "`[[slug]]`" + `.

## Workspaces and Domains
- Every article belongs to exactly one workspace. Cite only skills from that workspace; never merge knowledge across workspaces.
- Classify articles with knowledge domains (` + "`domains`" + `, see ` + "`domain_list`" + `). An article may belong to several domains.
- ` + "`index.md`" + ` and ` + "`changelog.md`" + ` cover all workspaces; agents read them through ` + "`wiki_read`" + `, which shows only what the caller may see.

## Source Attribution (Mandatory)
Every Wiki article MUST record its provenance in frontmatter and in ` + "`wiki_sources`" + `:
- ` + "`skill_id`" + `
- ` + "`skill_version`" + `
- Raw storage reference (` + "`raw/skills/<project>/<skill>/v<version>/`" + `)

## Ingestion Workflow
1. Call ` + "`ingest_begin`" + ` with target ` + "`skill_ids`" + ` to obtain ` + "`ingest_id`" + ` and ` + "`SCHEMA.md`" + `.
2. Call ` + "`ingest_context`" + ` to inspect the raw skills and related existing Wiki articles.
3. Synthesize technical knowledge, workflows, constraints, and dependencies across skills (do NOT just copy ` + "`SKILL.md`" + `).
4. Stage new or updated articles using ` + "`wiki_create`" + ` / ` + "`wiki_update`" + ` with ` + "`ingest_id`" + ` and ` + "`expected_revision`" + `.
5. If contradictions between skills are found, do NOT silently overwrite; report them in ` + "`conflicts_detected`" + ` on ` + "`ingest_commit`" + `.
6. Call ` + "`ingest_commit`" + ` to atomically persist changes, update ` + "`index.md`" + ` & ` + "`changelog.md`" + `, and commit to Git.

## Maintenance
- Run ` + "`wiki_lint`" + ` periodically to detect broken links, missing sources, open conflicts, and stale skill references.
`

const defaultIndexMD = `# Skill Wiki Index

_No Wiki articles created yet._
`

const defaultChangelogMD = `# Skill Wiki Changelog

`

// EnsureInitialized creates SCHEMA.md, index.md, and changelog.md if missing.
func EnsureInitialized(ctx context.Context, repo *storage.Repo) error {
	toWrite := make(map[string][]byte)
	if !repo.RepoFileExists("SCHEMA.md") {
		toWrite["SCHEMA.md"] = []byte(DefaultSchemaMD)
	}
	if !repo.RepoFileExists("index.md") {
		toWrite["index.md"] = []byte(defaultIndexMD)
	}
	if !repo.RepoFileExists("changelog.md") {
		toWrite["changelog.md"] = []byte(defaultChangelogMD)
	}
	if len(toWrite) == 0 {
		return nil
	}
	_, err := repo.WriteAndCommitFiles(ctx, toWrite, "wiki: initialize SCHEMA.md, index.md, and changelog.md")
	return err
}

// RenderArticleMarkdown formats a Wiki article with YAML frontmatter including source attribution.
func RenderArticleMarkdown(art store.WikiArticle, body string, refs []store.WikiSourceRef, rawPaths map[string]string) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "wiki_id: %q\n", art.ID)
	fmt.Fprintf(&b, "slug: %q\n", art.Slug)
	fmt.Fprintf(&b, "title: %q\n", art.Title)
	if art.Workspace != "" {
		fmt.Fprintf(&b, "workspace: %q\n", art.Workspace)
	}
	fmt.Fprintf(&b, "category: %q\n", art.Category)
	if len(art.Domains) > 0 {
		b.WriteString("domains:\n")
		for _, d := range art.Domains {
			fmt.Fprintf(&b, "  - %q\n", d)
		}
	}
	fmt.Fprintf(&b, "status: %q\n", art.Status)
	fmt.Fprintf(&b, "revision: %d\n", art.Revision)
	fmt.Fprintf(&b, "updated_at: %q\n", art.UpdatedAt.UTC().Format(time.RFC3339))
	b.WriteString("sources:\n")
	for _, ref := range refs {
		fmt.Fprintf(&b, "  - skill_id: %q\n", ref.SkillID)
		fmt.Fprintf(&b, "    version: %q\n", ref.SkillVersion)
		if rp, ok := rawPaths[ref.SkillID+":"+ref.SkillVersion]; ok && rp != "" {
			fmt.Fprintf(&b, "    raw_ref: %q\n", rp)
		}
		if ref.Note != "" {
			fmt.Fprintf(&b, "    note: %q\n", ref.Note)
		}
	}
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(body))
	b.WriteString("\n")
	return []byte(b.String())
}

// RenderIndexMD generates index.md grouped by category.
func RenderIndexMD(articles []store.WikiArticle) []byte {
	var b strings.Builder
	b.WriteString("# Skill Wiki Index\n\n")
	if len(articles) == 0 {
		b.WriteString("_No Wiki articles created yet._\n")
		return []byte(b.String())
	}

	byCat := make(map[string][]store.WikiArticle)
	for _, a := range articles {
		if a.Status == "archived" {
			continue
		}
		byCat[a.Category] = append(byCat[a.Category], a)
	}

	cats := make([]string, 0, len(byCat))
	for c := range byCat {
		cats = append(cats, c)
	}
	sort.Strings(cats)

	for _, c := range cats {
		fmt.Fprintf(&b, "## %s\n\n", c)
		for _, a := range byCat[c] {
			statusTag := ""
			if a.Status == "conflict_review" {
				statusTag = " [CONFLICT REVIEW]"
			}
			fmt.Fprintf(&b, "- [%s](%s)%s — %s (rev %d)\n", a.Title, a.StoragePath, statusTag, a.Summary, a.Revision)
		}
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// AppendChangelog prepends/appends a timestamped entry to changelog.md.
func AppendChangelog(existing []byte, entry string) []byte {
	ts := time.Now().UTC().Format(time.RFC3339)
	line := fmt.Sprintf("- **%s**: %s\n", ts, strings.TrimSpace(entry))
	base := string(existing)
	if base == "" {
		base = defaultChangelogMD
	}
	if !strings.HasSuffix(base, "\n") {
		base += "\n"
	}
	return []byte(base + line)
}

var wikiLinkPattern = regexp.MustCompile(`wiki://([a-z0-9-]+)|\[\[([a-z0-9-]+)\]\]`)

// ExtractWikiLinks finds wiki://<slug> and [[slug]] references inside Markdown content.
func ExtractWikiLinks(content string) []string {
	matches := wikiLinkPattern.FindAllStringSubmatch(content, -1)
	seen := make(map[string]struct{})
	var out []string
	for _, m := range matches {
		slug := m[1]
		if slug == "" {
			slug = m[2]
		}
		slug = security.Slugify(slug)
		if _, ok := seen[slug]; !ok {
			seen[slug] = struct{}{}
			out = append(out, slug)
		}
	}
	return out
}
