package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
	"github.com/babashunsuke/skill-wiki-mcp/internal/rdf"
	"github.com/google/uuid"
)

// Ontology namespaces. "swo:" is this service's vocabulary.
const (
	NSOnto   = "urn:skill-wiki:onto:"
	NSDomain = "urn:skill-wiki:domain:"
)

// OntologyPrefixes are the CURIE prefixes valid in class and property IDs.
func OntologyPrefixes() rdf.Prefixes {
	return rdf.Standard(rdf.Prefixes{"swo": NSOnto})
}

// Proposal kinds.
const (
	PropAddClass          = "add_class"
	PropUpdateClass       = "update_class"
	PropDeprecateClass    = "deprecate_class"
	PropAddProperty       = "add_property"
	PropUpdateProperty    = "update_property"
	PropDeprecateProperty = "deprecate_property"
	PropMergeEntities     = "merge_entities"
	PropAddSynonym        = "add_synonym"
)

// ProposalKinds lists every proposal kind.
var ProposalKinds = []string{PropAddClass, PropUpdateClass, PropDeprecateClass, PropAddProperty, PropUpdateProperty, PropDeprecateProperty, PropMergeEntities, PropAddSynonym}

// IsSchemaProposal reports whether a proposal kind changes the (global) schema.
func IsSchemaProposal(kind string) bool {
	return kind != PropMergeEntities && kind != PropAddSynonym
}

// OntoProposal is a proposed schema or instance change.
type OntoProposal struct {
	ID             string          `json:"id"`
	Kind           string          `json:"kind"`
	Payload        json.RawMessage `json:"payload"`
	Rationale      string          `json:"rationale,omitempty"`
	Workspace      string          `json:"workspace,omitempty"`
	Status         string          `json:"status"`
	ProposedBy     string          `json:"proposed_by,omitempty"`
	ProposerToken  string          `json:"-"`
	ReviewedBy     string          `json:"reviewed_by,omitempty"`
	ReviewNote     string          `json:"review_note,omitempty"`
	AppliedVersion *int            `json:"applied_version,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	DecidedAt      *time.Time      `json:"decided_at,omitempty"`
}

// ClassChange is the payload of add_class / update_class / deprecate_class.
type ClassChange struct {
	ID         string    `json:"id"`
	LabelEN    *string   `json:"label_en,omitempty"`
	LabelJA    *string   `json:"label_ja,omitempty"`
	Comment    *string   `json:"comment,omitempty"`
	Parents    *[]string `json:"parents,omitempty"`
	ReplacedBy string    `json:"replaced_by,omitempty"`
	// Migrate rewrites entities of a deprecated class to ReplacedBy on publish.
	Migrate bool `json:"migrate,omitempty"`
}

// PropertyChange is the payload of add_property / update_property / deprecate_property.
type PropertyChange struct {
	ID          string  `json:"id"`
	LabelEN     *string `json:"label_en,omitempty"`
	LabelJA     *string `json:"label_ja,omitempty"`
	Comment     *string `json:"comment,omitempty"`
	Kind        *string `json:"kind,omitempty"`
	Domain      *string `json:"domain,omitempty"`
	Range       *string `json:"range,omitempty"`
	Symmetric   *bool   `json:"symmetric,omitempty"`
	Transitive  *bool   `json:"transitive,omitempty"`
	Irreflexive *bool   `json:"irreflexive,omitempty"`
	Acyclic     *bool   `json:"acyclic,omitempty"`
	InverseOf   *string `json:"inverse_of,omitempty"`
	ReplacedBy  string  `json:"replaced_by,omitempty"`
	// Migrate rewrites facts of a deprecated property to ReplacedBy on publish.
	Migrate bool `json:"migrate,omitempty"`
}

// MergeChange is the payload of merge_entities: source entities are merged into target.
type MergeChange struct {
	Target  string   `json:"target"`
	Sources []string `json:"sources"`
}

// SynonymChange is the payload of add_synonym.
type SynonymChange struct {
	Entity  string   `json:"entity"`
	Aliases []string `json:"aliases"`
}

// dbtx is implemented by *sql.DB and *sql.Tx.
type dbtx interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

var curieRE = regexp.MustCompile(`^[a-z][a-z0-9]*:[A-Za-z_][A-Za-z0-9_\-]*$`)

// LoadSchema loads the current ontology (approved and deprecated terms).
func (s *Store) LoadSchema(ctx context.Context) (*ontology.Schema, error) {
	return loadSchema(ctx, s.db)
}

func loadSchema(ctx context.Context, q dbtx) (*ontology.Schema, error) {
	var version int
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM onto_versions`).Scan(&version); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT id, iri, label_en, label_ja, comment, status, replaced_by, external FROM onto_classes`)
	if err != nil {
		return nil, err
	}
	var classes []ontology.Class
	for rows.Next() {
		var c ontology.Class
		var ext int
		if err := rows.Scan(&c.ID, &c.IRI, &c.LabelEN, &c.LabelJA, &c.Comment, &c.Status, &c.ReplacedBy, &ext); err != nil {
			rows.Close()
			return nil, err
		}
		c.External = ext == 1
		classes = append(classes, c)
	}
	rows.Close()
	parents := map[string][]string{}
	rows, err = q.QueryContext(ctx, `SELECT class_id, parent_id FROM onto_subclass ORDER BY class_id, parent_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c, p string
		if err := rows.Scan(&c, &p); err != nil {
			rows.Close()
			return nil, err
		}
		parents[c] = append(parents[c], p)
	}
	rows.Close()
	for i := range classes {
		classes[i].Parents = parents[classes[i].ID]
	}
	rows, err = q.QueryContext(ctx, `SELECT id, iri, label_en, label_ja, comment, kind, domain_id, range_id, symmetric, transitive, irreflexive, acyclic, inverse_of, status, replaced_by, external FROM onto_properties`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var props []ontology.Property
	for rows.Next() {
		var p ontology.Property
		var sym, tr, irr, acy, ext int
		if err := rows.Scan(&p.ID, &p.IRI, &p.LabelEN, &p.LabelJA, &p.Comment, &p.Kind, &p.Domain, &p.Range, &sym, &tr, &irr, &acy, &p.InverseOf, &p.Status, &p.ReplacedBy, &ext); err != nil {
			return nil, err
		}
		p.Symmetric, p.Transitive, p.Irreflexive, p.Acyclic, p.External = sym == 1, tr == 1, irr == 1, acy == 1, ext == 1
		props = append(props, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ontology.NewSchema(version, classes, props), nil
}

// CheckProposal validates a proposal payload against the schema without applying it.
// It returns blocking errors and non-blocking warnings (e.g. similar existing terms).
func CheckProposal(schema *ontology.Schema, kind string, payload json.RawMessage) (errs, warnings []string) {
	switch kind {
	case PropAddClass, PropUpdateClass, PropDeprecateClass:
		var c ClassChange
		if err := json.Unmarshal(payload, &c); err != nil {
			return []string{"invalid payload: " + err.Error()}, nil
		}
		cur, exists := schema.Classes[c.ID]
		switch kind {
		case PropAddClass:
			if !curieRE.MatchString(c.ID) {
				errs = append(errs, fmt.Sprintf("class id %q must be a CURIE such as swo:MyClass", c.ID))
			} else if _, err := OntologyPrefixes().Expand(c.ID); err != nil {
				errs = append(errs, err.Error())
			}
			if exists {
				errs = append(errs, fmt.Sprintf("class %s already exists", c.ID))
			}
			if c.LabelEN == nil || strings.TrimSpace(*c.LabelEN) == "" {
				errs = append(errs, "label_en is required")
			}
			warnings = append(warnings, similarTerms(schema, c.ID, deref(c.LabelEN), deref(c.LabelJA), true)...)
		default:
			if !exists {
				errs = append(errs, fmt.Sprintf("class %s does not exist", c.ID))
			} else if cur.External && kind == PropUpdateClass {
				errs = append(errs, fmt.Sprintf("class %s comes from a standard vocabulary and cannot be changed", c.ID))
			}
		}
		if c.Parents != nil {
			for _, p := range *c.Parents {
				if _, ok := schema.Classes[p]; !ok {
					errs = append(errs, fmt.Sprintf("unknown parent class %s", p))
				}
			}
			if exists && schema.SubclassCycle(c.ID, *c.Parents) {
				errs = append(errs, "parents would create a subClassOf cycle")
			}
			if !exists && slices.Contains(*c.Parents, c.ID) {
				errs = append(errs, "a class cannot be its own parent")
			}
		}
		if kind == PropDeprecateClass && c.ReplacedBy != "" {
			if _, ok := schema.Classes[c.ReplacedBy]; !ok || c.ReplacedBy == c.ID {
				errs = append(errs, fmt.Sprintf("invalid replacement class %s", c.ReplacedBy))
			}
		}
		if c.Migrate && c.ReplacedBy == "" {
			errs = append(errs, "migrate requires replaced_by")
		}
	case PropAddProperty, PropUpdateProperty, PropDeprecateProperty:
		var p PropertyChange
		if err := json.Unmarshal(payload, &p); err != nil {
			return []string{"invalid payload: " + err.Error()}, nil
		}
		cur, exists := schema.Properties[p.ID]
		switch kind {
		case PropAddProperty:
			if !curieRE.MatchString(p.ID) {
				errs = append(errs, fmt.Sprintf("property id %q must be a CURIE such as swo:myProperty", p.ID))
			} else if _, err := OntologyPrefixes().Expand(p.ID); err != nil {
				errs = append(errs, err.Error())
			}
			if exists {
				errs = append(errs, fmt.Sprintf("property %s already exists", p.ID))
			}
			if p.LabelEN == nil || strings.TrimSpace(*p.LabelEN) == "" {
				errs = append(errs, "label_en is required")
			}
			warnings = append(warnings, similarTerms(schema, p.ID, deref(p.LabelEN), deref(p.LabelJA), false)...)
		default:
			if !exists {
				errs = append(errs, fmt.Sprintf("property %s does not exist", p.ID))
			} else if cur.External && kind == PropUpdateProperty {
				errs = append(errs, fmt.Sprintf("property %s comes from a standard vocabulary and cannot be changed", p.ID))
			}
		}
		if p.Kind != nil && *p.Kind != "object" && *p.Kind != "datatype" {
			errs = append(errs, "kind must be object or datatype")
		}
		kindV := "object"
		if cur != nil {
			kindV = cur.Kind
		}
		if p.Kind != nil {
			kindV = *p.Kind
		}
		if p.Domain != nil && *p.Domain != "" {
			if _, ok := schema.Classes[*p.Domain]; !ok {
				errs = append(errs, fmt.Sprintf("unknown domain class %s", *p.Domain))
			}
		}
		if p.Range != nil && *p.Range != "" && kindV == "object" {
			if _, ok := schema.Classes[*p.Range]; !ok {
				errs = append(errs, fmt.Sprintf("unknown range class %s", *p.Range))
			}
		}
		if p.InverseOf != nil && *p.InverseOf != "" {
			if _, ok := schema.Properties[*p.InverseOf]; !ok {
				errs = append(errs, fmt.Sprintf("unknown inverse property %s", *p.InverseOf))
			}
		}
		if kind == PropDeprecateProperty && p.ReplacedBy != "" {
			if _, ok := schema.Properties[p.ReplacedBy]; !ok || p.ReplacedBy == p.ID {
				errs = append(errs, fmt.Sprintf("invalid replacement property %s", p.ReplacedBy))
			}
		}
		if p.Migrate && p.ReplacedBy == "" {
			errs = append(errs, "migrate requires replaced_by")
		}
	case PropMergeEntities:
		var m MergeChange
		if err := json.Unmarshal(payload, &m); err != nil || m.Target == "" || len(m.Sources) == 0 {
			return []string{"payload needs target and sources"}, nil
		}
		if slices.Contains(m.Sources, m.Target) {
			errs = append(errs, "target cannot also be a source")
		}
	case PropAddSynonym:
		var sy SynonymChange
		if err := json.Unmarshal(payload, &sy); err != nil || sy.Entity == "" || len(sy.Aliases) == 0 {
			return []string{"payload needs entity and aliases"}, nil
		}
	default:
		errs = append(errs, fmt.Sprintf("unknown proposal kind %q (want one of %s)", kind, strings.Join(ProposalKinds, ", ")))
	}
	return errs, warnings
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// similarTerms finds existing terms whose local name or labels match, so that
// agents reuse definitions instead of creating near-duplicates.
func similarTerms(schema *ontology.Schema, id, en, ja string, class bool) []string {
	local := id
	if _, l, ok := strings.Cut(id, ":"); ok {
		local = l
	}
	keys := []string{NormalizeLabel(local), NormalizeLabel(en), NormalizeLabel(ja)}
	match := func(cid, cen, cja string) bool {
		_, cl, _ := strings.Cut(cid, ":")
		for _, k := range keys {
			if k == "" {
				continue
			}
			for _, c := range []string{NormalizeLabel(cl), NormalizeLabel(cen), NormalizeLabel(cja)} {
				if c != "" && c == k {
					return true
				}
			}
		}
		return false
	}
	var out []string
	if class {
		for _, c := range schema.Classes {
			if c.ID != id && match(c.ID, c.LabelEN, c.LabelJA) {
				out = append(out, fmt.Sprintf("similar existing class %s (%s); reuse it if it fits", c.ID, c.LabelEN))
			}
		}
	} else {
		for _, p := range schema.Properties {
			if p.ID != id && match(p.ID, p.LabelEN, p.LabelJA) {
				out = append(out, fmt.Sprintf("similar existing property %s (%s); reuse it if it fits", p.ID, p.LabelEN))
			}
		}
	}
	sort.Strings(out)
	return out
}

// NormalizeLabel folds a label for duplicate detection: lower case, letters and digits only.
func NormalizeLabel(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'Ａ' && r <= 'Ｚ':
			r = r - 'Ａ' + 'a'
		case r >= 'ａ' && r <= 'ｚ':
			r = r - 'ａ' + 'a'
		case r >= '０' && r <= '９':
			r = r - '０' + '0'
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 0x7f && !strings.ContainsRune("　・－（）「」、。", r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CreateProposal stores a pending proposal after validating it.
func (s *Store) CreateProposal(ctx context.Context, p OntoProposal) (*OntoProposal, []string, error) {
	schema, err := s.LoadSchema(ctx)
	if err != nil {
		return nil, nil, err
	}
	errs, warnings := CheckProposal(schema, p.Kind, p.Payload)
	if len(errs) > 0 {
		return nil, warnings, fmt.Errorf("invalid proposal: %s", strings.Join(errs, "; "))
	}
	if !IsSchemaProposal(p.Kind) {
		if err := s.checkInstanceProposal(ctx, p.Kind, p.Payload, p.Workspace); err != nil {
			return nil, warnings, err
		}
	} else {
		p.Workspace = ""
	}
	p.ID = "prop-" + uuid.NewString()[:8]
	p.Status = "pending"
	p.CreatedAt = time.Now().UTC()
	_, err = s.db.ExecContext(ctx, `INSERT INTO onto_proposals (id, kind, payload_json, rationale, workspace, status, proposed_by, proposer_token, created_at)
		VALUES (?, ?, ?, ?, ?, 'pending', ?, ?, ?)`, p.ID, p.Kind, string(p.Payload), p.Rationale, p.Workspace, p.ProposedBy, p.ProposerToken, p.CreatedAt)
	if err != nil {
		return nil, warnings, err
	}
	return &p, warnings, nil
}

func (s *Store) checkInstanceProposal(ctx context.Context, kind string, payload json.RawMessage, ws string) error {
	var ids []string
	if kind == PropMergeEntities {
		var m MergeChange
		_ = json.Unmarshal(payload, &m)
		ids = append([]string{m.Target}, m.Sources...)
	} else {
		var sy SynonymChange
		_ = json.Unmarshal(payload, &sy)
		ids = []string{sy.Entity}
	}
	for _, id := range ids {
		var ews, status string
		err := s.db.QueryRowContext(ctx, `SELECT workspace, status FROM graph_entities WHERE id = ?`, id).Scan(&ews, &status)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && ews != ws) {
			return fmt.Errorf("%w: entity %s", ErrNotFound, id)
		}
		if err != nil {
			return err
		}
		if status == "merged" {
			return fmt.Errorf("%w: entity %s is already merged", ErrConflict, id)
		}
	}
	return nil
}

const proposalCols = `id, kind, payload_json, rationale, workspace, status, proposed_by, proposer_token, reviewed_by, review_note, applied_version, created_at, decided_at`

func scanProposal(r rowScanner) (*OntoProposal, error) {
	var p OntoProposal
	var payload string
	var applied sql.NullInt64
	var decided sql.NullTime
	if err := r.Scan(&p.ID, &p.Kind, &payload, &p.Rationale, &p.Workspace, &p.Status, &p.ProposedBy, &p.ProposerToken, &p.ReviewedBy, &p.ReviewNote, &applied, &p.CreatedAt, &decided); err != nil {
		return nil, err
	}
	p.Payload = json.RawMessage(payload)
	if applied.Valid {
		v := int(applied.Int64)
		p.AppliedVersion = &v
	}
	p.DecidedAt = nullTimePtr(decided)
	return &p, nil
}

// GetProposal returns a proposal. Instance proposals are hidden outside the ACL.
func (s *Store) GetProposal(ctx context.Context, id string, acl *ACL) (*OntoProposal, error) {
	p, err := scanProposal(s.db.QueryRowContext(ctx, `SELECT `+proposalCols+` FROM onto_proposals WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if p.Workspace != "" && !acl.AllowsWorkspace(p.Workspace) {
		return nil, ErrNotFound
	}
	return p, nil
}

// ListProposals lists proposals by status ("" = all), newest first.
func (s *Store) ListProposals(ctx context.Context, status string, acl *ACL, limit int) ([]OntoProposal, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT ` + proposalCols + ` FROM onto_proposals`
	var args []any
	if status != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC, id`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OntoProposal
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		if p.Workspace != "" && !acl.AllowsWorkspace(p.Workspace) {
			continue
		}
		out = append(out, *p)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// DecideProposal approves or rejects a pending proposal. Approved schema
// proposals wait for PublishOntology; approved instance proposals (merge,
// synonym) are applied immediately.
func (s *Store) DecideProposal(ctx context.Context, id string, approve bool, reviewer, note string) (*OntoProposal, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	p, err := scanProposal(tx.QueryRowContext(ctx, `SELECT `+proposalCols+` FROM onto_proposals WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if p.Status != "pending" {
		return nil, fmt.Errorf("%w: proposal is %s", ErrConflict, p.Status)
	}
	status := "rejected"
	if approve {
		status = "approved"
		if IsSchemaProposal(p.Kind) {
			schema, err := loadSchema(ctx, tx)
			if err != nil {
				return nil, err
			}
			if errs, _ := CheckProposal(schema, p.Kind, p.Payload); len(errs) > 0 {
				return nil, fmt.Errorf("proposal no longer valid: %s", strings.Join(errs, "; "))
			}
		} else if err := applyInstanceProposalTx(ctx, tx, p); err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE onto_proposals SET status = ?, reviewed_by = ?, review_note = ?, decided_at = ? WHERE id = ?`, status, reviewer, note, now, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	p.Status, p.ReviewedBy, p.ReviewNote, p.DecidedAt = status, reviewer, note, &now
	return p, nil
}

// SchemaSnapshot is the JSON stored per published version.
type SchemaSnapshot struct {
	Classes    []ontology.Class    `json:"classes"`
	Properties []ontology.Property `json:"properties"`
}

func snapshotOf(schema *ontology.Schema) SchemaSnapshot {
	var snap SchemaSnapshot
	for _, c := range schema.Classes {
		snap.Classes = append(snap.Classes, *c)
	}
	for _, p := range schema.Properties {
		snap.Properties = append(snap.Properties, *p)
	}
	sort.Slice(snap.Classes, func(i, j int) bool { return snap.Classes[i].ID < snap.Classes[j].ID })
	sort.Slice(snap.Properties, func(i, j int) bool { return snap.Properties[i].ID < snap.Properties[j].ID })
	return snap
}

// OntologyVersion is a published schema version.
type OntologyVersion struct {
	Version     int       `json:"version"`
	PublishedBy string    `json:"published_by,omitempty"`
	Note        string    `json:"note,omitempty"`
	Classes     int       `json:"classes"`
	Properties  int       `json:"properties"`
	CreatedAt   time.Time `json:"created_at"`
}

// ListOntologyVersions lists published versions, newest first.
func (s *Store) ListOntologyVersions(ctx context.Context) ([]OntologyVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, published_by, note, snapshot_json, created_at FROM onto_versions ORDER BY version DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OntologyVersion
	for rows.Next() {
		var v OntologyVersion
		var snap string
		if err := rows.Scan(&v.Version, &v.PublishedBy, &v.Note, &snap, &v.CreatedAt); err != nil {
			return nil, err
		}
		var sn SchemaSnapshot
		if json.Unmarshal([]byte(snap), &sn) == nil {
			v.Classes, v.Properties = len(sn.Classes), len(sn.Properties)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// PublishResult reports what a publish changed.
type PublishResult struct {
	Version          int      `json:"version"`
	Applied          []string `json:"applied_proposals"`
	MigratedFacts    int      `json:"migrated_facts"`
	MigratedEntities int      `json:"migrated_entities"`
	RolledBackTo     int      `json:"rolled_back_to,omitempty"`
}

// PublishOntology applies every approved, unapplied schema proposal (oldest
// first), validates the resulting schema, runs requested migrations, and
// records a new version. With rollbackTo > 0 it instead restores that
// version's snapshot as a new version (facts are not rewritten back).
func (s *Store) PublishOntology(ctx context.Context, publisher, note string, rollbackTo int) (*PublishResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res := &PublishResult{}
	if rollbackTo > 0 {
		var snap string
		err := tx.QueryRowContext(ctx, `SELECT snapshot_json FROM onto_versions WHERE version = ?`, rollbackTo).Scan(&snap)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: ontology version %d", ErrNotFound, rollbackTo)
		}
		if err != nil {
			return nil, err
		}
		var sn SchemaSnapshot
		if err := json.Unmarshal([]byte(snap), &sn); err != nil {
			return nil, err
		}
		if err := restoreSnapshotTx(ctx, tx, sn); err != nil {
			return nil, err
		}
		res.RolledBackTo = rollbackTo
		if note == "" {
			note = fmt.Sprintf("rollback to version %d", rollbackTo)
		}
	} else {
		rows, err := tx.QueryContext(ctx, `SELECT `+proposalCols+` FROM onto_proposals WHERE status = 'approved' AND applied_version IS NULL AND workspace = '' ORDER BY decided_at, id`)
		if err != nil {
			return nil, err
		}
		var props []*OntoProposal
		for rows.Next() {
			p, err := scanProposal(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			props = append(props, p)
		}
		rows.Close()
		for _, p := range props {
			schema, err := loadSchema(ctx, tx)
			if err != nil {
				return nil, err
			}
			if errs, _ := CheckProposal(schema, p.Kind, p.Payload); len(errs) > 0 {
				return nil, fmt.Errorf("proposal %s: %s", p.ID, strings.Join(errs, "; "))
			}
			nf, ne, err := applySchemaProposalTx(ctx, tx, p)
			if err != nil {
				return nil, fmt.Errorf("proposal %s: %w", p.ID, err)
			}
			res.MigratedFacts += nf
			res.MigratedEntities += ne
			res.Applied = append(res.Applied, p.ID)
		}
	}
	schema, err := loadSchema(ctx, tx)
	if err != nil {
		return nil, err
	}
	var blocking []string
	for _, is := range ontology.ValidateSchema(schema) {
		if is.Severity == "error" {
			blocking = append(blocking, is.Message)
		}
	}
	if len(blocking) > 0 {
		return nil, fmt.Errorf("resulting schema is invalid: %s", strings.Join(blocking, "; "))
	}
	snap, err := json.Marshal(snapshotOf(schema))
	if err != nil {
		return nil, err
	}
	res.Version = schema.Version + 1
	if _, err := tx.ExecContext(ctx, `INSERT INTO onto_versions (version, published_by, note, snapshot_json, created_at) VALUES (?, ?, ?, ?, ?)`,
		res.Version, publisher, note, string(snap), time.Now().UTC()); err != nil {
		return nil, err
	}
	for _, id := range res.Applied {
		if _, err := tx.ExecContext(ctx, `UPDATE onto_proposals SET applied_version = ? WHERE id = ?`, res.Version, id); err != nil {
			return nil, err
		}
	}
	return res, tx.Commit()
}

func restoreSnapshotTx(ctx context.Context, tx *sql.Tx, sn SchemaSnapshot) error {
	now := time.Now().UTC()
	// Terms added after the snapshot are deprecated, not deleted, so existing facts keep resolving.
	keepC := map[string]bool{}
	for _, c := range sn.Classes {
		keepC[c.ID] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO onto_classes (id, iri, label_en, label_ja, comment, status, replaced_by, external, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET label_en=excluded.label_en, label_ja=excluded.label_ja, comment=excluded.comment, status=excluded.status, replaced_by=excluded.replaced_by, updated_at=excluded.updated_at`,
			c.ID, c.IRI, c.LabelEN, c.LabelJA, c.Comment, c.Status, c.ReplacedBy, boolInt(c.External), now, now); err != nil {
			return err
		}
	}
	keepP := map[string]bool{}
	for _, p := range sn.Properties {
		keepP[p.ID] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO onto_properties (id, iri, label_en, label_ja, comment, kind, domain_id, range_id, symmetric, transitive, irreflexive, acyclic, inverse_of, status, replaced_by, external, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET label_en=excluded.label_en, label_ja=excluded.label_ja, comment=excluded.comment, kind=excluded.kind, domain_id=excluded.domain_id, range_id=excluded.range_id,
			symmetric=excluded.symmetric, transitive=excluded.transitive, irreflexive=excluded.irreflexive, acyclic=excluded.acyclic, inverse_of=excluded.inverse_of, status=excluded.status, replaced_by=excluded.replaced_by, updated_at=excluded.updated_at`,
			p.ID, p.IRI, p.LabelEN, p.LabelJA, p.Comment, p.Kind, p.Domain, p.Range, boolInt(p.Symmetric), boolInt(p.Transitive), boolInt(p.Irreflexive), boolInt(p.Acyclic), p.InverseOf, p.Status, p.ReplacedBy, boolInt(p.External), now, now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM onto_subclass`); err != nil {
		return err
	}
	for _, c := range sn.Classes {
		for _, p := range c.Parents {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO onto_subclass (class_id, parent_id) VALUES (?, ?)`, c.ID, p); err != nil {
				return err
			}
		}
	}
	cur, err := loadSchema(ctx, tx)
	if err != nil {
		return err
	}
	for id := range cur.Classes {
		if !keepC[id] {
			if _, err := tx.ExecContext(ctx, `UPDATE onto_classes SET status = 'deprecated', updated_at = ? WHERE id = ?`, now, id); err != nil {
				return err
			}
		}
	}
	for id := range cur.Properties {
		if !keepP[id] {
			if _, err := tx.ExecContext(ctx, `UPDATE onto_properties SET status = 'deprecated', updated_at = ? WHERE id = ?`, now, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func applySchemaProposalTx(ctx context.Context, tx *sql.Tx, p *OntoProposal) (migratedFacts, migratedEntities int, err error) {
	now := time.Now().UTC()
	prefixes := OntologyPrefixes()
	switch p.Kind {
	case PropAddClass, PropUpdateClass, PropDeprecateClass:
		var c ClassChange
		if err := json.Unmarshal(p.Payload, &c); err != nil {
			return 0, 0, err
		}
		if p.Kind == PropAddClass {
			iri, err := prefixes.Expand(c.ID)
			if err != nil {
				return 0, 0, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO onto_classes (id, iri, label_en, label_ja, comment, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 'approved', ?, ?)`,
				c.ID, iri, deref(c.LabelEN), deref(c.LabelJA), deref(c.Comment), now, now); err != nil {
				return 0, 0, err
			}
		} else {
			sets := []string{"updated_at = ?"}
			args := []any{now}
			if c.LabelEN != nil {
				sets, args = append(sets, "label_en = ?"), append(args, *c.LabelEN)
			}
			if c.LabelJA != nil {
				sets, args = append(sets, "label_ja = ?"), append(args, *c.LabelJA)
			}
			if c.Comment != nil {
				sets, args = append(sets, "comment = ?"), append(args, *c.Comment)
			}
			if p.Kind == PropDeprecateClass {
				sets, args = append(sets, "status = 'deprecated'", "replaced_by = ?"), append(args, c.ReplacedBy)
			}
			args = append(args, c.ID)
			if _, err := tx.ExecContext(ctx, `UPDATE onto_classes SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
				return 0, 0, err
			}
		}
		if c.Parents != nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM onto_subclass WHERE class_id = ?`, c.ID); err != nil {
				return 0, 0, err
			}
			for _, par := range *c.Parents {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO onto_subclass (class_id, parent_id) VALUES (?, ?)`, c.ID, par); err != nil {
					return 0, 0, err
				}
			}
		}
		if p.Kind == PropDeprecateClass && c.Migrate {
			r, err := tx.ExecContext(ctx, `UPDATE graph_entities SET class_id = ?, updated_at = ? WHERE class_id = ?`, c.ReplacedBy, now, c.ID)
			if err != nil {
				return 0, 0, err
			}
			n, _ := r.RowsAffected()
			migratedEntities = int(n)
		}
	case PropAddProperty, PropUpdateProperty, PropDeprecateProperty:
		var pc PropertyChange
		if err := json.Unmarshal(p.Payload, &pc); err != nil {
			return 0, 0, err
		}
		if p.Kind == PropAddProperty {
			iri, err := prefixes.Expand(pc.ID)
			if err != nil {
				return 0, 0, err
			}
			kind := "object"
			if pc.Kind != nil {
				kind = *pc.Kind
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO onto_properties (id, iri, label_en, label_ja, comment, kind, domain_id, range_id, symmetric, transitive, irreflexive, acyclic, inverse_of, status, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'approved', ?, ?)`,
				pc.ID, iri, deref(pc.LabelEN), deref(pc.LabelJA), deref(pc.Comment), kind, deref(pc.Domain), deref(pc.Range),
				boolInt(derefB(pc.Symmetric)), boolInt(derefB(pc.Transitive)), boolInt(derefB(pc.Irreflexive)), boolInt(derefB(pc.Acyclic)), deref(pc.InverseOf), now, now); err != nil {
				return 0, 0, err
			}
		} else {
			sets := []string{"updated_at = ?"}
			args := []any{now}
			add := func(col string, v any) { sets, args = append(sets, col+" = ?"), append(args, v) }
			if pc.LabelEN != nil {
				add("label_en", *pc.LabelEN)
			}
			if pc.LabelJA != nil {
				add("label_ja", *pc.LabelJA)
			}
			if pc.Comment != nil {
				add("comment", *pc.Comment)
			}
			if pc.Kind != nil {
				add("kind", *pc.Kind)
			}
			if pc.Domain != nil {
				add("domain_id", *pc.Domain)
			}
			if pc.Range != nil {
				add("range_id", *pc.Range)
			}
			if pc.Symmetric != nil {
				add("symmetric", boolInt(*pc.Symmetric))
			}
			if pc.Transitive != nil {
				add("transitive", boolInt(*pc.Transitive))
			}
			if pc.Irreflexive != nil {
				add("irreflexive", boolInt(*pc.Irreflexive))
			}
			if pc.Acyclic != nil {
				add("acyclic", boolInt(*pc.Acyclic))
			}
			if pc.InverseOf != nil {
				add("inverse_of", *pc.InverseOf)
			}
			if p.Kind == PropDeprecateProperty {
				add("status", ontology.StatusDeprecated)
				add("replaced_by", pc.ReplacedBy)
			}
			args = append(args, pc.ID)
			if _, err := tx.ExecContext(ctx, `UPDATE onto_properties SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
				return 0, 0, err
			}
		}
		if p.Kind == PropDeprecateProperty && pc.Migrate {
			r, err := tx.ExecContext(ctx, `UPDATE graph_facts SET predicate_id = ? WHERE predicate_id = ? AND inferred = 0`, pc.ReplacedBy, pc.ID)
			if err != nil {
				return 0, 0, err
			}
			n, _ := r.RowsAffected()
			migratedFacts = int(n)
			if _, err := tx.ExecContext(ctx, `DELETE FROM graph_facts WHERE predicate_id = ? AND inferred = 1`, pc.ID); err != nil {
				return 0, 0, err
			}
		}
	default:
		return 0, 0, fmt.Errorf("not a schema proposal: %s", p.Kind)
	}
	return migratedFacts, migratedEntities, nil
}

func derefB(b *bool) bool { return b != nil && *b }

// TermImpact counts how a class or property is used, within the ACL.
type TermImpact struct {
	Term          string   `json:"term"`
	Entities      int      `json:"entities"`
	Facts         int      `json:"facts"`
	Subclasses    []string `json:"subclasses,omitempty"`
	Properties    []string `json:"properties_referencing,omitempty"`
	InverseOf     []string `json:"inverse_properties,omitempty"`
	PendingChange []string `json:"pending_proposals,omitempty"`
}

// OntologyImpact analyzes the impact of changing a term. Counts include only
// workspaces visible through acl, so they do not leak other workspaces' data.
func (s *Store) OntologyImpact(ctx context.Context, term string, acl *ACL) (*TermImpact, error) {
	schema, err := s.LoadSchema(ctx)
	if err != nil {
		return nil, err
	}
	imp := &TermImpact{Term: term}
	cond, args := acl.clause("workspace", "")
	if cond == "" {
		cond = "1=1"
	}
	if _, ok := schema.Classes[term]; ok {
		desc := schema.Descendants(term)
		imp.Subclasses = desc[1:]
		for _, p := range schema.Properties {
			if p.Domain == term || p.Range == term {
				imp.Properties = append(imp.Properties, p.ID)
			}
		}
		sort.Strings(imp.Properties)
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM graph_entities WHERE class_id = ? AND status != 'merged' AND `+cond, append([]any{term}, args...)...).Scan(&imp.Entities); err != nil {
			return nil, err
		}
	} else if _, ok := schema.Properties[term]; ok {
		for _, p := range schema.Properties {
			if p.InverseOf == term {
				imp.InverseOf = append(imp.InverseOf, p.ID)
			}
		}
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM graph_facts WHERE predicate_id = ? AND status IN ('proposed','approved') AND `+cond, append([]any{term}, args...)...).Scan(&imp.Facts); err != nil {
			return nil, err
		}
	} else {
		return nil, fmt.Errorf("%w: term %s", ErrNotFound, term)
	}
	pending, err := s.ListProposals(ctx, "pending", acl, 500)
	if err != nil {
		return nil, err
	}
	for _, p := range pending {
		if strings.Contains(string(p.Payload), `"`+term+`"`) {
			imp.PendingChange = append(imp.PendingChange, p.ID)
		}
	}
	return imp, nil
}
