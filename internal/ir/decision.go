package ir

import (
	"encoding/json"
	"fmt"
)

// A condition is either a CEL string or exactly one boolean operator.
// Compile every leaf, including those short-circuited at run time.
type Condition struct {
	CEL string      `json:"-"`
	And []Condition `json:"and,omitempty"`
	Or  []Condition `json:"or,omitempty"`
	Not *Condition  `json:"not,omitempty"`
}
type conditionJSON Condition

func (c *Condition) UnmarshalJSON(raw []byte) error {
	if len(raw) > 0 && raw[0] == '"' {
		return json.Unmarshal(raw, &c.CEL)
	}
	return Decode(raw, (*conditionJSON)(c))
}
func (c Condition) MarshalJSON() ([]byte, error) {
	if c.CEL != "" {
		return json.Marshal(c.CEL)
	}
	return json.Marshal(conditionJSON(c))
}

type predicate func(frame) (bool, error)

func (s scope) condition(c Condition) (predicate, error) {
	if c.CEL != "" {
		expr, err := s.expression(c.CEL, true)
		if err != nil {
			return nil, err
		}
		return func(f frame) (bool, error) { v, _, err := expr(f); return v == true, err }, nil
	}
	if c.Not != nil && c.And == nil && c.Or == nil {
		test, err := s.condition(*c.Not)
		if err != nil {
			return nil, err
		}
		return func(f frame) (bool, error) { v, err := test(f); return !v, err }, nil
	}
	and := c.And != nil
	children := c.Or
	if and {
		children = c.And
	}
	if c.Not != nil || (and && c.Or != nil) || len(children) < 2 {
		return nil, fmt.Errorf("expected a CEL string, not, or a single and/or with at least two operands")
	}
	tests := make([]predicate, len(children))
	for i, child := range children {
		test, err := s.condition(child)
		if err != nil {
			return nil, fmt.Errorf("operand %d: %w", i, err)
		}
		tests[i] = test
	}
	return func(f frame) (bool, error) {
		for _, test := range tests {
			v, err := test(f)
			if err != nil || v != and {
				return v, err
			}
		}
		return and, nil
	}, nil
}

func (n *node) parallel() bool { return n.Kind == "fork" || n.Kind == "race" }
func (n *node) first() bool    { return !n.parallel() || n.Mode == "first" }
func (n *node) guarded(i int) bool {
	r := n.Routes[i]
	return r.When != nil || r.Group != "" || r.Otherwise || n.Mode == "first" && i > 0
}

// A group shares one guard and a local fallback across contiguous rows.
// An ungrouped fallback uses the match count of the entire decision.
func (n *node) decision(s scope) error {
	if n.Mode != "" && n.Mode != "first" && !(n.Mode == "all" && n.parallel()) {
		return fmt.Errorf("%s: all matches requires a fork or race", n.path)
	}
	n.groups = map[string]predicate{}
	for i, r := range n.Routes {
		path := fmt.Sprintf("%s/routes/%d", n.path, i)
		if r.Group != "" && (i == 0 || r.Group != n.Routes[i-1].Group) {
			cond, ok := n.Groups[r.Group]
			if !ok || !ident.MatchString(r.Group) || n.groups[r.Group] != nil {
				return fmt.Errorf("%s: expected a declared contiguous group %q", path, r.Group)
			}
			test, err := s.condition(cond)
			if err != nil {
				return fmt.Errorf("%s/groups/%s: %w", n.path, r.Group, err)
			}
			n.groups[r.Group] = test
		}
		if r.Otherwise {
			last := i == len(n.Routes)-1
			if r.Group != "" {
				last = (last || n.Routes[i+1].Group != r.Group) && i > 0 && n.Routes[i-1].Group == r.Group
			}
			if !last || i == 0 || r.When != nil || r.Case != "" {
				return fmt.Errorf("%s: otherwise must close a decision or group", path)
			}
		}
		if n.first() && r.When == nil && r.Case == "" && r.Group == "" && i < len(n.Routes)-1 {
			return fmt.Errorf("%s: unconditional route shadows later routes", path)
		}
		if !n.parallel() && i == len(n.Routes)-1 && (r.Group != "" || r.When != nil || r.Case != "") {
			return fmt.Errorf("%s: expected exactly one final fallback", n.path)
		}
	}
	if len(n.Groups) != len(n.groups) {
		return fmt.Errorf("%s: unused route group", n.path)
	}
	return nil
}

type Decision struct {
	To     string `json:"to"`
	Reason string `json:"reason"`
}

func (n *node) choose(f frame, out Value, ts Types) ([]int, []Decision, error) {
	var matched []int
	var decisions []Decision
	group := ""
	enabled, local := true, false
	for i, e := range n.choices {
		r := n.Routes[i]
		reason := "matched"
		if n.first() && len(matched) > 0 {
			reason = "lower priority"
		} else {
			if group != r.Group {
				group, enabled, local = r.Group, true, false
				if group != "" {
					ok, err := n.groups[group](f)
					if err != nil {
						return nil, nil, fmt.Errorf("%s/groups/%s: %w", n.path, group, err)
					}
					enabled = ok
				}
			}
			switch {
			case !enabled:
				reason = "group false"
			case r.Otherwise && (group == "" && len(matched) > 0 || group != "" && local):
				reason = "fallback skipped"
			case e.variant != "" && e.variant != out.Tag:
				reason = "different variant"
			case e.guard != nil:
				if e.variant != "" {
					f.vars["out"] = out.Data
				}
				ok, err := e.guard(f)
				if e.variant != "" {
					f.vars["out"] = ts.unpack(n.result, out)
				}
				if err != nil {
					return nil, nil, fmt.Errorf("%s: %w", e.path, err)
				}
				if !ok {
					reason = "condition false"
				}
			}
		}
		if reason == "matched" {
			matched = append(matched, i)
			local = true
		}
		if f.debug != nil {
			decisions = append(decisions, Decision{r.To, reason})
		}
	}
	return matched, decisions, nil
}
