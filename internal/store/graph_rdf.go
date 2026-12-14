package store

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
	"github.com/babashunsuke/skill-wiki-mcp/internal/rdf"
)

// IRIs used in exports.
const (
	DomainSchemeIRI = "urn:skill-wiki:domains"
	nsFact          = "urn:skill-wiki:fact:"
	nsSkill         = "urn:skill-wiki:skill:"
	nsWiki          = "urn:skill-wiki:wiki:"
	nsAgent         = "urn:skill-wiki:agent:"
)

func escSeg(s string) string {
	parts := strings.Split(s, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// EntityNamespace is the IRI prefix of a workspace's entities.
func EntityNamespace(workspace string) string {
	return "urn:skill-wiki:ws:" + url.PathEscape(workspace) + ":e:"
}

// EntityIRI returns the IRI of an entity.
func EntityIRI(e *GraphEntity) string { return EntityNamespace(e.Workspace) + escSeg(e.Key) }

func lit(v, lang string) rdf.Term { return rdf.NewLiteral(v, lang) }

func iri(v string) rdf.Term { return rdf.NewIRI(v) }

// SchemaTriples renders the ontology as RDFS/OWL triples.
func SchemaTriples(schema *ontology.Schema) []rdf.Triple {
	p := OntologyPrefixes()
	exp := func(curie string) rdf.Term {
		v, err := p.Expand(curie)
		if err != nil {
			v = curie
		}
		return iri(v)
	}
	var ts []rdf.Triple
	add := func(s, pr, o rdf.Term) { ts = append(ts, rdf.Triple{S: s, P: pr, O: o}) }
	typ := iri(rdf.NSRDF + "type")
	ont := iri(strings.TrimSuffix(NSOnto, ":"))
	add(ont, typ, iri(rdf.NSOWL+"Ontology"))
	add(ont, iri(rdf.NSOWL+"versionInfo"), lit(fmt.Sprint(schema.Version), ""))
	labels := func(s rdf.Term, en, ja, comment string) {
		if en != "" {
			add(s, iri(rdf.NSRDFS+"label"), lit(en, "en"))
		}
		if ja != "" {
			add(s, iri(rdf.NSRDFS+"label"), lit(ja, "ja"))
		}
		if comment != "" {
			add(s, iri(rdf.NSRDFS+"comment"), lit(comment, "en"))
		}
	}
	for _, c := range schema.Classes {
		s := iri(c.IRI)
		if c.External {
			// Reused terms are referenced, not redefined.
			add(s, iri(rdf.NSRDFS+"isDefinedBy"), iri(strings.TrimRight(c.IRI[:strings.LastIndexAny(c.IRI, "#/")+1], "#")))
		} else {
			add(s, typ, iri(rdf.NSOWL+"Class"))
			labels(s, c.LabelEN, c.LabelJA, c.Comment)
		}
		for _, par := range c.Parents {
			add(s, iri(rdf.NSRDFS+"subClassOf"), exp(par))
		}
		if c.Status == ontology.StatusDeprecated {
			add(s, iri(rdf.NSOWL+"deprecated"), rdf.NewTyped("true", rdf.NSXSD+"boolean"))
			if c.ReplacedBy != "" {
				add(s, iri(rdf.NSDCTERMS+"isReplacedBy"), exp(c.ReplacedBy))
			}
		}
	}
	for _, pr := range schema.Properties {
		s := iri(pr.IRI)
		if pr.External {
			add(s, iri(rdf.NSRDFS+"isDefinedBy"), iri(strings.TrimRight(pr.IRI[:strings.LastIndexAny(pr.IRI, "#/")+1], "#")))
			continue
		}
		if pr.Kind == "datatype" {
			add(s, typ, iri(rdf.NSOWL+"DatatypeProperty"))
		} else {
			add(s, typ, iri(rdf.NSOWL+"ObjectProperty"))
		}
		labels(s, pr.LabelEN, pr.LabelJA, pr.Comment)
		if pr.Symmetric {
			add(s, typ, iri(rdf.NSOWL+"SymmetricProperty"))
		}
		if pr.Transitive {
			add(s, typ, iri(rdf.NSOWL+"TransitiveProperty"))
		}
		if pr.Irreflexive {
			add(s, typ, iri(rdf.NSOWL+"IrreflexiveProperty"))
		}
		if pr.Domain != "" {
			add(s, iri(rdf.NSRDFS+"domain"), exp(pr.Domain))
		}
		if pr.Range != "" {
			add(s, iri(rdf.NSRDFS+"range"), exp(pr.Range))
		}
		if pr.InverseOf != "" {
			add(s, iri(rdf.NSOWL+"inverseOf"), exp(pr.InverseOf))
		}
		if pr.Status == ontology.StatusDeprecated {
			add(s, iri(rdf.NSOWL+"deprecated"), rdf.NewTyped("true", rdf.NSXSD+"boolean"))
			if pr.ReplacedBy != "" {
				add(s, iri(rdf.NSDCTERMS+"isReplacedBy"), exp(pr.ReplacedBy))
			}
		}
	}
	return ts
}

// DomainTriples renders knowledge domains as a SKOS concept scheme. Domain IDs
// are kept as the concepts' local names.
func DomainTriples(domains []Domain) []rdf.Triple {
	var ts []rdf.Triple
	add := func(s, p, o rdf.Term) { ts = append(ts, rdf.Triple{S: s, P: p, O: o}) }
	typ := iri(rdf.NSRDF + "type")
	scheme := iri(DomainSchemeIRI)
	add(scheme, typ, iri(rdf.NSSKOS+"ConceptScheme"))
	add(scheme, iri(rdf.NSSKOS+"prefLabel"), lit("Knowledge domains", "en"))
	add(scheme, iri(rdf.NSSKOS+"prefLabel"), lit("ナレッジドメイン", "ja"))
	for _, d := range domains {
		c := iri(NSDomain + url.PathEscape(d.ID))
		add(c, typ, iri(rdf.NSSKOS+"Concept"))
		add(c, iri(rdf.NSSKOS+"inScheme"), scheme)
		add(c, iri(rdf.NSSKOS+"notation"), lit(d.ID, ""))
		en := d.LabelEN
		if en == "" {
			en = d.Name
		}
		add(c, iri(rdf.NSSKOS+"prefLabel"), lit(en, "en"))
		if d.LabelJA != "" {
			add(c, iri(rdf.NSSKOS+"prefLabel"), lit(d.LabelJA, "ja"))
		}
		for _, a := range d.Aliases {
			add(c, iri(rdf.NSSKOS+"altLabel"), lit(a, ""))
		}
		if d.Description != "" {
			add(c, iri(rdf.NSSKOS+"definition"), lit(d.Description, ""))
		}
		if d.ParentID == "" {
			add(c, iri(rdf.NSSKOS+"topConceptOf"), scheme)
		} else {
			// skos:broader is a category relation, not rdfs:subClassOf.
			add(c, iri(rdf.NSSKOS+"broader"), iri(NSDomain+url.PathEscape(d.ParentID)))
		}
		for _, r := range d.Related {
			add(c, iri(rdf.NSSKOS+"related"), iri(NSDomain+url.PathEscape(r)))
		}
	}
	return ts
}

// GraphExportOptions controls ExportGraphTriples.
type GraphExportOptions struct {
	IncludeProvenance bool // reified statements with PROV-O provenance
	IncludeInferred   bool // inferred facts appear only as reified statements, never as plain triples
}

// GraphTriples renders a graph view as triples. Only approved explicit facts
// become plain triples; proposed and inferred facts appear (when included in
// the view and options) as reified rdf:Statements with their status.
func GraphTriples(schema *ontology.Schema, g *GraphView, opt GraphExportOptions) []rdf.Triple {
	p := OntologyPrefixes()
	exp := func(curie string) rdf.Term {
		v, err := p.Expand(curie)
		if err != nil {
			v = curie
		}
		return iri(v)
	}
	var ts []rdf.Triple
	add := func(s, pr, o rdf.Term) { ts = append(ts, rdf.Triple{S: s, P: pr, O: o}) }
	typ := iri(rdf.NSRDF + "type")
	ids := make([]string, 0, len(g.Entities))
	for id := range g.Entities {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e := g.Entities[id]
		s := iri(EntityIRI(e))
		add(s, typ, exp(e.Class))
		add(s, iri(rdf.NSRDFS+"label"), lit(e.Label, ""))
		if e.LabelJA != "" {
			add(s, iri(rdf.NSRDFS+"label"), lit(e.LabelJA, "ja"))
		}
		for _, a := range e.Aliases {
			add(s, iri(rdf.NSSKOS+"altLabel"), lit(a, ""))
		}
		if e.Description != "" {
			add(s, iri(rdf.NSRDFS+"comment"), lit(e.Description, ""))
		}
		if e.SameAs != "" {
			add(s, iri(rdf.NSOWL+"sameAs"), iri(e.SameAs))
		}
		switch e.RefKind {
		case "skill":
			add(s, iri(rdf.NSRDFS+"seeAlso"), iri(nsSkill+url.PathEscape(e.RefID)))
		case "wiki":
			add(s, iri(rdf.NSRDFS+"seeAlso"), iri(nsWiki+url.PathEscape(e.RefID)))
		}
	}
	for _, f := range g.Facts {
		if f.Inferred && !opt.IncludeInferred {
			continue
		}
		subj := iri(EntityIRI(g.Entities[f.Subject]))
		pred := exp(f.Predicate)
		var obj rdf.Term
		if f.Literal != nil {
			obj = rdf.Term{Kind: rdf.Literal, Value: *f.Literal, Lang: f.LiteralLang, Datatype: f.LiteralDatatype}
			if obj.Datatype != "" {
				if v, err := p.Expand(obj.Datatype); err == nil {
					obj.Datatype = v
				}
			}
		} else {
			obj = iri(EntityIRI(g.Entities[f.Object]))
		}
		plain := f.Status == GraphApproved && !f.Inferred
		if plain {
			add(subj, pred, obj)
		}
		if !opt.IncludeProvenance {
			continue
		}
		st := iri(nsFact + url.PathEscape(f.ID))
		add(st, typ, iri(rdf.NSRDF+"Statement"))
		add(st, iri(rdf.NSRDF+"subject"), subj)
		add(st, iri(rdf.NSRDF+"predicate"), pred)
		add(st, iri(rdf.NSRDF+"object"), obj)
		add(st, exp("swo:status"), lit(f.Status, ""))
		add(st, exp("swo:verification"), lit(f.Verification, ""))
		add(st, iri(rdf.NSPROV+"generatedAtTime"), rdf.NewTyped(f.CreatedAt.UTC().Format(time.RFC3339), rdf.NSXSD+"dateTime"))
		if f.CreatedBy != "" {
			add(st, iri(rdf.NSPROV+"wasAttributedTo"), iri(nsAgent+url.PathEscape(f.CreatedBy)))
		}
		switch f.SourceKind {
		case "skill":
			add(st, iri(rdf.NSPROV+"wasDerivedFrom"), iri(nsSkill+url.PathEscape(f.SourceID)))
		case "wiki":
			add(st, iri(rdf.NSPROV+"wasDerivedFrom"), iri(nsWiki+url.PathEscape(f.SourceID)))
		case "":
		default:
			if f.SourceID != "" {
				add(st, exp("swo:source"), lit(f.SourceKind+":"+f.SourceID, ""))
			}
		}
		if f.SourceVersion != "" {
			add(st, exp("swo:sourceVersion"), lit(f.SourceVersion, ""))
		}
		if f.Evidence != "" {
			add(st, exp("swo:evidence"), lit(f.Evidence, ""))
		}
		for _, v := range f.SoftwareVersions {
			add(st, exp("swo:softwareVersion"), lit(v, ""))
		}
		for _, h := range f.Hardware {
			add(st, exp("swo:hardware"), lit(h, ""))
		}
		keys := make([]string, 0, len(f.Conditions))
		for k := range f.Conditions {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			add(st, exp("swo:condition"), lit(k+"="+f.Conditions[k], ""))
		}
		if f.ValidFrom != nil {
			add(st, exp("swo:validFrom"), rdf.NewTyped(f.ValidFrom.UTC().Format(time.RFC3339), rdf.NSXSD+"dateTime"))
		}
		if f.ValidTo != nil {
			add(st, exp("swo:validTo"), rdf.NewTyped(f.ValidTo.UTC().Format(time.RFC3339), rdf.NSXSD+"dateTime"))
		}
		if f.Inferred {
			add(st, exp("swo:inferredByRule"), lit(f.Rule, ""))
			for _, j := range f.Justification {
				add(st, iri(rdf.NSPROV+"wasDerivedFrom"), iri(nsFact+url.PathEscape(j)))
			}
		}
	}
	return ts
}

// ExportTurtle serializes triples with the service's prefixes.
func ExportTurtle(triples []rdf.Triple, extra rdf.Prefixes) string {
	var b strings.Builder
	prefixes := OntologyPrefixes()
	for k, v := range extra {
		prefixes[k] = v
	}
	rdf.WriteTurtle(&b, prefixes, triples)
	return b.String()
}

// ImportReport summarizes a Turtle import.
type ImportReport struct {
	Triples  int            `json:"triples"`
	Proposed *ProposeResult `json:"proposed,omitempty"`
	Skipped  []string       `json:"skipped,omitempty"`
}

// ImportGraphTurtle reads Turtle and records its statements as fact proposals
// in one workspace. Classes and properties are matched by IRI against the
// ontology; unknown terms are skipped and listed (propose them first).
// Entities are matched by this workspace's entity IRIs, by owl:sameAs, or by label.
func (s *Store) ImportGraphTurtle(ctx context.Context, workspace, src, creator string, acl *ACL) (*ImportReport, error) {
	s.refreshForRead(ctx, workspace)
	triples, _, err := rdf.ParseTurtle(src)
	if err != nil {
		return nil, err
	}
	if len(triples) > 5000 {
		return nil, fmt.Errorf("at most 5000 triples per import (got %d)", len(triples))
	}
	schema, err := s.LoadSchema(ctx)
	if err != nil {
		return nil, err
	}
	classByIRI := map[string]string{}
	for _, c := range schema.Classes {
		classByIRI[c.IRI] = c.ID
	}
	propByIRI := map[string]*ontology.Property{}
	for _, p := range schema.Properties {
		propByIRI[p.IRI] = p
	}
	rep := &ImportReport{Triples: len(triples)}
	type info struct {
		class, label, labelJA, desc string
		aliases                     []string
	}
	infos := map[string]*info{}
	get := func(t rdf.Term) *info {
		k := t.Value
		if infos[k] == nil {
			infos[k] = &info{}
		}
		return infos[k]
	}
	// Reified statements (rdf:Statement, e.g. our own provenance export) are
	// annotations about facts, not facts: none of their triples is imported,
	// including prov:wasDerivedFrom, which is also an ontology property.
	statements := map[string]bool{}
	for _, t := range triples {
		if t.P.Value == rdf.NSRDF+"type" && t.O.Value == rdf.NSRDF+"Statement" {
			statements[t.S.Value] = true
		}
	}
	var factTriples []rdf.Triple
	for _, t := range triples {
		if t.S.Kind == rdf.Blank {
			rep.Skipped = append(rep.Skipped, "blank-node subject skipped: _:"+t.S.Value)
			continue
		}
		if statements[t.S.Value] {
			continue
		}
		switch t.P.Value {
		case rdf.NSRDF + "type":
			if c, ok := classByIRI[t.O.Value]; ok {
				get(t.S).class = c
			} else if t.O.Value != rdf.NSRDF+"Statement" {
				rep.Skipped = append(rep.Skipped, fmt.Sprintf("unknown class <%s> for <%s>; propose it with ontology_propose", t.O.Value, t.S.Value))
			}
		case rdf.NSRDFS + "label", rdf.NSSKOS + "prefLabel":
			in := get(t.S)
			if t.O.Lang == "ja" {
				in.labelJA = t.O.Value
			} else if in.label == "" || t.O.Lang == "en" {
				if in.label != "" {
					in.aliases = append(in.aliases, in.label)
				}
				in.label = t.O.Value
			} else {
				in.aliases = append(in.aliases, t.O.Value)
			}
		case rdf.NSSKOS + "altLabel":
			get(t.S).aliases = append(get(t.S).aliases, t.O.Value)
		case rdf.NSRDFS + "comment", rdf.NSSKOS + "definition":
			get(t.S).desc = t.O.Value
		case rdf.NSOWL + "sameAs", rdf.NSRDFS + "seeAlso":
		case rdf.NSRDF + "subject", rdf.NSRDF + "predicate", rdf.NSRDF + "object":
			// Reified statements (e.g. our own provenance export) are not re-imported as facts.
		default:
			if _, ok := propByIRI[t.P.Value]; ok {
				factTriples = append(factTriples, t)
			} else if !strings.HasPrefix(t.P.Value, NSOnto) && !strings.HasPrefix(t.P.Value, rdf.NSPROV) {
				rep.Skipped = append(rep.Skipped, fmt.Sprintf("unknown property <%s>; propose it with ontology_propose", t.P.Value))
			}
		}
	}
	ns := EntityNamespace(workspace)
	ref := func(t rdf.Term) EntityRef {
		if strings.HasPrefix(t.Value, ns) {
			key, err := url.PathUnescape(strings.TrimPrefix(t.Value, ns))
			if err == nil {
				return EntityRef{ID: EntityID(workspace, key)}
			}
		}
		in := infos[t.Value]
		if in == nil {
			in = &info{}
		}
		label := in.label
		if label == "" {
			label = localName(t.Value)
		}
		return EntityRef{Label: label, LabelJA: in.labelJA, Class: in.class, Description: in.desc, Aliases: in.aliases, SameAs: t.Value}
	}
	var inputs []FactInput
	for _, t := range factTriples {
		p := propByIRI[t.P.Value]
		in := FactInput{Subject: ref(t.S), Predicate: p.ID, Provenance: Provenance{SourceKind: "import", Evidence: "turtle import"}}
		if t.O.Kind == rdf.Literal {
			v := t.O.Value
			in.Literal, in.LiteralLang = &v, t.O.Lang
			if t.O.Datatype != "" && t.O.Datatype != rdf.NSXSD+"string" {
				in.LiteralDatatype = t.O.Datatype
				if c, ok := OntologyPrefixes().Compact(t.O.Datatype); ok {
					in.LiteralDatatype = c
				}
			}
		} else {
			o := ref(t.O)
			in.Object = &o
		}
		inputs = append(inputs, in)
	}
	if len(inputs) == 0 {
		return rep, nil
	}
	rep.Proposed, err = s.proposeFacts(ctx, workspace, inputs, creator, "import", acl)
	return rep, err
}

func localName(iri string) string {
	i := strings.LastIndexAny(iri, "/#:")
	if i >= 0 && i < len(iri)-1 {
		if v, err := url.PathUnescape(iri[i+1:]); err == nil {
			return v
		}
		return iri[i+1:]
	}
	return iri
}
