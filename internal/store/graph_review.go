package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// ReviewScope is a workspace/project pair on which a reviewer needs the
// reviewer capability. Project "" means workspace-wide.
type ReviewScope struct {
	Workspace string
	Project   string
}

// ReviewScopes returns every scope a graph review touches, so that a
// reviewer limited to some projects cannot approve, reject, or rewrite facts
// about entities in other projects of the same workspace. It covers the
// subject and object of each fact (approving a fact also approves them), the
// entities being reviewed and the other ends of their pending facts
// (rejecting an entity rejects those facts), and the entities named by an
// instance proposal (merge_entities rewrites facts of every source).
// Unknown entities are reported as ErrNotFound.
func (s *Store) ReviewScopes(ctx context.Context, factIDs, entityIDs []string, proposal *OntoProposal) ([]ReviewScope, error) {
	set := map[ReviewScope]bool{}
	addEntity := func(id string) error {
		var ws, project string
		err := s.db.QueryRowContext(ctx, `SELECT workspace, project FROM graph_entities WHERE id = ?`, id).Scan(&ws, &project)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("entity %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return err
		}
		set[ReviewScope{ws, project}] = true
		return nil
	}
	for _, id := range factIDs {
		var ws, subj, obj string
		err := s.db.QueryRowContext(ctx, `SELECT workspace, subject_id, COALESCE(object_id, '') FROM graph_facts WHERE id = ?`, id).Scan(&ws, &subj, &obj)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("fact %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return nil, err
		}
		set[ReviewScope{ws, ""}] = true
		for _, e := range []string{subj, obj} {
			if e == "" {
				continue
			}
			if err := addEntity(e); err != nil {
				return nil, err
			}
		}
	}
	for _, id := range entityIDs {
		if err := addEntity(id); err != nil {
			return nil, err
		}
		rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT CASE WHEN subject_id = ? THEN COALESCE(object_id, '') ELSE subject_id END
			FROM graph_facts WHERE (subject_id = ? OR object_id = ?) AND status = 'proposed'`, id, id, id)
		if err != nil {
			return nil, err
		}
		var others []string
		for rows.Next() {
			var o string
			if err := rows.Scan(&o); err != nil {
				rows.Close()
				return nil, err
			}
			if o != "" {
				others = append(others, o)
			}
		}
		rows.Close()
		for _, o := range others {
			if err := addEntity(o); err != nil {
				return nil, err
			}
		}
	}
	if proposal != nil {
		var ids []string
		switch proposal.Kind {
		case PropMergeEntities:
			var m MergeChange
			if err := json.Unmarshal(proposal.Payload, &m); err != nil {
				return nil, err
			}
			ids = append([]string{m.Target}, m.Sources...)
		case PropAddSynonym:
			var sy SynonymChange
			if err := json.Unmarshal(proposal.Payload, &sy); err != nil {
				return nil, err
			}
			ids = []string{sy.Entity}
		}
		for _, id := range ids {
			if id == "" {
				continue
			}
			if err := addEntity(id); err != nil {
				return nil, err
			}
		}
	}
	out := make([]ReviewScope, 0, len(set))
	for sc := range set {
		out = append(out, sc)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Workspace != out[j].Workspace {
			return out[i].Workspace < out[j].Workspace
		}
		return out[i].Project < out[j].Project
	})
	return out, nil
}
