package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
)

// CreateEntityResult is returned by CreateEntity.
type CreateEntityResult struct {
	Entity     *GraphEntity `json:"entity"`
	Created    bool         `json:"created"`
	Candidates []string     `json:"possible_duplicates,omitempty"`
	Warnings   []string     `json:"warnings,omitempty"`
}

// CreateEntity registers an entity without facts, as a proposal. It resolves
// ref exactly like ProposeFacts: an existing entity with the same label or
// alias and a compatible class is returned instead of a duplicate (Created
// false; given aliases are added to it).
func (s *Store) CreateEntity(ctx context.Context, workspace string, ref EntityRef, creator string, acl *ACL) (*CreateEntityResult, error) {
	if ref.ID != "" {
		return nil, errors.New("id is assigned by the server; omit it")
	}
	if strings.TrimSpace(ref.Label) == "" || ref.Class == "" {
		return nil, errors.New("label and class are required")
	}
	s.refreshForRead(ctx, workspace)
	schema, err := s.LoadSchema(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	e, r, warns, err := s.resolveEntityTx(ctx, tx, schema, workspace, ref, creator, "agent", acl, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if !r.Created {
		warns = append(warns, fmt.Sprintf("an entity with this label already exists: %s; reuse it", e.ID))
	}
	got, err := s.GetEntity(ctx, e.ID, acl)
	if err != nil {
		return nil, err
	}
	return &CreateEntityResult{Entity: got, Created: r.Created, Candidates: r.Candidates, Warnings: warns}, nil
}

// EntityUpdate changes an entity. Nil fields are kept.
type EntityUpdate struct {
	Label         *string  `json:"label,omitempty" jsonschema:"New name"`
	LabelJA       *string  `json:"label_ja,omitempty" jsonschema:"New Japanese name (empty string clears it)"`
	Description   *string  `json:"description,omitempty" jsonschema:"New description"`
	Class         *string  `json:"class,omitempty" jsonschema:"New class, e.g. swo:Framework; refused if existing facts would break"`
	AddAliases    []string `json:"add_aliases,omitempty" jsonschema:"Synonyms to add"`
	RemoveAliases []string `json:"remove_aliases,omitempty" jsonschema:"Synonyms to remove"`
	// KeepOldLabel adds the previous label as an alias when the label changes
	// (default true), so searches with the old name still find the entity.
	KeepOldLabel *bool `json:"keep_old_label,omitempty" jsonschema:"Keep the previous label as an alias (default true)"`
	// IfUpdatedAt rejects the update with ErrConflict when the entity was
	// changed after this time (optimistic locking).
	IfUpdatedAt *time.Time `json:"if_updated_at,omitempty" jsonschema:"The entity updated_at you read; refuses the edit if it changed since (optimistic lock)"`
}

// UpdateEntityResult is returned by UpdateEntity.
type UpdateEntityResult struct {
	Entity   *GraphEntity `json:"entity"`
	Changed  []string     `json:"changed"`
	Warnings []string     `json:"warnings,omitempty"`
}

// ErrEntityChange explains why an entity update was refused.
type ErrEntityChange struct{ Reasons []string }

func (e *ErrEntityChange) Error() string {
	return "entity update refused: " + strings.Join(e.Reasons, "; ")
}

// UpdateEntity edits an entity visible through acl. The entity ID (and key)
// never changes. System entities mirror skills, wiki articles, projects, and
// experiences: their label, description, and class come from the source
// record, so only their aliases can be changed here. A class change is
// refused when an existing fact about the entity would violate the new
// class's domain or range.
func (s *Store) UpdateEntity(ctx context.Context, id string, u EntityUpdate, editor string, acl *ACL) (*UpdateEntityResult, error) {
	ws, _, _ := strings.Cut(id, ":")
	s.refreshForRead(ctx, ws)
	schema, err := s.LoadSchema(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	e, err := scanEntity(tx.QueryRowContext(ctx, `SELECT `+entityCols+` FROM graph_entities WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !acl.Allows(e.Workspace, e.Project)) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	switch e.Status {
	case GraphMerged:
		return nil, fmt.Errorf("%w: entity %s was merged into %s; edit that entity", ErrConflict, e.ID, e.MergedInto)
	case GraphRejected:
		return nil, fmt.Errorf("%w: entity %s was rejected", ErrConflict, e.ID)
	}
	if u.IfUpdatedAt != nil && e.UpdatedAt.After(*u.IfUpdatedAt) {
		return nil, fmt.Errorf("%w: entity %s was updated at %s; read it again", ErrConflict, e.ID, e.UpdatedAt.Format(time.RFC3339Nano))
	}
	trim := func(p *string) *string {
		if p == nil {
			return nil
		}
		v := strings.TrimSpace(*p)
		return &v
	}
	u.Label, u.LabelJA, u.Class = trim(u.Label), trim(u.LabelJA), trim(u.Class)
	if u.Description != nil {
		// Browsers submit textarea newlines as CRLF; store LF so an unchanged
		// description compares equal.
		v := strings.TrimSpace(strings.ReplaceAll(*u.Description, "\r\n", "\n"))
		u.Description = &v
	}
	if u.Label != nil && *u.Label == e.Label {
		u.Label = nil
	}
	if u.LabelJA != nil && *u.LabelJA == e.LabelJA {
		u.LabelJA = nil
	}
	if u.Description != nil && *u.Description == e.Description {
		u.Description = nil
	}
	if u.Class != nil && *u.Class == e.Class {
		u.Class = nil
	}
	if e.Origin == "system" && (u.Label != nil || u.LabelJA != nil || u.Description != nil || u.Class != nil) {
		return nil, &ErrEntityChange{Reasons: []string{fmt.Sprintf("%s mirrors a %s record: change the label, description, or type there (aliases can be edited here)", e.ID, e.RefKind)}}
	}
	var reasons, warns, changed []string
	if u.Label != nil && *u.Label == "" {
		reasons = append(reasons, "label must not be empty")
	}
	if u.Class != nil {
		cl, ok := schema.Classes[*u.Class]
		switch {
		case !ok:
			reasons = append(reasons, fmt.Sprintf("unknown class %s (ontology_list_classes)", *u.Class))
		case cl.Status == ontology.StatusDeprecated:
			reasons = append(reasons, fmt.Sprintf("class %s is deprecated (use %s)", *u.Class, cl.ReplacedBy))
		default:
			issues, err := classChangeIssuesTx(ctx, tx, schema, e, *u.Class)
			if err != nil {
				return nil, err
			}
			reasons = append(reasons, issues...)
		}
	}
	if len(reasons) > 0 {
		return nil, &ErrEntityChange{Reasons: reasons}
	}

	now := time.Now().UTC()
	set, args := []string{}, []any{}
	if u.Label != nil {
		set, args = append(set, "label = ?"), append(args, *u.Label)
		changed = append(changed, "label")
		if u.KeepOldLabel == nil || *u.KeepOldLabel {
			u.AddAliases = append(u.AddAliases, e.Label)
		}
	}
	if u.LabelJA != nil {
		set, args = append(set, "label_ja = ?"), append(args, *u.LabelJA)
		changed = append(changed, "label_ja")
		if *u.LabelJA != "" {
			u.AddAliases = append(u.AddAliases, *u.LabelJA)
		}
	}
	if u.Description != nil {
		set, args = append(set, "description = ?"), append(args, *u.Description)
		changed = append(changed, "description")
	}
	if u.Class != nil {
		set, args = append(set, "class_id = ?"), append(args, *u.Class)
		changed = append(changed, "class")
	}
	for _, a := range u.RemoveAliases {
		n := NormalizeLabel(a)
		if n == "" {
			continue
		}
		if u.Label != nil && NormalizeLabel(*u.Label) == n {
			continue
		}
		r, err := tx.ExecContext(ctx, `DELETE FROM graph_entity_aliases WHERE entity_id = ? AND alias_norm = ?`, e.ID, n)
		if err != nil {
			return nil, err
		}
		if k, _ := r.RowsAffected(); k > 0 && !slices.Contains(changed, "aliases") {
			changed = append(changed, "aliases")
		}
	}
	var adds []string
	for _, a := range u.AddAliases {
		if n := NormalizeLabel(a); n != "" && !slices.ContainsFunc(u.RemoveAliases, func(r string) bool { return NormalizeLabel(r) == n }) {
			adds = append(adds, a)
		}
	}
	if len(adds) > 0 {
		var before int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM graph_entity_aliases WHERE entity_id = ?`, e.ID).Scan(&before); err != nil {
			return nil, err
		}
		if err := addAliasesTx(ctx, tx, e.ID, adds); err != nil {
			return nil, err
		}
		var after int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM graph_entity_aliases WHERE entity_id = ?`, e.ID).Scan(&after); err != nil {
			return nil, err
		}
		if after != before && !slices.Contains(changed, "aliases") {
			changed = append(changed, "aliases")
		}
	}
	if len(changed) == 0 {
		return &UpdateEntityResult{Entity: e, Changed: []string{}, Warnings: []string{"nothing changed"}}, nil
	}
	set, args = append(set, "updated_at = ?"), append(args, now)
	args = append(args, e.ID)
	if _, err := tx.ExecContext(ctx, `UPDATE graph_entities SET `+strings.Join(set, ", ")+` WHERE id = ?`, args...); err != nil {
		return nil, err
	}

	// Other visible entities now sharing a name with a compatible class are
	// probably duplicates: suggest a merge instead of failing.
	names := adds
	if u.Label != nil {
		names = append(names, *u.Label)
	}
	if len(names) > 0 {
		matches, err := findByLabelTx(ctx, tx, e.Workspace, names)
		if err != nil {
			return nil, err
		}
		class := e.Class
		if u.Class != nil {
			class = *u.Class
		}
		for _, m := range matches {
			if m.ID != e.ID && acl.Allows(m.Workspace, m.Project) && (schema.IsSubClassOf(m.Class, class) || schema.IsSubClassOf(class, m.Class)) {
				warns = append(warns, fmt.Sprintf("%s (%s) has the same name; if it is the same thing, propose merge_entities", m.ID, m.Class))
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	got, err := s.GetEntity(ctx, e.ID, acl)
	if err != nil {
		return nil, err
	}
	return &UpdateEntityResult{Entity: got, Changed: changed, Warnings: warns}, nil
}

// classChangeIssuesTx validates the explicit (proposed or approved) facts
// about e with its current class and with newClass, and returns only the
// domain/range errors that newClass introduces. Violations that already
// exist (e.g. after the ontology narrowed a range) do not block the change.
func classChangeIssuesTx(ctx context.Context, tx *sql.Tx, schema *ontology.Schema, e *GraphEntity, newClass string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, subject_id, predicate_id, COALESCE(object_id, ''), object_literal IS NOT NULL, status FROM graph_facts
		WHERE (subject_id = ? OR object_id = ?) AND inferred = 0 AND status IN ('proposed','approved')`, e.ID, e.ID)
	if err != nil {
		return nil, err
	}
	var facts []ontology.Fact
	ids := map[string]bool{e.ID: true}
	for rows.Next() {
		var f ontology.Fact
		if err := rows.Scan(&f.ID, &f.Subject, &f.Predicate, &f.Object, &f.IsLiteral, &f.Status); err != nil {
			rows.Close()
			return nil, err
		}
		facts = append(facts, f)
		ids[f.Subject] = true
		if f.Object != "" {
			ids[f.Object] = true
		}
	}
	rows.Close()
	if len(facts) == 0 {
		return nil, nil
	}
	ents := map[string]ontology.Entity{}
	for id := range ids {
		var class, label, status string
		if err := tx.QueryRowContext(ctx, `SELECT class_id, label, status FROM graph_entities WHERE id = ?`, id).Scan(&class, &label, &status); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return nil, err
		}
		ents[id] = ontology.Entity{ID: id, Class: class, Label: label, Status: status}
	}
	// Key without the message: it names the class, which is what changes.
	key := func(is ontology.Issue) string { return is.FactID + "\x00" + is.Code + "\x00" + is.EntityID }
	before := map[string]bool{}
	for _, is := range ontology.ValidateFacts(schema, ents, facts) {
		before[key(is)] = true
	}
	cur := ents[e.ID]
	cur.Class = newClass
	ents[e.ID] = cur
	var out []string
	for _, is := range ontology.ValidateFacts(schema, ents, facts) {
		if is.Severity != "error" || (is.Code != "domain_violation" && is.Code != "range_violation") || before[key(is)] {
			continue
		}
		msg := fmt.Sprintf("fact %s: %s", is.FactID, is.Message)
		if is.Suggestion != "" {
			msg += " (" + is.Suggestion + ")"
		}
		out = append(out, msg)
	}
	return out, nil
}
