// Package ontology holds the in-memory ontology model, a rule-based reasoner,
// and constraint checks. It does not depend on storage: the store loads a
// Schema and facts, and this package computes inferences and issues.
//
// Scope (stated plainly, not claimed as conformance):
//   - Schema: RDFS classes with rdfs:subClassOf, properties with
//     rdfs:domain / rdfs:range, and the OWL property characteristics
//     owl:SymmetricProperty, owl:TransitiveProperty, owl:IrreflexiveProperty,
//     and owl:inverseOf.
//   - Reasoning: a subset of OWL 2 RL rules (prp-symp, prp-trp, prp-inv1/2,
//     cax-sco for class membership queries). It is not a complete OWL 2 RL
//     reasoner and does not implement the OWL Direct Semantics.
//   - Validation: SHACL-like checks (class of subject/object against
//     domain/range, literal vs. resource, irreflexivity, acyclicity,
//     deprecated terms, contradictions). It is not a SHACL processor.
package ontology

import "sort"

// Status values for schema terms.
const (
	StatusApproved   = "approved"
	StatusDeprecated = "deprecated"
)

// Class is an ontology class.
type Class struct {
	ID         string   `json:"id"`
	IRI        string   `json:"iri"`
	LabelEN    string   `json:"label_en,omitempty"`
	LabelJA    string   `json:"label_ja,omitempty"`
	Comment    string   `json:"comment,omitempty"`
	Parents    []string `json:"parents,omitempty"`
	Status     string   `json:"status"`
	ReplacedBy string   `json:"replaced_by,omitempty"`
	External   bool     `json:"external,omitempty"`
}

// Property is an ontology property.
type Property struct {
	ID          string `json:"id"`
	IRI         string `json:"iri"`
	LabelEN     string `json:"label_en,omitempty"`
	LabelJA     string `json:"label_ja,omitempty"`
	Comment     string `json:"comment,omitempty"`
	Kind        string `json:"kind"` // object | datatype
	Domain      string `json:"domain,omitempty"`
	Range       string `json:"range,omitempty"`
	Symmetric   bool   `json:"symmetric,omitempty"`
	Transitive  bool   `json:"transitive,omitempty"`
	Irreflexive bool   `json:"irreflexive,omitempty"`
	Acyclic     bool   `json:"acyclic,omitempty"`
	InverseOf   string `json:"inverse_of,omitempty"`
	Status      string `json:"status"`
	ReplacedBy  string `json:"replaced_by,omitempty"`
	External    bool   `json:"external,omitempty"`
}

// Schema is a loaded ontology.
type Schema struct {
	Version    int                  `json:"version"`
	Classes    map[string]*Class    `json:"classes"`
	Properties map[string]*Property `json:"properties"`
}

// NewSchema builds a schema from lists.
func NewSchema(version int, classes []Class, props []Property) *Schema {
	s := &Schema{Version: version, Classes: map[string]*Class{}, Properties: map[string]*Property{}}
	for i := range classes {
		c := classes[i]
		s.Classes[c.ID] = &c
	}
	for i := range props {
		p := props[i]
		s.Properties[p.ID] = &p
	}
	return s
}

// Ancestors returns the class and all its superclasses (cycle-safe).
func (s *Schema) Ancestors(id string) []string {
	seen := map[string]bool{}
	var out []string
	var walk func(string)
	walk = func(c string) {
		if seen[c] {
			return
		}
		seen[c] = true
		out = append(out, c)
		if cl, ok := s.Classes[c]; ok {
			for _, p := range cl.Parents {
				walk(p)
			}
		}
	}
	walk(id)
	return out
}

// IsSubClassOf reports whether a is b or a (transitive) subclass of b.
func (s *Schema) IsSubClassOf(a, b string) bool {
	if b == "" {
		return true
	}
	for _, c := range s.Ancestors(a) {
		if c == b {
			return true
		}
	}
	return false
}

// Descendants returns the class and all its subclasses.
func (s *Schema) Descendants(id string) []string {
	children := map[string][]string{}
	for _, c := range s.Classes {
		for _, p := range c.Parents {
			children[p] = append(children[p], c.ID)
		}
	}
	seen := map[string]bool{}
	var out []string
	var walk func(string)
	walk = func(c string) {
		if seen[c] {
			return
		}
		seen[c] = true
		out = append(out, c)
		for _, ch := range children[c] {
			walk(ch)
		}
	}
	walk(id)
	sort.Strings(out[1:])
	return out
}

// SubclassCycle returns a cycle in rdfs:subClassOf if adding parents to id would create one.
func (s *Schema) SubclassCycle(id string, parents []string) bool {
	for _, p := range parents {
		if p == id || s.IsSubClassOf(p, id) {
			return true
		}
	}
	return false
}

// Fact is the reasoning/validation view of a graph fact.
type Fact struct {
	ID        string
	Subject   string
	Predicate string
	Object    string // entity ID; empty for literals
	IsLiteral bool
	Status    string
	Inferred  bool
}

// Entity is the reasoning/validation view of a graph entity.
type Entity struct {
	ID     string
	Class  string
	Label  string
	Status string
}
