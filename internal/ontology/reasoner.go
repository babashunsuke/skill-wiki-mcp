package ontology

import "fmt"

// Inference is a derived fact with the rule and the facts it was derived from.
type Inference struct {
	Key           string   // temporary ID, referenced by later justifications
	Subject       string   `json:"subject"`
	Predicate     string   `json:"predicate"`
	Object        string   `json:"object"`
	Rule          string   `json:"rule"`
	Justification []string `json:"justification"` // fact IDs or keys of other inferences
}

// Reasoner derives facts from explicit facts. Implementations may run in
// process (RuleReasoner) or call an external reasoner.
type Reasoner interface {
	Name() string
	Infer(s *Schema, facts []Fact) ([]Inference, error)
}

// RuleReasoner applies a fixed subset of OWL 2 RL property rules to a
// fixpoint, bounded by MaxInferences.
type RuleReasoner struct {
	MaxInferences int
}

// Name identifies the reasoner in stored justifications.
func (RuleReasoner) Name() string { return "builtin-owl2rl-subset" }

// Rule names follow the OWL 2 RL rule table.
const (
	RuleSymmetric  = "prp-symp"
	RuleTransitive = "prp-trp"
	RuleInverse1   = "prp-inv1"
	RuleInverse2   = "prp-inv2"
)

// Infer derives facts. Only approved, non-literal facts are used as premises,
// and facts are never combined across workspaces (callers pass one workspace).
func (r RuleReasoner) Infer(s *Schema, facts []Fact) ([]Inference, error) {
	limit := r.MaxInferences
	if limit <= 0 {
		limit = 20000
	}
	type edge struct{ s, p, o string }
	known := map[edge]string{} // edge -> fact ID / inference key
	var base []edge
	for _, f := range facts {
		if f.IsLiteral || f.Status != "approved" || f.Inferred {
			continue
		}
		e := edge{f.Subject, f.Predicate, f.Object}
		if _, ok := known[e]; !ok {
			known[e] = f.ID
			base = append(base, e)
		}
	}
	var out []Inference
	add := func(e edge, rule string, just ...string) (bool, error) {
		if e.s == e.o {
			if p := s.Properties[e.p]; p != nil && p.Irreflexive {
				return false, nil // would violate irreflexivity; reported by validation instead
			}
		}
		if _, ok := known[e]; ok {
			return false, nil
		}
		if len(out) >= limit {
			return false, fmt.Errorf("inference limit (%d) reached", limit)
		}
		key := fmt.Sprintf("inf:%d", len(out)+1)
		known[e] = key
		out = append(out, Inference{Key: key, Subject: e.s, Predicate: e.p, Object: e.o, Rule: rule, Justification: just})
		return true, nil
	}

	queue := append([]edge(nil), base...)
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		p := s.Properties[e.p]
		if p == nil || p.Status == StatusDeprecated {
			continue
		}
		src := known[e]
		if p.Symmetric {
			ne := edge{e.o, e.p, e.s}
			if ok, err := add(ne, RuleSymmetric, src); err != nil {
				return out, err
			} else if ok {
				queue = append(queue, ne)
			}
		}
		if p.InverseOf != "" {
			ne := edge{e.o, p.InverseOf, e.s}
			if ok, err := add(ne, RuleInverse1, src); err != nil {
				return out, err
			} else if ok {
				queue = append(queue, ne)
			}
		}
		// Inverse declared on the other property.
		for _, q := range s.Properties {
			if q.InverseOf == e.p && q.Status != StatusDeprecated {
				ne := edge{e.o, q.ID, e.s}
				if ok, err := add(ne, RuleInverse2, src); err != nil {
					return out, err
				} else if ok {
					queue = append(queue, ne)
				}
			}
		}
		if p.Transitive {
			// (x p y) and (y p z) => (x p z), in both directions from e.
			for k, id := range known {
				if k.p != e.p {
					continue
				}
				if k.s == e.o {
					ne := edge{e.s, e.p, k.o}
					if ok, err := add(ne, RuleTransitive, src, id); err != nil {
						return out, err
					} else if ok {
						queue = append(queue, ne)
					}
				}
				if k.o == e.s {
					ne := edge{k.s, e.p, e.o}
					if ok, err := add(ne, RuleTransitive, id, src); err != nil {
						return out, err
					} else if ok {
						queue = append(queue, ne)
					}
				}
			}
		}
	}
	return out, nil
}
