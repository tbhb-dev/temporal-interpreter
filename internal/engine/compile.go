package engine

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"cel.dev/cel-go/cel"
	cedar "github.com/cedar-policy/cedar-go"
	"go.starlark.net/syntax"
)

type Program struct {
	definition Definition
	nodes      map[string]Node
	guards     map[string][]cel.Program
}

var identifier = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")
var primitives = map[string]*cel.Type{"string": cel.StringType, "bool": cel.BoolType, "int": cel.IntType}

func Compile(d Definition) (*Program, error) {
	if d.Version != 1 || strings.TrimSpace(d.Name) == "" || d.Budget < 1 || d.Budget > 1000 {
		return nil, fmt.Errorf("expected version 1, name and budget 1..1000")
	}
	for tag, fields := range d.Types {
		if !identifier.MatchString(tag) || fields == nil {
			return nil, fmt.Errorf("invalid record %q", tag)
		}
		for k, t := range fields {
			if !identifier.MatchString(k) || primitives[t] == nil {
				return nil, fmt.Errorf("invalid field %s.%s: %s", tag, k, t)
			}
		}
	}
	p := &Program{d, make(map[string]Node), make(map[string][]cel.Program)}
	for _, n := range d.Nodes {
		if !identifier.MatchString(n.ID) || p.nodes[n.ID].ID != "" {
			return nil, fmt.Errorf("invalid or duplicate node %q", n.ID)
		}
		p.nodes[n.ID] = n
	}
	if _, ok := p.nodes[d.Entry]; !ok {
		return nil, fmt.Errorf("missing entry %q", d.Entry)
	}
	for _, n := range d.Nodes {
		if err := p.compileNode(n); err != nil {
			return nil, fmt.Errorf("%s: %w", n.ID, err)
		}
	}
	if err := p.checkCycles(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Program) edge(to string, tags []string) error {
	target, ok := p.nodes[to]
	if !ok {
		return fmt.Errorf("missing target %q", to)
	}
	for _, tag := range tags {
		if !slices.Contains(target.Accept, tag) {
			return fmt.Errorf("%s does not accept %s", to, tag)
		}
	}
	return nil
}

func (p *Program) compileNode(n Node) error {
	if len(n.Accept) == 0 {
		return fmt.Errorf("empty input union")
	}
	for _, tag := range n.Accept {
		if p.definition.Types[tag] == nil {
			return fmt.Errorf("unknown type %q", tag)
		}
	}
	if n.MaxVisits < 0 || (n.Exhausted != "" && n.MaxVisits == 0) {
		return fmt.Errorf("invalid visit limit")
	}
	if n.Exhausted != "" {
		if err := p.edge(n.Exhausted, n.Accept); err != nil {
			return err
		}
	}
	out := n.Accept
	if n.Kind != "script" && n.Returns != "" {
		return fmt.Errorf("only scripts change type")
	}
	if n.Kind != "script" && n.Kind != "policy" && n.Code != "" {
		return fmt.Errorf("unexpected code")
	}
	switch n.Kind {
	case "end":
		if len(n.Routes) > 0 {
			return fmt.Errorf("end has outgoing routes")
		}
		return nil
	case "script":
		if p.definition.Types[n.Returns] == nil {
			return fmt.Errorf("unknown return type %q", n.Returns)
		}
		out = []string{n.Returns}
		if _, err := syntax.Parse(n.ID, n.Code, 0); err != nil {
			return err
		}
	case "policy":
		if _, err := cedar.NewPolicySetFromBytes(n.ID, []byte(n.Code)); err != nil {
			return err
		}
	case "agent":
		for _, tag := range n.Accept {
			f := p.definition.Types[tag]
			if f["title"] != "string" || f["research"] != "string" {
				return fmt.Errorf("agent requires string title and research")
			}
		}
	case "approval", "branch":
	default:
		return fmt.Errorf("unknown kind %q", n.Kind)
	}
	if len(n.Routes) == 0 {
		return fmt.Errorf("missing default route")
	}
	env, err := p.definition.outputEnv(out)
	if err != nil {
		return err
	}
	for i, r := range n.Routes {
		if err := p.edge(r.To, out); err != nil {
			return err
		}
		if (r.When == "") != (i == len(n.Routes)-1) {
			return fmt.Errorf("exactly one fallback must come last")
		}
		if r.When == "" {
			continue
		}
		guard, err := compileGuard(env, r.When)
		if err != nil {
			return fmt.Errorf("route %d: %w", i, err)
		}
		p.guards[n.ID] = append(p.guards[n.ID], guard)
	}
	return nil
}

// A bounded node eventually loses its normal routes, but its exhaustion
// edge stays traversable forever. The remaining graph must be acyclic.
func (p *Program) checkCycles() error {
	seen := map[string]int{}
	var walk func(string) error
	walk = func(id string) error {
		if seen[id] == 1 {
			return fmt.Errorf("unbounded cycle at %s", id)
		}
		if seen[id] == 2 {
			return nil
		}
		seen[id] = 1
		n := p.nodes[id]
		if n.MaxVisits == 0 {
			for _, r := range n.Routes {
				if err := walk(r.To); err != nil {
					return err
				}
			}
		} else if n.Exhausted != "" {
			if err := walk(n.Exhausted); err != nil {
				return err
			}
		}
		seen[id] = 2
		return nil
	}
	for _, n := range p.definition.Nodes {
		if err := walk(n.ID); err != nil {
			return err
		}
	}
	return nil
}

// Predicate checks the same tagged values and visit numbers used by routing.
type Predicate func(Value, int) (bool, error)

func (d Definition) outputEnv(out []string) (*cel.Env, error) {
	// Only fields with the same type on every variant are safe without narrowing.
	opts := []cel.EnvOption{cel.Variable("tag", cel.StringType), cel.Variable("visits", cel.IntType)}
	for k, t := range d.Types[out[0]] {
		common := true
		for _, tag := range out[1:] {
			if d.Types[tag][k] != t {
				common = false
			}
		}
		if common {
			opts = append(opts, cel.Variable("out_"+k, primitives[t]))
		}
	}
	return cel.NewEnv(opts...)
}

// InputPredicate compiles an assertion at the entry of an already compiled node.
func (p *Program) InputPredicate(id, expression string) (Predicate, error) {
	n, ok := p.nodes[id]
	if !ok {
		return nil, fmt.Errorf("unknown node %q", id)
	}
	env, err := p.definition.outputEnv(n.Accept)
	if err != nil {
		return nil, err
	}
	guard, err := compileGuard(env, expression)
	if err != nil {
		return nil, err
	}
	return func(v Value, visit int) (bool, error) {
		result, _, err := guard.Eval(p.bindings(v, visit))
		return err == nil && result.Value() == true, err
	}, nil
}

func compileGuard(env *cel.Env, expression string) (cel.Program, error) {
	ast, issues := env.Compile(expression)
	if issues.Err() != nil {
		return nil, issues.Err()
	}
	if ast.OutputType() != cel.BoolType {
		return nil, fmt.Errorf("guard must return bool")
	}
	return env.Program(ast, cel.CostLimit(10000))
}
