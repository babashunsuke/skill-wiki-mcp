package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
)

// SyncResult reports a system-graph sync.
type SyncResult struct {
	Workspace     string `json:"workspace"`
	Entities      int    `json:"entities"`
	Facts         int    `json:"facts"`
	Removed       int    `json:"removed_entities"`
	RemovedFacts  int    `json:"removed_facts"`
	InferredFacts int    `json:"inferred_facts"`
}

// skillClass maps a skill type to an ontology class.
func skillClass(skillType string) string {
	switch skillType {
	case TypePolicy:
		return "swo:Policy"
	case TypePrerequisite:
		return "swo:Prerequisite"
	case TypeWorkflow:
		return "swo:Workflow"
	}
	return "swo:Skill"
}

var skillRelationProperty = map[string]string{
	RelDependsOn:     "swo:dependsOn",
	RelRelated:       "swo:relatedTo",
	RelConflictsWith: "swo:conflictsWith",
	RelSupersedes:    "swo:supersedes",
}

func isPattern(s string) bool { return s == "" || s == "*" || strings.HasSuffix(s, "*") }

// SyncSystemGraph mirrors existing records (projects, skills, skill relations,
// tool bindings, wiki articles and their sources, experiences) into the
// knowledge graph of each workspace ("" = all workspaces). System entities and
// facts are derived data: they are rebuilt here and never edited by agents.
// Visibility follows the source records (project-scoped skills stay project-scoped).
func (s *Store) SyncSystemGraph(ctx context.Context, workspace string) ([]SyncResult, error) {
	s.graphSyncMu.Lock()
	defer s.graphSyncMu.Unlock()
	var workspaces []string
	if workspace != "" {
		workspaces = []string{workspace}
	} else {
		rows, err := s.db.QueryContext(ctx, `SELECT name FROM workspaces ORDER BY name`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var w string
			if err := rows.Scan(&w); err != nil {
				rows.Close()
				return nil, err
			}
			workspaces = append(workspaces, w)
		}
		rows.Close()
	}
	return s.syncWorkspacesLocked(ctx, workspaces)
}

// syncWorkspacesLocked rebuilds the system graph of each workspace and clears
// its change mark (migration 005) unless a change arrived during the sync.
// The caller holds graphSyncMu.
func (s *Store) syncWorkspacesLocked(ctx context.Context, workspaces []string) ([]SyncResult, error) {
	var out []SyncResult
	for _, ws := range workspaces {
		var gen int64
		if err := s.db.QueryRowContext(ctx, `SELECT gen FROM graph_sync_dirty WHERE workspace = ?`, ws).Scan(&gen); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		r, err := s.syncWorkspace(ctx, ws)
		if err != nil {
			return out, err
		}
		n, err := s.RunInference(ctx, ws, ontology.RuleReasoner{})
		if err != nil {
			return out, err
		}
		r.InferredFacts = n
		out = append(out, *r)
		if _, err := s.db.ExecContext(ctx, `DELETE FROM graph_sync_dirty WHERE workspace = ? AND gen = ?`, ws, gen); err != nil {
			return out, err
		}
	}
	return out, nil
}

// refreshForRead refreshes changed workspaces before a graph read. A failed
// refresh does not fail the read: the previous graph is served, the failure is
// logged, and the change mark stays so the next read retries.
func (s *Store) refreshForRead(ctx context.Context, workspace string) {
	if err := s.RefreshSystemGraph(ctx, workspace); err != nil && ctx.Err() == nil {
		slog.Warn("refresh system graph; serving the previous graph", "workspace", workspace, "error", err)
	}
}

// RefreshSystemGraph rebuilds the system graph of workspaces whose source
// records changed since their last sync ("" = any workspace). Graph reads call
// it first, so a skill, wiki article, or experience written a moment ago is
// already in the graph. It is a single indexed lookup when nothing changed.
func (s *Store) RefreshSystemGraph(ctx context.Context, workspace string) error {
	dirty := func() ([]string, error) {
		q, args := `SELECT workspace FROM graph_sync_dirty ORDER BY workspace`, []any{}
		if workspace != "" {
			q, args = `SELECT workspace FROM graph_sync_dirty WHERE workspace = ?`, []any{workspace}
		}
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var w string
			if err := rows.Scan(&w); err != nil {
				return nil, err
			}
			out = append(out, w)
		}
		return out, rows.Err()
	}
	wss, err := dirty()
	if err != nil || len(wss) == 0 {
		return err
	}
	s.graphSyncMu.Lock()
	defer s.graphSyncMu.Unlock()
	// Another caller may have synced while this one waited for the lock.
	if wss, err = dirty(); err != nil || len(wss) == 0 {
		return err
	}
	_, err = s.syncWorkspacesLocked(ctx, wss)
	return err
}

type sysFact struct {
	s, p, o                string
	srcKind, srcID, srcVer string
}

func (s *Store) syncWorkspace(ctx context.Context, ws string) (*SyncResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	ents := map[string]*GraphEntity{} // key -> entity
	var facts []sysFact
	addEnt := func(key, class, label, project, desc, refKind, refID string) string {
		if _, ok := ents[key]; !ok {
			ents[key] = &GraphEntity{ID: EntityID(ws, key), Workspace: ws, Project: project, Key: key, Class: class, Label: label, Description: desc,
				Status: GraphApproved, Origin: "system", RefKind: refKind, RefID: refID, CreatedBy: "system", CreatedAt: now, UpdatedAt: now}
		}
		return EntityID(ws, key)
	}

	// Projects.
	rows, err := tx.QueryContext(ctx, `SELECT name FROM projects WHERE workspace = ?`, ws)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		addEnt("project/"+name, "swo:Project", name, name, "", "project", name)
	}
	rows.Close()

	// Skills.
	skillEnt := map[string]string{}
	skillType := map[string]string{}
	skillVer := map[string]string{}
	rows, err = tx.QueryContext(ctx, `SELECT id, project, name, slug, description, skill_type, active_version FROM skills WHERE workspace = ?`, ws)
	if err != nil {
		return nil, err
	}
	type skillRow struct{ id, project, name, slug, desc, typ, ver string }
	var skills []skillRow
	for rows.Next() {
		var r skillRow
		if err := rows.Scan(&r.id, &r.project, &r.name, &r.slug, &r.desc, &r.typ, &r.ver); err != nil {
			rows.Close()
			return nil, err
		}
		skills = append(skills, r)
	}
	rows.Close()
	for _, r := range skills {
		label := r.name
		if label == "" {
			label = r.slug
		}
		id := addEnt("skill/"+r.id, skillClass(r.typ), label, r.project, r.desc, "skill", r.id)
		skillEnt[r.id], skillType[r.id], skillVer[r.id] = id, r.typ, r.ver
		pid := addEnt("project/"+r.project, "swo:Project", r.project, r.project, "", "project", r.project)
		facts = append(facts, sysFact{id, "dcterms:isPartOf", pid, "skill", r.id, r.ver})
	}

	// Skill relations (only within the workspace).
	rows, err = tx.QueryContext(ctx, `SELECT r.skill_id, r.target_skill_id, r.relation FROM skill_relations r JOIN skills s ON s.id = r.skill_id WHERE s.workspace = ?`, ws)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a, b, rel string
		if err := rows.Scan(&a, &b, &rel); err != nil {
			rows.Close()
			return nil, err
		}
		if p, ok := skillRelationProperty[rel]; ok && skillEnt[a] != "" && skillEnt[b] != "" {
			facts = append(facts, sysFact{skillEnt[a], p, skillEnt[b], "skill", a, skillVer[a]})
		}
	}
	rows.Close()

	// Tool bindings with a concrete server (and tool).
	rows, err = tx.QueryContext(ctx, `SELECT b.skill_id, b.server, b.tool FROM tool_bindings b JOIN skills s ON s.id = b.skill_id WHERE s.workspace = ?`, ws)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sk, server, tool string
		if err := rows.Scan(&sk, &server, &tool); err != nil {
			rows.Close()
			return nil, err
		}
		if isPattern(server) || skillEnt[sk] == "" {
			continue
		}
		target := addEnt("mcp-server/"+server, "swo:MCPServer", server, "", "", "mcp_server", server)
		if !isPattern(tool) {
			tid := addEnt("mcp-tool/"+server+"/"+tool, "swo:MCPTool", tool, "", "", "mcp_tool", server+"/"+tool)
			facts = append(facts, sysFact{tid, "dcterms:isPartOf", target, "skill", sk, skillVer[sk]})
			target = tid
		}
		switch skillType[sk] {
		case TypePolicy:
			facts = append(facts, sysFact{target, "swo:governedBy", skillEnt[sk], "skill", sk, skillVer[sk]})
		case TypePrerequisite:
			facts = append(facts, sysFact{target, "swo:requiresBefore", skillEnt[sk], "skill", sk, skillVer[sk]})
		default:
			facts = append(facts, sysFact{skillEnt[sk], "swo:relatedTo", target, "skill", sk, skillVer[sk]})
		}
	}
	rows.Close()

	// Wiki articles, their skill sources, and links.
	wikiEnt := map[string]string{}
	wikiBySlug := map[string]string{}
	rows, err = tx.QueryContext(ctx, `SELECT id, slug, title, summary, revision FROM wiki_articles WHERE workspace = ? AND status = 'active'`, ws)
	if err != nil {
		return nil, err
	}
	wikiRev := map[string]string{}
	for rows.Next() {
		var id, slug, title, summary string
		var rev int
		if err := rows.Scan(&id, &slug, &title, &summary, &rev); err != nil {
			rows.Close()
			return nil, err
		}
		wikiEnt[id] = addEnt("wiki/"+slug, "swo:WikiArticle", title, "", summary, "wiki", slug)
		wikiBySlug[slug] = wikiEnt[id]
		wikiRev[id] = strconv.Itoa(rev)
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, `SELECT DISTINCT wiki_id, skill_id FROM wiki_sources WHERE skill_id IS NOT NULL AND skill_id != ''`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var w, sk string
		if err := rows.Scan(&w, &sk); err != nil {
			rows.Close()
			return nil, err
		}
		if wikiEnt[w] != "" && skillEnt[sk] != "" {
			facts = append(facts, sysFact{wikiEnt[w], "prov:wasDerivedFrom", skillEnt[sk], "wiki", w, wikiRev[w]})
		}
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, `SELECT from_wiki_id, to_wiki_id FROM wiki_links`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return nil, err
		}
		if wikiEnt[a] != "" && wikiEnt[b] != "" && a != b {
			facts = append(facts, sysFact{wikiEnt[a], "swo:relatedTo", wikiEnt[b], "wiki", a, wikiRev[a]})
		}
	}
	rows.Close()

	// Experiences (not rejected).
	rows, err = tx.QueryContext(ctx, `SELECT id, project, title, summary, related_skill_ids_json, related_wiki_slugs_json FROM experiences WHERE workspace = ? AND status != 'rejected'`, ws)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, project, title, summary, sks, wks string
		if err := rows.Scan(&id, &project, &title, &summary, &sks, &wks); err != nil {
			rows.Close()
			return nil, err
		}
		eid := addEnt("experience/"+id, "swo:Experience", title, project, summary, "experience", id)
		var skillIDs, slugs []string
		_ = json.Unmarshal([]byte(sks), &skillIDs)
		_ = json.Unmarshal([]byte(wks), &slugs)
		for _, sk := range skillIDs {
			if skillEnt[sk] != "" {
				facts = append(facts, sysFact{eid, "swo:about", skillEnt[sk], "experience", id, ""})
			}
		}
		for _, sl := range slugs {
			if wikiBySlug[sl] != "" {
				facts = append(facts, sysFact{eid, "swo:about", wikiBySlug[sl], "experience", id, ""})
			}
		}
	}
	rows.Close()

	res := &SyncResult{Workspace: ws}
	// Upsert entities; keep merged/rejected status decided by reviewers.
	for _, e := range ents {
		if _, err := tx.ExecContext(ctx, `INSERT INTO graph_entities (`+entityCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(workspace, key) DO UPDATE SET project = excluded.project, class_id = excluded.class_id, label = excluded.label,
			  description = excluded.description, origin = 'system', ref_kind = excluded.ref_kind, ref_id = excluded.ref_id,
			  -- Advance updated_at only when a mirrored value changes, and never
			  -- move it back: it is the optimistic-lock token of graph_update_entity.
			  updated_at = CASE WHEN graph_entities.project IS NOT excluded.project OR graph_entities.class_id IS NOT excluded.class_id
			      OR graph_entities.label IS NOT excluded.label OR graph_entities.description IS NOT excluded.description
			      OR graph_entities.ref_kind IS NOT excluded.ref_kind OR graph_entities.ref_id IS NOT excluded.ref_id
			    THEN MAX(graph_entities.updated_at, excluded.updated_at) ELSE graph_entities.updated_at END,
			  status = CASE WHEN graph_entities.status IN ('merged') THEN graph_entities.status ELSE 'approved' END`,
			e.ID, e.Workspace, e.Project, e.Key, e.Class, e.Label, e.LabelJA, e.Description, e.Status, "", e.Origin, e.RefKind, e.RefID, "", e.CreatedBy, e.CreatedAt, e.UpdatedAt); err != nil {
			return nil, err
		}
		res.Entities++
	}
	// Remove system entities whose source record is gone.
	rows, err = tx.QueryContext(ctx, `SELECT key FROM graph_entities WHERE workspace = ? AND origin = 'system'`, ws)
	if err != nil {
		return nil, err
	}
	var stale []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return nil, err
		}
		if ents[k] == nil {
			stale = append(stale, k)
		}
	}
	rows.Close()
	for _, k := range stale {
		if _, err := tx.ExecContext(ctx, `DELETE FROM graph_entities WHERE workspace = ? AND key = ?`, ws, k); err != nil {
			return nil, err
		}
		res.Removed++
	}
	// Merged system entities point their facts at the merge target.
	mergedInto := map[string]string{}
	rows, err = tx.QueryContext(ctx, `SELECT id, merged_into FROM graph_entities WHERE workspace = ? AND status = 'merged'`, ws)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return nil, err
		}
		mergedInto[a] = b
	}
	rows.Close()
	follow := func(id string) string {
		for range 5 {
			if t, ok := mergedInto[id]; ok && t != "" {
				id = t
				continue
			}
			break
		}
		return id
	}
	want := map[string]bool{}
	for _, f := range facts {
		subj, obj := follow(f.s), follow(f.o)
		if subj == obj {
			continue
		}
		id := "sys-" + shortHash(ws, subj, f.p, obj)
		if want[id] {
			continue
		}
		want[id] = true
		gf := &GraphFact{ID: id, Workspace: ws, Subject: subj, Predicate: f.p, Object: obj, Status: GraphApproved, Verification: "verified",
			Provenance: Provenance{SourceKind: f.srcKind, SourceID: f.srcID, SourceVersion: f.srcVer}, CreatedBy: "system", CreatedAt: now}
		if _, err := tx.ExecContext(ctx, `DELETE FROM graph_facts WHERE id = ?`, id); err != nil {
			return nil, err
		}
		if err := insertFactTx(ctx, tx, gf); err != nil {
			return nil, err
		}
		res.Facts++
	}
	rows, err = tx.QueryContext(ctx, `SELECT id FROM graph_facts WHERE workspace = ? AND id LIKE 'sys-%'`, ws)
	if err != nil {
		return nil, err
	}
	var staleFacts []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if !want[id] {
			staleFacts = append(staleFacts, id)
		}
	}
	rows.Close()
	for _, id := range staleFacts {
		if _, err := tx.ExecContext(ctx, `DELETE FROM graph_facts WHERE id = ?`, id); err != nil {
			return nil, err
		}
		res.RemovedFacts++
	}
	return res, tx.Commit()
}
