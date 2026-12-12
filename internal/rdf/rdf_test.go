package rdf

import (
	"strings"
	"testing"
)

func TestTurtleRoundTrip(t *testing.T) {
	src := `@prefix ex: <http://example.org/> .
@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
PREFIX skos: <http://www.w3.org/2004/02/skos/core#>
# comment
ex:GStreamer a ex:Framework ;
    rdfs:label "GStreamer"@en, "ジーストリーマー"@ja ;
    ex:version "1.24" ;
    ex:stars 42 ;
    ex:ok true ;
    ex:note """multi
line "quoted" text""" ;
    ex:runsOn <http://example.org/Linux> .
_:b1 ex:uses ex:GStreamer .
ex:x skos:prefLabel 'single é' .
`
	triples, prefixes, err := ParseTurtle(src)
	if err != nil {
		t.Fatal(err)
	}
	if prefixes["ex"] != "http://example.org/" || len(triples) != 10 {
		t.Fatalf("got %d triples, prefixes %v", len(triples), prefixes)
	}
	var b strings.Builder
	WriteTurtle(&b, Standard(Prefixes{"ex": "http://example.org/"}), triples)
	again, _, err := ParseTurtle(b.String())
	if err != nil {
		t.Fatalf("re-parse: %v\n%s", err, b.String())
	}
	if len(again) != len(triples) {
		t.Fatalf("round trip lost triples: %d -> %d\n%s", len(triples), len(again), b.String())
	}
	seen := map[string]bool{}
	for _, tr := range again {
		seen[termKey(tr.S)+termKey(tr.P)+termKey(tr.O)] = true
	}
	for _, tr := range triples {
		if !seen[termKey(tr.S)+termKey(tr.P)+termKey(tr.O)] {
			t.Errorf("missing after round trip: %+v", tr)
		}
	}
}

func TestTurtleErrors(t *testing.T) {
	for _, src := range []string{
		`ex:a ex:b ex:c .`, // undeclared prefix
		`@prefix ex: <http://e/> . ex:a ex:b [ ex:c ex:d ] .`, // anonymous blank node
		`@prefix ex: <http://e/> . ex:a ex:b "unterminated .`,
		`@prefix ex: <http://e/> . ex:a ex:b ex:c`, // missing dot
	} {
		if _, _, err := ParseTurtle(src); err == nil {
			t.Errorf("expected an error for %q", src)
		}
	}
}

func TestPrefixes(t *testing.T) {
	p := Standard(Prefixes{"swo": "urn:skill-wiki:onto:"})
	iri, err := p.Expand("swo:Technology")
	if err != nil || iri != "urn:skill-wiki:onto:Technology" {
		t.Fatalf("expand: %q %v", iri, err)
	}
	if c, ok := p.Compact(NSPROV + "Entity"); !ok || c != "prov:Entity" {
		t.Fatalf("compact: %q", c)
	}
}
