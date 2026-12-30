package ir

import (
	"fmt"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

// A fork owns 2..16 named single-script branches. They share only a frozen
// input, and their only exit is the same join. No skip or partial result.
func (p *Program) parallel() error {
	incoming := map[string]int{p.graph.Entry.To: 1}
	for _, n := range p.graph.Nodes {
		for _, r := range n.Routes {
			incoming[r.To]++
		}
		for _, r := range []*Route{n.Failure, n.Exhausted} {
			if r != nil {
				incoming[r.To]++
			}
		}
	}
	simple := func(r Route) bool { return r.Send == nil && r.Case == "" && r.When == "" }
	for _, spec := range p.graph.Nodes {
		if spec.Kind != "fork" {
			continue
		}
		n := p.nodes[spec.ID]
		fields := p.graph.Types[string(n.Returns)].Record
		if len(fields) != len(n.Routes) || len(fields) < 2 || len(fields) > 16 || n.MaxVisits != 0 {
			return fmt.Errorf("%s: fork needs 2..16 named results", n.path)
		}
		var join *node
		for _, route := range n.Routes {
			b := p.nodes[route.To]
			if !simple(route) || b.Kind != "script" || incoming[b.ID] != 1 || b.MaxVisits != 0 || b.Input != n.Input || fields[b.ID] != b.Returns || len(b.Routes) != 1 || !simple(b.Routes[0]) {
				return fmt.Errorf("%s: invalid parallel branch %s", n.path, b.ID)
			}
			dest := p.nodes[b.Routes[0].To]
			if dest.Kind != "join" || dest.Input != n.Returns || incoming[dest.ID] != len(n.Routes) || (join != nil && join != dest) {
				return fmt.Errorf("%s: all branches must end at one exclusive typed join", n.path)
			}
			join = dest
			b.owner = n.ID
		}
		join.owner = n.ID
		n.routes = []edge{{to: join.ID, path: n.path + "/routes", send: func(f frame) (any, error) { return f.vars["out"], nil }}}
	}
	for _, n := range p.graph.Nodes {
		if n.Kind == "join" && p.nodes[n.ID].owner == "" {
			return fmt.Errorf("orphan join %s", n.ID)
		}
	}
	return nil
}

func (p *Program) Branches(c Call) ([]Call, error) {
	n := p.nodes[c.ID]
	if n == nil || n.Kind != "fork" {
		return nil, fmt.Errorf("expected fork")
	}
	var calls []Call
	for _, r := range n.Routes {
		b := p.nodes[r.To]
		input, err := p.graph.Types.snapshot(b.Input, c.Input)
		if err != nil {
			return nil, err
		}
		calls = append(calls, Call{Invocation: engine.Invocation{ID: b.ID, Visit: c.Visit, Step: c.Step, Input: input}, Kind: "script", Code: b.Code, Returns: string(b.Returns), Token: c.Token + "/" + b.ID})
	}
	return calls, nil
}

// Join validates each concrete tag independently of the aggregate schema.
func (p *Program) Join(c Call, outputs map[string]Value) (Value, error) {
	n := p.nodes[c.ID]
	if n == nil || n.Kind != "fork" || len(n.Routes) != len(outputs) {
		return Value{}, fmt.Errorf("incomplete join")
	}
	data := map[string]any{}
	for _, r := range n.Routes {
		v, err := p.graph.Types.snapshot(p.nodes[r.To].Returns, outputs[r.To])
		if err != nil {
			return Value{}, fmt.Errorf("branch %s: %w", r.To, err)
		}
		data[r.To] = v.Data
	}
	return Value{Tag: c.Returns, Data: data}, nil
}
