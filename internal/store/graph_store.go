package store

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
	"github.com/google/uuid"
)

// Entity and fact statuses.
const (
	GraphProposed  = "proposed"
	GraphApproved  = "approved"
	GraphRejected  = "rejected"
	GraphMerged    = "merged"
	GraphRetracted = "retracted"
)

// GraphEntity is an instance in a workspace's knowledge graph.
type GraphEntity struct {
	ID          string    `json:"id"`
	Workspace   string    `json:"workspace"`
	Project     string    `json:"project,omitempty"`
	Key         string    `json:"key"`
	Class       string    `json:"class"`
	Label       string    `json:"label"`
	LabelJA     string    `json:"label_ja,omitempty"`
	Description string    `json:"description,omitempty"`
	Aliases     []string  `json:"aliases,omitempty"`
	Status      string    `json:"status"`
	MergedInto  string    `json:"merged_into,omitempty"`
	Origin      string    `json:"origin"`
	RefKind     string    `json:"ref_kind,omitempty"`
	RefID       string    `json:"ref_id,omitempty"`
	SameAs      string    `json:"same_as,omitempty"`
	CreatedBy   string    `json:"created_by,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Provenance describes where a fact comes from and under which conditions it holds.
type Provenance struct {
	SourceKind       string            `json:"source_kind,omitempty"` // system | skill | wiki | experience | import | agent | inference
	SourceID         string            `json:"source_id,omitempty"`
	SourceVersion    string            `json:"source_version,omitempty"`
	Evidence         string            `json:"evidence,omitempty"`
	Conditions       map[string]string `json:"conditions,omitempty"`
	SoftwareVersions []string          `json:"software_versions,omitempty"`
	Hardware         []string          `json:"hardware,omitempty"`
	ValidFrom        *time.Time        `json:"valid_from,omitempty"`
	ValidTo          *time.Time        `json:"valid_to,omitempty"`
}

// GraphFact is a subject-predicate-object statement with provenance.
type GraphFact struct {
	ID              string   `json:"id"`
	Workspace       string   `json:"workspace"`
	Subject         string   `json:"subject"`
	Predicate       string   `json:"predicate"`
	Object          string   `json:"object,omitempty"`
	Literal         *string  `json:"literal,omitempty"`
	LiteralLang     string   `json:"literal_lang,omitempty"`
	LiteralDatatype string   `json:"literal_datatype,omitempty"`
	Status          string   `json:"status"`
	Verification    string   `json:"verification"`
	Inferred        bool     `json:"inferred"`
	Rule            string   `json:"rule,omitempty"`
	Justification   []string `json:"justification,omitempty"`
	Provenance
	CreatedBy  string     `json:"created_by,omitempty"`
	ProposalID string     `json:"proposal_id,omitempty"`
	ReviewedBy string     `json:"reviewed_by,omitempty"`
	ReviewedAt *time.Time `json:"reviewed_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// Expired reports whether the fact's validity period has ended (or not begun) at t.
func (f *GraphFact) Expired(t time.Time) bool {
	return (f.ValidTo != nil && t.After(*f.ValidTo)) || (f.ValidFrom != nil && t.Before(*f.ValidFrom))
}

const entityCols = `id, workspace, project, key, class_id, label, label_ja, description, status, merged_into, origin, ref_kind, ref_id, same_as, created_by, created_at, updated_at`

func scanEntity(r rowScanner) (*GraphEntity, error) {
	var e GraphEntity
	err := r.Scan(&e.ID, &e.Workspace, &e.Project, &e.Key, &e.Class, &e.Label, &e.LabelJA, &e.Description, &e.Status, &e.MergedInto, &e.Origin, &e.RefKind, &e.RefID, &e.SameAs, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt)
	return &e, err
}

const factCols = `id, workspace, subject_id, predicate_id, object_id, object_literal, literal_lang, literal_datatype, status, verification, inferred, rule, justification_json,
	source_kind, source_id, source_version, evidence, conditions_json, software_versions_json, hardware_json, valid_from, valid_to, created_by, proposal_id, reviewed_by, reviewed_at, created_at`

func scanFact(r rowScanner) (*GraphFact, error) {
	var f GraphFact
	var obj, lit sql.NullString
	var inferred int
	var just, cond, sw, hw string
	var vf, vt, ra sql.NullTime
	if err := r.Scan(&f.ID, &f.Workspace, &f.Subject, &f.Predicate, &obj, &lit, &f.LiteralLang, &f.LiteralDatatype, &f.Status, &f.Verification, &inferred, &f.Rule, &just,
		&f.SourceKind, &f.SourceID, &f.SourceVersion, &f.Evidence, &cond, &sw, &hw, &vf, &vt, &f.CreatedBy, &f.ProposalID, &f.ReviewedBy, &ra, &f.CreatedAt); err != nil {
		return nil, err
	}
	f.Object = obj.String
	if lit.Valid {
		v := lit.String
		f.Literal = &v
	}
	f.Inferred = inferred == 1
	_ = json.Unmarshal([]byte(just), &f.Justification)
	_ = json.Unmarshal([]byte(cond), &f.Conditions)
	_ = json.Unmarshal([]byte(sw), &f.SoftwareVersions)
	_ = json.Unmarshal([]byte(hw), &f.Hardware)
	f.ValidFrom, f.ValidTo, f.ReviewedAt = nullTimePtr(vf), nullTimePtr(vt), nullTimePtr(ra)
	return &f, nil
}

func jsonOr(v any, empty string) string {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return empty
	}
	return string(b)
}

func insertFactTx(ctx context.Context, tx dbtx, f *GraphFact) error {
	var obj, lit any
	if f.Object != "" {
		obj = f.Object
	}
	if f.Literal != nil {
		lit = *f.Literal
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO graph_facts (`+strings.ReplaceAll(factCols, "\n\t", " ")+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		f.ID, f.Workspace, f.Subject, f.Predicate, obj, lit, f.LiteralLang, f.LiteralDatatype, f.Status, f.Verification, boolInt(f.Inferred), f.Rule, jsonOr(f.Justification, "[]"),
		f.SourceKind, f.SourceID, f.SourceVersion, f.Evidence, jsonOr(f.Conditions, "{}"), jsonOr(f.SoftwareVersions, "[]"), jsonOr(f.Hardware, "[]"),
		f.ValidFrom, f.ValidTo, f.CreatedBy, f.ProposalID, f.ReviewedBy, f.ReviewedAt, f.CreatedAt)
	return err
}

// EntityID builds the stable ID of an entity.
func EntityID(workspace, key string) string { return workspace + ":" + key }

// slugify keeps letters and digits (any script) and joins the rest with '-'.
func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-.")
	if len([]rune(out)) > 80 {
		out = string([]rune(out)[:80])
	}
	if out == "" {
		out = uuid.NewString()[:8]
	}
	return out
}

func classLocal(class string) string {
	_, l, ok := strings.Cut(class, ":")
	if !ok {
		return strings.ToLower(class)
	}
	return strings.ToLower(l)
}

// GetEntity returns an entity visible through acl. Merged entities are followed to their target.
func (s *Store) GetEntity(ctx context.Context, id string, acl *ACL) (*GraphEntity, error) {
	ws, _, _ := strings.Cut(id, ":")
	s.refreshForRead(ctx, ws)
	for range 5 {
		e, err := scanEntity(s.db.QueryRowContext(ctx, `SELECT `+entityCols+` FROM graph_entities WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if !acl.Allows(e.Workspace, e.Project) {
			return nil, ErrNotFound
		}
		if e.Status == GraphMerged && e.MergedInto != "" {
			id = e.MergedInto
			continue
		}
		if e.Aliases, err = s.entityAliases(ctx, e.ID); err != nil {
			return nil, err
		}
		return e, nil
	}
	return nil, ErrNotFound
}

func (s *Store) entityAliases(ctx context.Context, id string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT alias FROM graph_entity_aliases WHERE entity_id = ? ORDER BY alias`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetFact returns a fact whose subject (and object) are visible through acl.
func (s *Store) GetFact(ctx context.Context, id string, acl *ACL) (*GraphFact, error) {
	s.refreshForRead(ctx, "")
	f, err := scanFact(s.db.QueryRowContext(ctx, `SELECT `+factCols+` FROM graph_facts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if acl != nil {
		g, err := s.LoadGraph(ctx, acl, f.Workspace, GraphLoadOptions{IncludeProposed: true, IncludeInferred: true, IncludeExpired: true, IncludeRejected: true})
		if err != nil {
			return nil, err
		}
		if g.Fact(id) == nil {
			return nil, ErrNotFound
		}
	}
	return f, nil
}

// EntityRef names an entity in a fact proposal: an existing ID, or a label
// (and class) to resolve or create.
type EntityRef struct {
	ID          string   `json:"id,omitempty"`
	Label       string   `json:"label,omitempty"`
	LabelJA     string   `json:"label_ja,omitempty"`
	Class       string   `json:"class,omitempty"`
	Description string   `json:"description,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
	Project     string   `json:"project,omitempty"`
	SameAs      string   `json:"same_as,omitempty"` // external IRI; matched before labels
}

// FactInput is one proposed fact.
type FactInput struct {
	Subject         EntityRef  `json:"subject"`
	Predicate       string     `json:"predicate"`
	Object          *EntityRef `json:"object,omitempty"`
	Literal         *string    `json:"literal,omitempty"`
	LiteralLang     string     `json:"literal_lang,omitempty"`
	LiteralDatatype string     `json:"literal_datatype,omitempty"`
	Provenance
}

// EntityResolution reports how an EntityRef was resolved.
type EntityResolution struct {
	Ref        string   `json:"ref"`
	EntityID   string   `json:"entity_id,omitempty"`
	Created    bool     `json:"created"`
	Candidates []string `json:"possible_duplicates,omitempty"`
}

// FactResult is the outcome for one FactInput.
type FactResult struct {
	Index    int      `json:"index"`
	FactID   string   `json:"fact_id,omitempty"`
	Result   string   `json:"result"` // created | duplicate | rejected
	Errors   []string `json:"errors,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// ProposeResult is returned by ProposeFacts.
type ProposeResult struct {
	Facts    []FactResult       `json:"facts"`
	Entities []EntityResolution `json:"entities"`
}

// ProposeFacts records facts as proposals in one workspace. Entities are
// resolved by ID, then by label/alias within the workspace; unknown ones are
// created as proposed entities. Facts that violate the schema are rejected
// with the reason; duplicates return the existing fact.
func (s *Store) ProposeFacts(ctx context.Context, workspace string, inputs []FactInput, creator string, acl *ACL) (*ProposeResult, error) {
	if len(inputs) > 200 {
		return nil, fmt.Errorf("at most 200 facts per call")
	}
	s.refreshForRead(ctx, workspace)
	return s.proposeFacts(ctx, workspace, inputs, creator, "agent", acl)
}

// resolveEntityTx finds the entity ref names in workspace (by ID, then
// same_as, then label/alias with a compatible class) or creates it as a
// proposed entity. It is shared by ProposeFacts and CreateEntity.
func (s *Store) resolveEntityTx(ctx context.Context, tx *sql.Tx, schema *ontology.Schema, workspace string, ref EntityRef, creator, origin string, acl *ACL, now time.Time) (*GraphEntity, EntityResolution, []string, error) {
	var r EntityResolution
	if ref.ID != "" {
		e, err := scanEntity(tx.QueryRowContext(ctx, `SELECT `+entityCols+` FROM graph_entities WHERE id = ?`, ref.ID))
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (e.Workspace != workspace || !acl.Allows(e.Workspace, e.Project))) {
			return nil, r, nil, fmt.Errorf("unknown entity %s", ref.ID)
		}
		if err != nil {
			return nil, r, nil, err
		}
		if e.Status == GraphMerged {
			return nil, r, nil, fmt.Errorf("entity %s was merged into %s", e.ID, e.MergedInto)
		}
		if e.Status == GraphRejected {
			return nil, r, nil, fmt.Errorf("entity %s was rejected", e.ID)
		}
		r = EntityResolution{Ref: ref.ID, EntityID: e.ID}
		return e, r, nil, nil
	}
	if ref.SameAs != "" {
		e, err := scanEntity(tx.QueryRowContext(ctx, `SELECT `+entityCols+` FROM graph_entities WHERE workspace = ? AND same_as = ? AND status IN ('proposed','approved') LIMIT 1`, workspace, ref.SameAs))
		if err == nil && acl.Allows(e.Workspace, e.Project) {
			r = EntityResolution{Ref: ref.SameAs, EntityID: e.ID}
			return e, r, nil, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, r, nil, err
		}
	}
	if strings.TrimSpace(ref.Label) == "" {
		return nil, r, nil, fmt.Errorf("entity needs id or label")
	}
	matches, err := findByLabelTx(ctx, tx, workspace, append([]string{ref.Label, ref.LabelJA}, ref.Aliases...))
	if err != nil {
		return nil, r, nil, err
	}
	var visible []*GraphEntity
	for _, m := range matches {
		if acl.Allows(m.Workspace, m.Project) {
			visible = append(visible, m)
		}
	}
	var compatible []*GraphEntity
	var others []string
	for _, m := range visible {
		if ref.Class == "" || schema.IsSubClassOf(m.Class, ref.Class) || schema.IsSubClassOf(ref.Class, m.Class) {
			compatible = append(compatible, m)
		} else {
			others = append(others, fmt.Sprintf("%s (%s)", m.ID, m.Class))
		}
	}
	if len(compatible) == 1 {
		e := compatible[0]
		r = EntityResolution{Ref: ref.Label, EntityID: e.ID, Candidates: others}
		return e, r, nil, addAliasesTx(ctx, tx, e.ID, append([]string{ref.LabelJA}, ref.Aliases...))
	}
	if len(compatible) > 1 {
		var ids []string
		for _, c := range compatible {
			ids = append(ids, c.ID)
		}
		return nil, r, nil, fmt.Errorf("label %q is ambiguous: %s; pass the entity id", ref.Label, strings.Join(ids, ", "))
	}
	if ref.Class == "" {
		return nil, r, nil, fmt.Errorf("new entity %q needs a class", ref.Label)
	}
	cl, ok := schema.Classes[ref.Class]
	if !ok {
		return nil, r, nil, fmt.Errorf("unknown class %s", ref.Class)
	}
	var warns []string
	if cl.Status == ontology.StatusDeprecated {
		return nil, r, nil, fmt.Errorf("class %s is deprecated (use %s)", ref.Class, cl.ReplacedBy)
	}
	if ref.Project != "" {
		// Read through tx: the store has a single connection, which tx holds.
		var ws string
		err := tx.QueryRowContext(ctx, `SELECT workspace FROM projects WHERE name = ?`, ref.Project).Scan(&ws)
		if err != nil || ws != workspace {
			return nil, r, nil, fmt.Errorf("project %s is not in workspace %s", ref.Project, workspace)
		}
		if !acl.Allows(workspace, ref.Project) {
			return nil, r, nil, fmt.Errorf("project %s is not accessible", ref.Project)
		}
	}
	base := classLocal(ref.Class) + "/" + slugify(ref.Label)
	key := base
	for i := 2; ; i++ {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM graph_entities WHERE workspace = ? AND key = ?`, workspace, key).Scan(&n); err != nil {
			return nil, r, nil, err
		}
		if n == 0 {
			break
		}
		key = fmt.Sprintf("%s-%d", base, i)
	}
	e := &GraphEntity{ID: EntityID(workspace, key), Workspace: workspace, Project: ref.Project, Key: key, Class: ref.Class, Label: strings.TrimSpace(ref.Label),
		LabelJA: ref.LabelJA, Description: ref.Description, Status: GraphProposed, Origin: origin, SameAs: ref.SameAs, CreatedBy: creator, CreatedAt: now, UpdatedAt: now}
	if err := insertEntityTx(ctx, tx, e); err != nil {
		return nil, r, nil, err
	}
	if err := addAliasesTx(ctx, tx, e.ID, append([]string{ref.LabelJA}, ref.Aliases...)); err != nil {
		return nil, r, nil, err
	}
	if len(others) > 0 {
		warns = append(warns, fmt.Sprintf("created %s; entities with the same label but another class exist: %s", e.ID, strings.Join(others, ", ")))
	}
	r = EntityResolution{Ref: ref.Label, EntityID: e.ID, Created: true, Candidates: others}
	return e, r, warns, nil
}

func (s *Store) proposeFacts(ctx context.Context, workspace string, inputs []FactInput, creator, origin string, acl *ACL) (*ProposeResult, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("no facts")
	}
	schema, err := s.LoadSchema(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res := &ProposeResult{}
	resolved := map[string]*GraphEntity{}
	now := time.Now().UTC()

	resolve := func(ref EntityRef) (*GraphEntity, []string, error) {
		cacheKey := ref.ID + "|" + ref.SameAs + "|" + NormalizeLabel(ref.Label) + "|" + ref.Class
		if e, ok := resolved[cacheKey]; ok {
			return e, nil, nil
		}
		e, r, warns, err := s.resolveEntityTx(ctx, tx, schema, workspace, ref, creator, origin, acl, now)
		if err != nil {
			return nil, nil, err
		}
		resolved[cacheKey] = e
		res.Entities = append(res.Entities, r)
		return e, warns, nil
	}

	for i, in := range inputs {
		fr := FactResult{Index: i}
		reject := func(msg string) {
			fr.Result = "rejected"
			fr.Errors = append(fr.Errors, msg)
		}
		subj, w, err := resolve(in.Subject)
		fr.Warnings = append(fr.Warnings, w...)
		if err != nil {
			reject("subject: " + err.Error())
			res.Facts = append(res.Facts, fr)
			continue
		}
		var obj *GraphEntity
		if in.Object != nil {
			if in.Literal != nil {
				reject("give either object or literal, not both")
				res.Facts = append(res.Facts, fr)
				continue
			}
			obj, w, err = resolve(*in.Object)
			fr.Warnings = append(fr.Warnings, w...)
			if err != nil {
				reject("object: " + err.Error())
				res.Facts = append(res.Facts, fr)
				continue
			}
		} else if in.Literal == nil {
			reject("object or literal is required")
			res.Facts = append(res.Facts, fr)
			continue
		}
		f := ontology.Fact{ID: "new", Subject: subj.ID, Predicate: in.Predicate, IsLiteral: in.Literal != nil, Status: GraphProposed}
		ents := map[string]ontology.Entity{subj.ID: {ID: subj.ID, Class: subj.Class, Label: subj.Label}}
		if obj != nil {
			f.Object = obj.ID
			ents[obj.ID] = ontology.Entity{ID: obj.ID, Class: obj.Class, Label: obj.Label}
		}
		for _, is := range ontology.ValidateFacts(schema, ents, []ontology.Fact{f}) {
			msg := is.Message
			if is.Suggestion != "" {
				msg += " (" + is.Suggestion + ")"
			}
			if is.Severity == "error" {
				reject(msg)
			} else {
				fr.Warnings = append(fr.Warnings, msg)
			}
		}
		if fr.Result == "rejected" {
			res.Facts = append(res.Facts, fr)
			continue
		}
		// Duplicate?
		var existing string
		q := `SELECT id FROM graph_facts WHERE subject_id = ? AND predicate_id = ? AND inferred = 0 AND status IN ('proposed','approved') AND `
		args := []any{subj.ID, in.Predicate}
		if obj != nil {
			q += `object_id = ?`
			args = append(args, obj.ID)
		} else {
			q += `object_literal = ? AND literal_lang = ?`
			args = append(args, *in.Literal, in.LiteralLang)
		}
		err = tx.QueryRowContext(ctx, q+` LIMIT 1`, args...).Scan(&existing)
		if err == nil {
			fr.Result, fr.FactID = "duplicate", existing
			res.Facts = append(res.Facts, fr)
			continue
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if obj != nil {
			if p := schema.Properties[in.Predicate]; p != nil && p.Acyclic {
				cyc, err := reachableTx(ctx, tx, obj.ID, subj.ID, in.Predicate)
				if err != nil {
					return nil, err
				}
				if cyc {
					reject(fmt.Sprintf("%s would create a cycle (%s already reaches %s)", in.Predicate, obj.Label, subj.Label))
					res.Facts = append(res.Facts, fr)
					continue
				}
			}
			if in.Predicate == "swo:compatibleWith" || in.Predicate == "swo:conflictsWith" {
				opposite := "swo:conflictsWith"
				if in.Predicate == "swo:conflictsWith" {
					opposite = "swo:compatibleWith"
				}
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM graph_facts WHERE predicate_id = ? AND status IN ('proposed','approved') AND ((subject_id = ? AND object_id = ?) OR (subject_id = ? AND object_id = ?))`,
					opposite, subj.ID, obj.ID, obj.ID, subj.ID).Scan(&n); err != nil {
					return nil, err
				}
				if n > 0 {
					fr.Warnings = append(fr.Warnings, fmt.Sprintf("contradicts an existing %s fact between the same entities; add conditions or versions that distinguish them", opposite))
				}
			}
		}
		if in.SourceKind == "" {
			in.SourceKind = "agent"
		}
		gf := &GraphFact{ID: "fact-" + uuid.NewString(), Workspace: workspace, Subject: subj.ID, Predicate: in.Predicate, Literal: in.Literal, LiteralLang: in.LiteralLang,
			LiteralDatatype: in.LiteralDatatype, Status: GraphProposed, Verification: "unverified", Provenance: in.Provenance, CreatedBy: creator, CreatedAt: now}
		if obj != nil {
			gf.Object = obj.ID
		}
		if err := insertFactTx(ctx, tx, gf); err != nil {
			return nil, err
		}
		fr.Result, fr.FactID = "created", gf.ID
		res.Facts = append(res.Facts, fr)
	}
	return res, tx.Commit()
}

// reachableTx reports whether "to" is reachable from "from" over pred (proposed or approved facts).
func reachableTx(ctx context.Context, tx dbtx, from, to, pred string) (bool, error) {
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 && len(seen) < 10000 {
		n := queue[0]
		queue = queue[1:]
		if n == to {
			return true, nil
		}
		rows, err := tx.QueryContext(ctx, `SELECT object_id FROM graph_facts WHERE subject_id = ? AND predicate_id = ? AND inferred = 0 AND status IN ('proposed','approved') AND object_id IS NOT NULL`, n, pred)
		if err != nil {
			return false, err
		}
		for rows.Next() {
			var o string
			if err := rows.Scan(&o); err != nil {
				rows.Close()
				return false, err
			}
			if !seen[o] {
				seen[o] = true
				queue = append(queue, o)
			}
		}
		rows.Close()
	}
	return false, nil
}

func insertEntityTx(ctx context.Context, tx dbtx, e *GraphEntity) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO graph_entities (`+entityCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.Workspace, e.Project, e.Key, e.Class, e.Label, e.LabelJA, e.Description, e.Status, e.MergedInto, e.Origin, e.RefKind, e.RefID, e.SameAs, e.CreatedBy, e.CreatedAt, e.UpdatedAt)
	return err
}

func addAliasesTx(ctx context.Context, tx dbtx, entityID string, aliases []string) error {
	for _, a := range aliases {
		a = strings.TrimSpace(a)
		n := NormalizeLabel(a)
		if n == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO graph_entity_aliases (entity_id, alias, alias_norm) VALUES (?, ?, ?)`, entityID, a, n); err != nil {
			return err
		}
	}
	return nil
}

// findByLabelTx finds live entities in a workspace whose label or alias matches any of labels.
func findByLabelTx(ctx context.Context, tx dbtx, workspace string, labels []string) ([]*GraphEntity, error) {
	var norms []string
	for _, l := range labels {
		if n := NormalizeLabel(l); n != "" && !slices.Contains(norms, n) {
			norms = append(norms, n)
		}
	}
	if len(norms) == 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+entityCols+` FROM graph_entities WHERE workspace = ? AND status IN ('proposed','approved')`, workspace)
	if err != nil {
		return nil, err
	}
	var all []*GraphEntity
	for rows.Next() {
		e, err := scanEntity(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, e)
	}
	rows.Close()
	aliasRows, err := tx.QueryContext(ctx, `SELECT a.entity_id, a.alias_norm FROM graph_entity_aliases a JOIN graph_entities e ON e.id = a.entity_id WHERE e.workspace = ?`, workspace)
	if err != nil {
		return nil, err
	}
	aliasOf := map[string][]string{}
	for aliasRows.Next() {
		var id, n string
		if err := aliasRows.Scan(&id, &n); err != nil {
			aliasRows.Close()
			return nil, err
		}
		aliasOf[id] = append(aliasOf[id], n)
	}
	aliasRows.Close()
	var out []*GraphEntity
	for _, e := range all {
		cands := append([]string{NormalizeLabel(e.Label), NormalizeLabel(e.LabelJA)}, aliasOf[e.ID]...)
		for _, c := range cands {
			if c != "" && slices.Contains(norms, c) {
				out = append(out, e)
				break
			}
		}
	}
	return out, nil
}

// ReviewFacts approves or rejects proposed facts (approving also approves
// their proposed endpoint entities), or retracts approved facts. All facts
// must be in one workspace. Inferences for the workspace are recomputed.
func (s *Store) ReviewFacts(ctx context.Context, ids []string, decision, verification, reviewer string) (workspace string, changed int, err error) {
	if decision != "approve" && decision != "reject" && decision != "retract" {
		return "", 0, fmt.Errorf("decision must be approve, reject, or retract")
	}
	if verification != "" && verification != "unverified" && verification != "verified" && verification != "disputed" {
		return "", 0, fmt.Errorf("verification must be unverified, verified, or disputed")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	for _, id := range ids {
		f, err := scanFact(tx.QueryRowContext(ctx, `SELECT `+factCols+` FROM graph_facts WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, fmt.Errorf("%w: fact %s", ErrNotFound, id)
		}
		if err != nil {
			return "", 0, err
		}
		if workspace == "" {
			workspace = f.Workspace
		} else if f.Workspace != workspace {
			return "", 0, fmt.Errorf("facts must belong to one workspace")
		}
		if f.Inferred {
			return "", 0, fmt.Errorf("fact %s is inferred; review its premises instead", id)
		}
		status := f.Status
		switch decision {
		case "approve":
			if f.Status != GraphProposed && f.Status != GraphApproved {
				return "", 0, fmt.Errorf("%w: fact %s is %s", ErrConflict, id, f.Status)
			}
			status = GraphApproved
		case "reject":
			if f.Status != GraphProposed {
				return "", 0, fmt.Errorf("%w: fact %s is %s", ErrConflict, id, f.Status)
			}
			status = GraphRejected
		case "retract":
			if f.Status != GraphApproved {
				return "", 0, fmt.Errorf("%w: fact %s is %s", ErrConflict, id, f.Status)
			}
			status = GraphRetracted
		}
		ver := f.Verification
		if verification != "" {
			ver = verification
		}
		if _, err := tx.ExecContext(ctx, `UPDATE graph_facts SET status = ?, verification = ?, reviewed_by = ?, reviewed_at = ? WHERE id = ?`, status, ver, reviewer, now, id); err != nil {
			return "", 0, err
		}
		if status == GraphApproved {
			for _, eid := range []string{f.Subject, f.Object} {
				if eid == "" {
					continue
				}
				if _, err := tx.ExecContext(ctx, `UPDATE graph_entities SET status = 'approved', updated_at = ? WHERE id = ? AND status = 'proposed'`, now, eid); err != nil {
					return "", 0, err
				}
			}
		}
		changed++
	}
	if err := tx.Commit(); err != nil {
		return "", 0, err
	}
	if workspace != "" {
		if _, err := s.RunInference(ctx, workspace, ontology.RuleReasoner{}); err != nil {
			return workspace, changed, fmt.Errorf("facts reviewed, but inference failed: %w", err)
		}
	}
	return workspace, changed, nil
}

// ReviewEntity approves or rejects a proposed entity. Rejecting it rejects its proposed facts.
func (s *Store) ReviewEntity(ctx context.Context, id string, approve bool, reviewer string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	status := GraphRejected
	if approve {
		status = GraphApproved
	}
	r, err := tx.ExecContext(ctx, `UPDATE graph_entities SET status = ?, updated_at = ? WHERE id = ? AND status = 'proposed'`, status, now, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: entity %s is not a pending proposal", ErrConflict, id)
	}
	if !approve {
		if _, err := tx.ExecContext(ctx, `UPDATE graph_facts SET status = 'rejected', reviewed_by = ?, reviewed_at = ? WHERE (subject_id = ? OR object_id = ?) AND status = 'proposed'`, reviewer, now, id, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// applyInstanceProposalTx merges entities or adds synonyms.
func applyInstanceProposalTx(ctx context.Context, tx *sql.Tx, p *OntoProposal) error {
	now := time.Now().UTC()
	switch p.Kind {
	case PropAddSynonym:
		var sy SynonymChange
		if err := json.Unmarshal(p.Payload, &sy); err != nil {
			return err
		}
		return addAliasesTx(ctx, tx, sy.Entity, sy.Aliases)
	case PropMergeEntities:
		var m MergeChange
		if err := json.Unmarshal(p.Payload, &m); err != nil {
			return err
		}
		for _, src := range m.Sources {
			var label, ja string
			if err := tx.QueryRowContext(ctx, `SELECT label, label_ja FROM graph_entities WHERE id = ? AND workspace = ? AND status != 'merged'`, src, p.Workspace).Scan(&label, &ja); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("%w: entity %s", ErrNotFound, src)
				}
				return err
			}
			// Repoint facts, dropping those that would duplicate a target fact or become reflexive.
			for _, col := range []string{"subject_id", "object_id"} {
				if _, err := tx.ExecContext(ctx, `UPDATE graph_facts SET `+col+` = ? WHERE `+col+` = ? AND inferred = 0`, m.Target, src); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE graph_facts SET status = 'retracted' WHERE subject_id = ? AND object_id = ? AND inferred = 0`, m.Target, m.Target); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM graph_facts WHERE inferred = 0 AND id IN (
				SELECT b.id FROM graph_facts a JOIN graph_facts b ON a.subject_id = b.subject_id AND a.predicate_id = b.predicate_id
				  AND COALESCE(a.object_id,'') = COALESCE(b.object_id,'') AND COALESCE(a.object_literal,'') = COALESCE(b.object_literal,'')
				  AND a.status = b.status AND a.inferred = 0 AND b.inferred = 0 AND a.id < b.id
				WHERE a.subject_id = ? OR a.object_id = ?)`, m.Target, m.Target); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO graph_entity_aliases (entity_id, alias, alias_norm) SELECT ?, alias, alias_norm FROM graph_entity_aliases WHERE entity_id = ?`, m.Target, src); err != nil {
				return err
			}
			if err := addAliasesTx(ctx, tx, m.Target, []string{label, ja}); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE graph_entities SET status = 'merged', merged_into = ?, updated_at = ? WHERE id = ?`, m.Target, now, src); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM graph_facts WHERE workspace = ? AND inferred = 1`, p.Workspace)
		return err
	}
	return fmt.Errorf("not an instance proposal: %s", p.Kind)
}

// RunInference recomputes inferred facts for a workspace from its approved explicit facts.
func (s *Store) RunInference(ctx context.Context, workspace string, r ontology.Reasoner) (int, error) {
	schema, err := s.LoadSchema(ctx)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, subject_id, predicate_id, COALESCE(object_id,''), object_literal IS NOT NULL, status, valid_to FROM graph_facts WHERE workspace = ? AND inferred = 0 AND status = 'approved'`, workspace)
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	var facts []ontology.Fact
	for rows.Next() {
		var f ontology.Fact
		var vt sql.NullTime
		if err := rows.Scan(&f.ID, &f.Subject, &f.Predicate, &f.Object, &f.IsLiteral, &f.Status, &vt); err != nil {
			rows.Close()
			return 0, err
		}
		if vt.Valid && now.After(vt.Time) {
			continue // expired facts are not premises
		}
		facts = append(facts, f)
	}
	rows.Close()
	inf, err := r.Infer(schema, facts)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM graph_facts WHERE workspace = ? AND inferred = 1`, workspace); err != nil {
		return 0, err
	}
	idOf := map[string]string{}
	for _, i := range inf {
		id := "inf-" + shortHash(workspace, i.Subject, i.Predicate, i.Object)
		idOf[i.Key] = id
		just := make([]string, len(i.Justification))
		for k, j := range i.Justification {
			if v, ok := idOf[j]; ok {
				j = v
			}
			just[k] = j
		}
		f := &GraphFact{ID: id, Workspace: workspace, Subject: i.Subject, Predicate: i.Predicate, Object: i.Object, Status: GraphApproved, Verification: "unverified",
			Inferred: true, Rule: r.Name() + ":" + i.Rule, Justification: just, Provenance: Provenance{SourceKind: "inference"}, CreatedBy: r.Name(), CreatedAt: now}
		if err := insertFactTx(ctx, tx, f); err != nil {
			return 0, err
		}
	}
	return len(inf), tx.Commit()
}

func shortHash(parts ...string) string {
	h := sha1.Sum([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])[:20]
}

// GraphStats counts entities and facts visible through acl.
type GraphStats struct {
	Entities         int            `json:"entities"`
	ProposedEntities int            `json:"proposed_entities"`
	Facts            int            `json:"facts"`
	ProposedFacts    int            `json:"proposed_facts"`
	InferredFacts    int            `json:"inferred_facts"`
	ByClass          map[string]int `json:"by_class"`
}

// GraphStatistics computes counts over the visible graph only.
func (s *Store) GraphStatistics(ctx context.Context, acl *ACL, workspace string) (*GraphStats, error) {
	g, err := s.LoadGraph(ctx, acl, workspace, GraphLoadOptions{IncludeProposed: true, IncludeInferred: true})
	if err != nil {
		return nil, err
	}
	st := &GraphStats{ByClass: map[string]int{}}
	for _, e := range g.Entities {
		st.Entities++
		if e.Status == GraphProposed {
			st.ProposedEntities++
		}
		st.ByClass[e.Class]++
	}
	for _, f := range g.Facts {
		switch {
		case f.Inferred:
			st.InferredFacts++
		case f.Status == GraphProposed:
			st.ProposedFacts++
		default:
			st.Facts++
		}
	}
	return st, nil
}

// SortEntities orders entities by label for stable output.
func SortEntities(es []*GraphEntity) {
	sort.Slice(es, func(i, j int) bool {
		if es[i].Label != es[j].Label {
			return es[i].Label < es[j].Label
		}
		return es[i].ID < es[j].ID
	})
}
