package verify

import (
	"fmt"
	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"slices"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

type Request struct {
	Definition engine.Definition `json:"definition"`
	Input      engine.Value      `json:"input"`
	Scenario   Scenario          `json:"scenario"`
}

type Scenario struct {
	collect     *Model
	Simulate    bool         `json:"simulate,omitempty"`
	PolicyCases []PolicyCase `json:"policyCases,omitempty"`
	Model       string       `json:"model,omitempty"`
	Limit       int          `json:"limit,omitempty"`
	// Nil explores all alternatives. A recorded path pins exactly one schedule.
	Path     []int                `json:"path,omitempty"`
	Effects  map[string][]Outcome `json:"effects,omitempty"`
	Requires map[string][]string  `json:"requires,omitempty"`
	Assert   map[string]string    `json:"assert,omitempty"`
	Forbid   []string             `json:"forbid,omitempty"`
	Fresh    []string             `json:"fresh,omitempty"`
	Expect   []string             `json:"expect,omitempty"`
}

type Outcome struct {
	Visit    int            `json:"visit,omitempty"`
	Output   *engine.Value  `json:"output,omitempty"`
	Copy     bool           `json:"copy,omitempty"`
	Set      map[string]any `json:"set,omitempty"`
	Research *string        `json:"research,omitempty"`
	Events   []Event        `json:"events,omitempty"`
}

type Event struct {
	After   int    `json:"after,omitempty"`
	Kind    string `json:"kind"`
	ID      string `json:"id,omitempty"`
	Version int    `json:"version,omitempty"`
	Step    int    `json:"step,omitempty"`
	Lost    bool   `json:"lost,omitempty"`
}

type Frame struct {
	Children []hierarchy.Record `json:"children,omitempty"`
	ir.Inspection
	Choices           []int          `json:"choices,omitempty"`
	Winner            string         `json:"winner,omitempty"`
	Branches          []string       `json:"branches,omitempty"`
	Route             string         `json:"route,omitempty"`
	Sources           map[string]int `json:"sources,omitempty"`
	engine.Invocation `json:"call"`
	Choice            int           `json:"choice"`
	At                int           `json:"at"`
	Phase             string        `json:"phase"`
	Events            []string      `json:"events,omitempty"`
	Output            *engine.Value `json:"output,omitempty"`
	Next              string        `json:"next,omitempty"`
	Facts             *Facts        `json:"facts,omitempty"`
}
type Report struct {
	Policies    int            `json:"policies"`
	PolicyCases int            `json:"policyCases"`
	Status      string         `json:"status"`
	Limit       int            `json:"limit"`
	States      int            `json:"states"`
	Transitions int            `json:"transitions"`
	Violations  int            `json:"violations"`
	Incomplete  string         `json:"incomplete,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	Warnings    []string       `json:"warnings,omitempty"`
	Covered     []string       `json:"covered,omitempty"`
	Outcomes    map[string]int `json:"outcomes"`
	Trace       []Frame        `json:"trace"`
}

func (s Scenario) validate(d engine.Definition, p *engine.Program) (map[string]engine.Predicate, error) {
	nodes := map[string]engine.Node{}
	for _, n := range d.Nodes {
		nodes[n.ID] = n
	}
	predicates := map[string]engine.Predicate{}
	for id, expr := range s.Assert {
		pred, err := p.InputPredicate(id, expr)
		if err != nil {
			return nil, fmt.Errorf("assert %s: %w", id, err)
		}
		predicates[id] = pred
	}
	for _, id := range slices.Concat(s.Forbid, s.Fresh) {
		if nodes[id].ID == "" {
			return nil, fmt.Errorf("unknown node %q", id)
		}
	}
	for id, pre := range s.Requires {
		if nodes[id].ID == "" || len(pre) == 0 {
			return nil, fmt.Errorf("invalid prerequisite target %q", id)
		}
		for _, before := range pre {
			if nodes[before].ID == "" || before == id {
				return nil, fmt.Errorf("invalid prerequisite %q for %s", before, id)
			}
		}
	}
	for _, id := range s.Expect {
		if nodes[id].Kind != "end" && !slices.Contains([]string{"@waiting", "@failed", "@canceled", "@denied", "@rejected", "@timeout"}, id) {
			return nil, fmt.Errorf("unknown outcome %q", id)
		}
	}
	for id, choices := range s.Effects {
		n := nodes[id]
		if n.ID == "" || len(choices) == 0 || len(choices) > 64 {
			return nil, fmt.Errorf("expected known node and 1..64 outcomes for %q", id)
		}
		for _, o := range choices {
			if o.Visit < 0 || o.Visit > d.Budget || len(o.Events) > 64 {
				return nil, fmt.Errorf("invalid visit or more than 64 events for %s", id)
			}
			if (o.Output != nil && (o.Copy || n.Kind != "script")) || (o.Copy && n.Kind != "script") || (o.Set != nil && !o.Copy) || (o.Research != nil && n.Kind != "agent") {
				return nil, fmt.Errorf("incompatible result for %s", id)
			}
			if o.Output != nil {
				if err := d.Check(*o.Output, []string{n.Returns}); err != nil {
					return nil, fmt.Errorf("%s: %w", id, err)
				}
			}
			for _, e := range o.Events {
				if e.After < 0 || e.After > 31536000 || e.Step < 0 || e.Version < 0 || e.Version > 9007199254740991 {
					return nil, fmt.Errorf("invalid event bounds at %s", id)
				}
				switch e.Kind {
				case "push", "green":
					if e.Version == 0 {
						return nil, fmt.Errorf("%s needs a version", e.Kind)
					}
				case "approve", "reject":
					if n.Kind != "approval" {
						return nil, fmt.Errorf("%s requires an approval node", e.Kind)
					}
				case "fail":
					if n.Kind != "script" && n.Kind != "agent" && n.Kind != "policy" {
						return nil, fmt.Errorf("cannot fail activity at %s", id)
					}
				case "timeout", "restart", "cancel", "withdraw", "deny", "allow":
				default:
					return nil, fmt.Errorf("unknown event %q", e.Kind)
				}
				if (e.Step != 0 && e.Kind != "approve" && e.Kind != "reject") || (e.Version != 0 && !slices.Contains([]string{"push", "green", "approve", "withdraw"}, e.Kind)) {
					return nil, fmt.Errorf("incompatible event fields at %s", id)
				}
			}
		}
	}
	return predicates, nil
}
