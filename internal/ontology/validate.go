package ontology

import (
	"fmt"
	"sort"
	"strings"
)

// Issue is a validation finding.
type Issue struct {
	Severity   string `json:"severity"` // error | warning
	Code       string `json:"code"`
	Message    string `json:"message"`
	FactID     string `json:"fact_id,omitempty"`
	EntityID   string `json:"entity_id,omitempty"`
	TermID     string `json:"term_id,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

// ValidateSchema checks the schema itself.
func ValidateSchema(s *Schema) []Issue {
	var out []Issue
	ids := make([]string, 0, len(s.Classes))
	for id := range s.Classes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		c := s.Classes[id]
		for _, p := range c.Parents {
			if _, ok := s.Classes[p]; !ok {
				out = append(out, Issue{Severity: "error", Code: "unknown_parent", TermID: id, Message: fmt.Sprintf("class %s has unknown parent %s", id, p)})
			}
		}
		for _, p := range c.Parents {
			if p == id || s.IsSubClassOf(p, id) {
				out = append(out, Issue{Severity: "error", Code: "subclass_cycle", TermID: id, Message: fmt.Sprintf("class %s is part of a subClassOf cycle", id)})
				break
			}
		}
		if c.Status == StatusDeprecated && c.ReplacedBy != "" {
			if _, ok := s.Classes[c.ReplacedBy]; !ok {
				out = append(out, Issue{Severity: "warning", Code: "unknown_replacement", TermID: id, Message: fmt.Sprintf("deprecated class %s is replaced by unknown %s", id, c.ReplacedBy)})
			}
		}
	}
	pids := make([]string, 0, len(s.Properties))
	for id := range s.Properties {
		pids = append(pids, id)
	}
	sort.Strings(pids)
	for _, id := range pids {
		p := s.Properties[id]
		if p.Domain != "" {
			if _, ok := s.Classes[p.Domain]; !ok {
				out = append(out, Issue{Severity: "error", Code: "unknown_domain", TermID: id, Message: fmt.Sprintf("property %s has unknown domain %s", id, p.Domain)})
			}
		}
		if p.Kind == "object" && p.Range != "" {
			if _, ok := s.Classes[p.Range]; !ok {
				out = append(out, Issue{Severity: "error", Code: "unknown_range", TermID: id, Message: fmt.Sprintf("property %s has unknown range %s", id, p.Range)})
			}
		}
		if p.InverseOf != "" {
			if _, ok := s.Properties[p.InverseOf]; !ok {
				out = append(out, Issue{Severity: "error", Code: "unknown_inverse", TermID: id, Message: fmt.Sprintf("property %s is inverse of unknown %s", id, p.InverseOf)})
			}
		}
	}
	return out
}

// ValidateFacts checks facts against the schema. entities must contain every
// entity referenced by the facts (otherwise a dangling reference is reported).
func ValidateFacts(s *Schema, entities map[string]Entity, facts []Fact) []Issue {
	var out []Issue
	for _, f := range facts {
		if f.Status == "rejected" || f.Status == "retracted" {
			continue
		}
		p, ok := s.Properties[f.Predicate]
		if !ok {
			out = append(out, Issue{Severity: "error", Code: "unknown_property", FactID: f.ID, Message: fmt.Sprintf("unknown property %s", f.Predicate), Suggestion: "use an existing property (ontology_list_properties) or propose one with ontology_propose"})
			continue
		}
		if p.Status == StatusDeprecated {
			sug := "the property is deprecated"
			if p.ReplacedBy != "" {
				sug = "use " + p.ReplacedBy + " instead"
			}
			out = append(out, Issue{Severity: "warning", Code: "deprecated_property", FactID: f.ID, Message: fmt.Sprintf("property %s is deprecated", f.Predicate), Suggestion: sug})
		}
		subj, ok := entities[f.Subject]
		if !ok {
			out = append(out, Issue{Severity: "error", Code: "dangling_subject", FactID: f.ID, Message: fmt.Sprintf("subject %s does not exist", f.Subject)})
			continue
		}
		if p.Domain != "" && !s.IsSubClassOf(subj.Class, p.Domain) {
			out = append(out, Issue{Severity: "error", Code: "domain_violation", FactID: f.ID, EntityID: subj.ID,
				Message:    fmt.Sprintf("%s (%s) is not a %s, the domain of %s", label(subj), subj.Class, p.Domain, f.Predicate),
				Suggestion: "pick a property whose domain fits, or reclassify the entity"})
		}
		if p.Kind == "datatype" {
			if !f.IsLiteral {
				out = append(out, Issue{Severity: "error", Code: "literal_expected", FactID: f.ID, Message: fmt.Sprintf("%s takes a literal value", f.Predicate)})
			}
			continue
		}
		if f.IsLiteral {
			out = append(out, Issue{Severity: "error", Code: "resource_expected", FactID: f.ID, Message: fmt.Sprintf("%s takes an entity, not a literal", f.Predicate)})
			continue
		}
		obj, ok := entities[f.Object]
		if !ok {
			out = append(out, Issue{Severity: "error", Code: "dangling_object", FactID: f.ID, Message: fmt.Sprintf("object %s does not exist", f.Object)})
			continue
		}
		if p.Range != "" && !s.IsSubClassOf(obj.Class, p.Range) {
			out = append(out, Issue{Severity: "error", Code: "range_violation", FactID: f.ID, EntityID: obj.ID,
				Message:    fmt.Sprintf("%s (%s) is not a %s, the range of %s", label(obj), obj.Class, p.Range, f.Predicate),
				Suggestion: "pick a property whose range fits, or reclassify the entity"})
		}
		if p.Irreflexive && f.Subject == f.Object {
			out = append(out, Issue{Severity: "error", Code: "irreflexive", FactID: f.ID, Message: fmt.Sprintf("%s cannot relate %s to itself", f.Predicate, label(subj))})
		}
	}
	out = append(out, acyclicIssues(s, facts)...)
	out = append(out, contradictionIssues(entities, facts)...)
	return out
}

func label(e Entity) string {
	if e.Label != "" {
		return e.Label
	}
	return e.ID
}

// acyclicIssues reports cycles over properties marked acyclic.
func acyclicIssues(s *Schema, facts []Fact) []Issue {
	var out []Issue
	byProp := map[string][]Fact{}
	for _, f := range facts {
		if f.IsLiteral || f.Inferred || f.Status == "rejected" || f.Status == "retracted" {
			continue
		}
		if p := s.Properties[f.Predicate]; p != nil && p.Acyclic {
			byProp[f.Predicate] = append(byProp[f.Predicate], f)
		}
	}
	props := make([]string, 0, len(byProp))
	for p := range byProp {
		props = append(props, p)
	}
	sort.Strings(props)
	for _, prop := range props {
		adj := map[string][]Fact{}
		for _, f := range byProp[prop] {
			adj[f.Subject] = append(adj[f.Subject], f)
		}
		reported := map[string]bool{}
		state := map[string]int{} // 0 new, 1 on stack, 2 done
		var stack []Fact
		var visit func(n string)
		visit = func(n string) {
			state[n] = 1
			for _, f := range adj[n] {
				switch state[f.Object] {
				case 0:
					stack = append(stack, f)
					visit(f.Object)
					stack = stack[:len(stack)-1]
				case 1:
					// Cycle: facts from f.Object back to n, plus f.
					var path []string
					for i := len(stack) - 1; i >= 0; i-- {
						path = append([]string{stack[i].Subject}, path...)
						if stack[i].Subject == f.Object {
							break
						}
					}
					path = append(path, n, f.Object)
					key := strings.Join(path, ">")
					if !reported[f.ID] {
						reported[f.ID] = true
						out = append(out, Issue{Severity: "error", Code: "cycle", FactID: f.ID,
							Message: fmt.Sprintf("%s forms a cycle: %s", prop, key), Suggestion: "remove one of the facts in the cycle"})
					}
				}
			}
			state[n] = 2
		}
		nodes := make([]string, 0, len(adj))
		for n := range adj {
			nodes = append(nodes, n)
		}
		sort.Strings(nodes)
		for _, n := range nodes {
			if state[n] == 0 {
				visit(n)
			}
		}
	}
	return out
}

// contradictionIssues reports pairs stated both compatible and conflicting.
func contradictionIssues(entities map[string]Entity, facts []Fact) []Issue {
	pair := func(a, b string) string {
		if a > b {
			a, b = b, a
		}
		return a + "|" + b
	}
	compat := map[string]string{}
	conflict := map[string]string{}
	for _, f := range facts {
		if f.IsLiteral || f.Status == "rejected" || f.Status == "retracted" {
			continue
		}
		switch f.Predicate {
		case "swo:compatibleWith":
			compat[pair(f.Subject, f.Object)] = f.ID
		case "swo:conflictsWith":
			conflict[pair(f.Subject, f.Object)] = f.ID
		}
	}
	var out []Issue
	keys := make([]string, 0, len(conflict))
	for k := range conflict {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if cid, ok := compat[k]; ok {
			a, b, _ := strings.Cut(k, "|")
			out = append(out, Issue{Severity: "warning", Code: "contradiction", FactID: conflict[k],
				Message:    fmt.Sprintf("%s and %s are stated both compatibleWith (fact %s) and conflictsWith", label(entities[a]), label(entities[b]), cid),
				Suggestion: "check the sources and conditions; retract or qualify one fact"})
		}
	}
	return out
}
