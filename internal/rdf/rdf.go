// Package rdf provides a small RDF data model with a Turtle writer and a
// parser for a documented subset of Turtle (W3C RDF 1.1 Turtle).
//
// Supported when reading: @prefix / PREFIX, @base / BASE, absolute and
// relative IRIs, prefixed names, the 'a' keyword, ';' and ',' lists,
// labelled blank nodes (_:b1), string literals ("..." and """...""", with
// escapes) with language tags or datatypes, integers, decimals, booleans,
// and comments. Not supported: anonymous blank nodes ([ ... ]) and
// collections (( ... )); they are reported as errors.
package rdf

import (
	"fmt"
	"sort"
	"strings"
)

// Well-known namespaces.
const (
	NSRDF     = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	NSRDFS    = "http://www.w3.org/2000/01/rdf-schema#"
	NSOWL     = "http://www.w3.org/2002/07/owl#"
	NSXSD     = "http://www.w3.org/2001/XMLSchema#"
	NSSKOS    = "http://www.w3.org/2004/02/skos/core#"
	NSPROV    = "http://www.w3.org/ns/prov#"
	NSDCTERMS = "http://purl.org/dc/terms/"
	NSSH      = "http://www.w3.org/ns/shacl#"
)

// TermKind distinguishes IRIs, blank nodes, and literals.
type TermKind int

const (
	IRI TermKind = iota
	Blank
	Literal
)

// Term is an RDF term.
type Term struct {
	Kind     TermKind
	Value    string // IRI, blank node label, or literal lexical form
	Lang     string
	Datatype string // full IRI; empty means xsd:string
}

// NewIRI returns an IRI term.
func NewIRI(v string) Term { return Term{Kind: IRI, Value: v} }

// NewLiteral returns a plain string literal, with an optional language tag.
func NewLiteral(v, lang string) Term { return Term{Kind: Literal, Value: v, Lang: lang} }

// NewTyped returns a typed literal.
func NewTyped(v, datatype string) Term { return Term{Kind: Literal, Value: v, Datatype: datatype} }

// Triple is an RDF triple.
type Triple struct {
	S, P, O Term
}

// Prefixes maps prefix names to namespace IRIs.
type Prefixes map[string]string

// Standard returns the prefixes this service uses in exports.
func Standard(extra Prefixes) Prefixes {
	p := Prefixes{
		"rdf": NSRDF, "rdfs": NSRDFS, "owl": NSOWL, "xsd": NSXSD, "skos": NSSKOS,
		"prov": NSPROV, "dcterms": NSDCTERMS, "sh": NSSH,
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

// Expand turns a CURIE (prefix:local) into a full IRI. Strings that are
// already absolute IRIs (contain "://" or start with "urn:") are returned as is.
func (p Prefixes) Expand(curie string) (string, error) {
	if strings.Contains(curie, "://") {
		return curie, nil
	}
	pre, local, ok := strings.Cut(curie, ":")
	if !ok {
		return "", fmt.Errorf("not a CURIE or IRI: %q", curie)
	}
	ns, ok := p[pre]
	if !ok {
		if pre == "urn" {
			return curie, nil
		}
		return "", fmt.Errorf("unknown prefix %q in %q", pre, curie)
	}
	return ns + local, nil
}

// Compact turns a full IRI into a CURIE when a prefix matches (longest namespace wins).
func (p Prefixes) Compact(iri string) (string, bool) {
	best, bestNS := "", ""
	for pre, ns := range p {
		if strings.HasPrefix(iri, ns) && len(ns) > len(bestNS) {
			local := iri[len(ns):]
			if validLocal(local) {
				best, bestNS = pre+":"+local, ns
			}
		}
	}
	return best, best != ""
}

func validLocal(s string) bool {
	if s == "" {
		return true
	}
	for i, r := range s {
		ok := r == '_' || r == '-' || r == '.' || r == ':' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 0x7f
		if !ok || (i == len(s)-1 && r == '.') || (i == 0 && (r == '-' || r == '.')) {
			return false
		}
	}
	return true
}

// WriteTurtle serializes triples as Turtle, grouped by subject and sorted for
// stable output.
func WriteTurtle(b *strings.Builder, prefixes Prefixes, triples []Triple) {
	names := make([]string, 0, len(prefixes))
	for k := range prefixes {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		fmt.Fprintf(b, "@prefix %s: <%s> .\n", k, prefixes[k])
	}
	b.WriteString("\n")

	bySubject := map[string][]Triple{}
	var subjects []string
	for _, t := range triples {
		k := termKey(t.S)
		if _, ok := bySubject[k]; !ok {
			subjects = append(subjects, k)
		}
		bySubject[k] = append(bySubject[k], t)
	}
	sort.Strings(subjects)
	for _, sk := range subjects {
		ts := bySubject[sk]
		sort.SliceStable(ts, func(i, j int) bool {
			pi, pj := ts[i].P.Value, ts[j].P.Value
			if (pi == NSRDF+"type") != (pj == NSRDF+"type") {
				return pi == NSRDF+"type"
			}
			if pi != pj {
				return pi < pj
			}
			return termKey(ts[i].O) < termKey(ts[j].O)
		})
		b.WriteString(format(prefixes, ts[0].S))
		for i, t := range ts {
			sep := " ;\n    "
			if i == 0 {
				sep = "\n    "
			}
			b.WriteString(sep)
			if t.P.Value == NSRDF+"type" {
				b.WriteString("a")
			} else {
				b.WriteString(format(prefixes, t.P))
			}
			b.WriteString(" ")
			b.WriteString(format(prefixes, t.O))
		}
		b.WriteString(" .\n\n")
	}
}

func termKey(t Term) string {
	return fmt.Sprintf("%d|%s|%s|%s", t.Kind, t.Value, t.Lang, t.Datatype)
}

func format(p Prefixes, t Term) string {
	switch t.Kind {
	case IRI:
		if c, ok := p.Compact(t.Value); ok {
			return c
		}
		return "<" + escapeIRI(t.Value) + ">"
	case Blank:
		return "_:" + t.Value
	default:
		s := `"` + escapeString(t.Value) + `"`
		if t.Lang != "" {
			return s + "@" + t.Lang
		}
		if t.Datatype != "" && t.Datatype != NSXSD+"string" {
			if c, ok := p.Compact(t.Datatype); ok {
				return s + "^^" + c
			}
			return s + "^^<" + escapeIRI(t.Datatype) + ">"
		}
		return s
	}
}

func escapeIRI(s string) string {
	r := strings.NewReplacer(">", "%3E", "<", "%3C", " ", "%20", `"`, "%22", "{", "%7B", "}", "%7D", "|", "%7C", "\\", "%5C", "^", "%5E", "`", "%60")
	return r.Replace(s)
}

func escapeString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return r.Replace(s)
}
