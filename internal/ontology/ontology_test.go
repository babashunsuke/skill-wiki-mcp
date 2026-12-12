package ontology

import (
	"strings"
	"testing"
)

func testSchema() *Schema {
	return NewSchema(1, []Class{
		{ID: "swo:Technology"}, {ID: "swo:Software", Parents: []string{"swo:Technology"}},
		{ID: "swo:Framework", Parents: []string{"swo:Software"}}, {ID: "swo:Platform", Parents: []string{"swo:Technology"}},
		{ID: "swo:Skill"}, {ID: "swo:Policy", Parents: []string{"swo:Skill"}},
	}, []Property{
		{ID: "swo:dependsOn", Kind: "object", Transitive: true, Irreflexive: true, Acyclic: true, Status: StatusApproved},
		{ID: "swo:compatibleWith", Kind: "object", Symmetric: true, Status: StatusApproved},
		{ID: "swo:conflictsWith", Kind: "object", Symmetric: true, Status: StatusApproved},
		{ID: "swo:runsOn", Kind: "object", Range: "swo:Technology", Status: StatusApproved},
		{ID: "swo:governedBy", Kind: "object", Range: "swo:Policy", Status: StatusApproved},
		{ID: "swo:requiredBy", Kind: "object", InverseOf: "swo:requires", Status: StatusApproved},
		{ID: "swo:requires", Kind: "object", Status: StatusApproved},
		{ID: "swo:version", Kind: "datatype", Range: "xsd:string", Status: StatusApproved},
		{ID: "swo:old", Kind: "object", Status: StatusDeprecated, ReplacedBy: "swo:dependsOn"},
	})
}

func TestHierarchy(t *testing.T) {
	s := testSchema()
	if !s.IsSubClassOf("swo:Framework", "swo:Technology") || s.IsSubClassOf("swo:Technology", "swo:Framework") {
		t.Fatal("subclass closure is wrong")
	}
	d := s.Descendants("swo:Technology")
	if len(d) != 4 || d[0] != "swo:Technology" {
		t.Fatalf("descendants: %v", d)
	}
	if !s.SubclassCycle("swo:Technology", []string{"swo:Framework"}) {
		t.Fatal("cycle not detected")
	}
}

func TestReasoner(t *testing.T) {
	s := testSchema()
	facts := []Fact{
		{ID: "f1", Subject: "a", Predicate: "swo:dependsOn", Object: "b", Status: "approved"},
		{ID: "f2", Subject: "b", Predicate: "swo:dependsOn", Object: "c", Status: "approved"},
		{ID: "f3", Subject: "c", Predicate: "swo:dependsOn", Object: "d", Status: "approved"},
		{ID: "f4", Subject: "x", Predicate: "swo:compatibleWith", Object: "y", Status: "approved"},
		{ID: "f5", Subject: "p", Predicate: "swo:requires", Object: "q", Status: "approved"},
		{ID: "f6", Subject: "a", Predicate: "swo:dependsOn", Object: "z", Status: "proposed"}, // not a premise
	}
	inf, err := RuleReasoner{}.Infer(s, facts)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Inference{}
	for _, i := range inf {
		got[i.Subject+" "+i.Predicate+" "+i.Object] = i
	}
	for _, want := range []string{"a swo:dependsOn c", "a swo:dependsOn d", "b swo:dependsOn d", "y swo:compatibleWith x", "q swo:requiredBy p"} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing inference %q in %v", want, got)
		}
	}
	if _, ok := got["a swo:dependsOn z"]; ok {
		t.Error("proposed facts must not be premises")
	}
	if i := got["a swo:dependsOn c"]; i.Rule != RuleTransitive || len(i.Justification) != 2 {
		t.Errorf("bad justification: %+v", i)
	}
	if len(inf) != 5 {
		t.Errorf("unexpected inference count %d: %v", len(inf), got)
	}
}

func TestValidateFacts(t *testing.T) {
	s := testSchema()
	ents := map[string]Entity{
		"gst": {ID: "gst", Class: "swo:Framework", Label: "GStreamer"},
		"ubu": {ID: "ubu", Class: "swo:Platform", Label: "Ubuntu"},
		"sk":  {ID: "sk", Class: "swo:Skill", Label: "build"},
		"pol": {ID: "pol", Class: "swo:Policy", Label: "no upload"},
	}
	facts := []Fact{
		{ID: "ok1", Subject: "gst", Predicate: "swo:runsOn", Object: "ubu", Status: "approved"},
		{ID: "ok2", Subject: "sk", Predicate: "swo:governedBy", Object: "pol", Status: "approved"},
		{ID: "bad-range", Subject: "gst", Predicate: "swo:governedBy", Object: "ubu", Status: "proposed"},
		{ID: "bad-prop", Subject: "gst", Predicate: "swo:likes", Object: "ubu", Status: "proposed"},
		{ID: "bad-lit", Subject: "gst", Predicate: "swo:version", Object: "ubu", Status: "proposed"},
		{ID: "self", Subject: "gst", Predicate: "swo:dependsOn", Object: "gst", Status: "proposed"},
		{ID: "c1", Subject: "sk", Predicate: "swo:dependsOn", Object: "gst", Status: "approved"},
		{ID: "c2", Subject: "gst", Predicate: "swo:dependsOn", Object: "sk", Status: "proposed"},
		{ID: "x1", Subject: "gst", Predicate: "swo:compatibleWith", Object: "ubu", Status: "approved"},
		{ID: "x2", Subject: "ubu", Predicate: "swo:conflictsWith", Object: "gst", Status: "approved"},
		{ID: "dep", Subject: "gst", Predicate: "swo:old", Object: "ubu", Status: "proposed"},
		{ID: "dangling", Subject: "gst", Predicate: "swo:requires", Object: "nope", Status: "proposed"},
	}
	codes := map[string]bool{}
	for _, is := range ValidateFacts(s, ents, facts) {
		codes[is.Code+":"+is.FactID] = true
	}
	for _, want := range []string{"range_violation:bad-range", "unknown_property:bad-prop", "literal_expected:bad-lit", "irreflexive:self",
		"contradiction:x2", "deprecated_property:dep", "dangling_object:dangling"} {
		if !codes[want] {
			t.Errorf("missing issue %s in %v", want, codes)
		}
	}
	cycle := false
	for k := range codes {
		if strings.HasPrefix(k, "cycle:") {
			cycle = true
		}
		if strings.HasSuffix(k, ":ok1") || strings.HasSuffix(k, ":ok2") {
			t.Errorf("valid fact flagged: %s", k)
		}
	}
	if !cycle {
		t.Error("dependsOn cycle not detected")
	}
}

func TestValidateSchema(t *testing.T) {
	s := testSchema()
	s.Classes["swo:Technology"].Parents = []string{"swo:Framework"}
	s.Properties["swo:runsOn"].Range = "swo:Nope"
	codes := map[string]bool{}
	for _, is := range ValidateSchema(s) {
		codes[is.Code] = true
	}
	if !codes["subclass_cycle"] || !codes["unknown_range"] {
		t.Fatalf("schema issues not found: %v", codes)
	}
}
