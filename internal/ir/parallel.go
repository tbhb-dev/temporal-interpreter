package ir

import (
	"fmt"
	"slices"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

// A fork or race owns 2..16 named branches. They share only a frozen
// input, and their only exit is the same join. Selection finishes before dispatch.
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
	simple := func(r Route) bool {
		return r.Send == nil && r.Case == "" && r.When == nil && r.Group == "" && !r.Otherwise
	}
	for _, spec := range p.graph.Nodes {
		if spec.Kind != "fork" && spec.Kind != "race" {
			continue
		}
		n := p.nodes[spec.ID]
		fields := p.graph.Types[string(n.Returns)].Record
		if !p.graph.Types.port(n.Returns) || (n.Kind == "fork" && (fields == nil || len(fields) != len(n.Routes))) || len(n.Routes) < 2 || len(n.Routes) > 16 || n.MaxVisits != 0 {
			return fmt.Errorf("%s: fork needs 2..16 named results", n.path)
		}
		scope := scope{p, n.ID, map[string]Type{"input": n.Input, "root": p.graph.Input, "visits": "int"}}
		if err := n.decision(scope); err != nil {
			return err
		}
		guaranteed := false
		var join *node
		activity := p.nodes[n.Routes[0].To].Activity
		for i, route := range n.Routes {
			if route.Group == "" && route.When == nil {
				guaranteed = true
			}
			e := edge{to: route.To, path: fmt.Sprintf("%s/routes/%d", n.path, i)}
			if route.When != nil {
				guard, err := scope.condition(*route.When)
				if err != nil {
					return fmt.Errorf("%s: %w", e.path, err)
				}
				e.guard = guard
			}
			n.choices = append(n.choices, e)
			b := p.nodes[route.To]
			want := fields[b.ID]
			if n.Kind == "race" {
				want = n.Returns
			}
			if k, arg := want.parts(); k == "outcome" {
				want = arg
			} else if n.Kind == "fork" && n.guarded(i) {
				return fmt.Errorf("%s: conditional result %s needs an outcome type", e.path, b.ID)
			}
			if b.Activity != activity {
				return fmt.Errorf("%s: fork activity must match across branches", n.path)
			}
			if b.contract.ForkResult != "" {
				if n.guarded(i) {
					return fmt.Errorf("%s: registered panel branches cannot be skipped", e.path)
				}
				if n.Kind != "fork" || b.contract.ForkResult != n.Returns || b.Failure != nil {
					return fmt.Errorf("%s: %s requires a %s fork", n.path, b.ID, b.contract.ForkResult)
				}
			}
			if route.Send != nil || route.Case != "" || b.Groups != nil || b.Mode != "" || (b.Kind != "script" && b.Kind != "stage" && b.contract.ForkResult == "") || incoming[b.ID] != 1 || b.MaxVisits != 0 || b.Input != n.Input || want != b.result || len(b.Routes) != 1 || !simple(b.Routes[0]) {
				return fmt.Errorf("%s: invalid parallel branch %s", n.path, b.ID)
			}
			dest := p.nodes[b.Routes[0].To]
			if dest.Kind != "join" || dest.Input != n.Returns || incoming[dest.ID] != len(n.Routes) || (join != nil && join != dest) {
				return fmt.Errorf("%s: all branches must end at one exclusive typed join", n.path)
			}
			join = dest
			b.owner = n.ID
		}
		if k, _ := n.Returns.parts(); n.Kind == "race" && k != "outcome" && !guaranteed {
			return fmt.Errorf("%s: race needs a fallback or outcome result", n.path)
		}
		join.owner = n.ID
		n.join = edge{to: join.ID, path: n.path + "/routes", send: func(f frame) (any, error) { return f.vars["out"], nil }}
	}
	for _, n := range p.graph.Nodes {
		if p.nodes[n.ID].contract.ForkResult != "" && p.nodes[n.ID].owner == "" {
			return fmt.Errorf("%s requires a fork", n.ID)
		}
		if n.Kind == "join" && p.nodes[n.ID].owner == "" {
			return fmt.Errorf("orphan join %s", n.ID)
		}
	}
	return nil
}

func (p *Program) Branches(c Call) ([]Call, error) {
	n := p.nodes[c.ID]
	if n == nil || (n.Kind != "fork" && n.Kind != "race") {
		return nil, fmt.Errorf("expected fork")
	}
	var calls []Call
	for _, i := range c.selected {
		r := n.Routes[i]
		b := p.nodes[r.To]
		input, err := p.graph.Types.snapshot(b.Input, c.Input)
		if err != nil {
			return nil, err
		}
		calls = append(calls, Call{Invocation: engine.Invocation{ID: b.ID, Visit: c.Visit, Step: c.Step, Input: input}, Kind: b.Kind, Activity: b.Activity, Contract: b.contract, Code: b.Code, Returns: string(b.result), Token: c.Token + "/" + b.ID})
	}
	return calls, nil
}

// Join validates each concrete tag independently of the aggregate schema.
func (p *Program) Join(c Call, outputs map[string]Value) (Value, error) {
	n := p.nodes[c.ID]
	if n == nil || n.Kind != "fork" || len(c.selected) != len(outputs) {
		return Value{}, fmt.Errorf("incomplete join")
	}
	data := map[string]any{}
	for i, r := range n.Routes {
		raw, exists := outputs[r.To]
		if exists != slices.Contains(c.selected, i) {
			return Value{}, fmt.Errorf("wrong selection for %s", r.To)
		}
		if !exists {
			data[r.To] = envelope(skipped())
			continue
		}
		v, err := p.graph.Types.snapshot(p.nodes[r.To].result, raw)
		if err != nil {
			return Value{}, fmt.Errorf("branch %s: %w", r.To, err)
		}
		data[r.To] = v.Data
		if k, _ := p.graph.Types.fields(n.Returns)[r.To].parts(); k == "outcome" {
			data[r.To] = envelope(completed(v))
		}
	}
	return Value{Tag: c.Returns, Data: data}, nil
}

func skipped() Value          { return Value{Tag: "Skipped", Data: map[string]any{}} }
func completed(v Value) Value { return Value{Tag: "Completed", Data: v.Data} }

// EmptyParallel resolves the zero-dispatch case without waiting on a future.
func (p *Program) EmptyParallel(c Call) (Value, error) {
	if len(c.selected) != 0 {
		return Value{}, fmt.Errorf("branches still selected")
	}
	if c.Kind == "race" {
		return skipped(), nil
	}
	return p.Join(c, nil)
}

// Group settles a fixed set of branches once. Late or duplicate completions
// cannot replace a winner or publish a second aggregate.
type Group struct {
	p       *Program
	call    Call
	pending map[string]Type
	outputs map[string]Value
	closed  bool
}

func (p *Program) Group(c Call) (*Group, error) {
	calls, err := p.Branches(c)
	if err != nil {
		return nil, err
	}
	g := &Group{p: p, call: c, pending: map[string]Type{}, outputs: map[string]Value{}}
	for _, b := range calls {
		g.pending[b.ID] = Type(b.Returns)
	}
	return g, nil
}
func (g *Group) Cancel() { g.closed = true }
func (g *Group) Complete(id string, v Value, failed bool) (Value, bool, error) {
	t, ok := g.pending[id]
	if !ok || g.closed {
		return Value{}, false, nil
	}
	delete(g.pending, id)
	var err error
	if !failed {
		v, err = g.p.graph.Types.snapshot(t, v)
	} else {
		err = fmt.Errorf("branch %s failed", id)
	}
	if g.call.Kind == "race" {
		if err != nil && len(g.pending) > 0 {
			return Value{}, false, nil
		}
		g.closed = true
		if k, _ := Type(g.call.Returns).parts(); k == "outcome" && err == nil {
			v = completed(v)
		}
		return v, true, err
	}
	if err != nil {
		g.closed = true
		return Value{}, true, err
	}
	g.outputs[id] = v
	if len(g.pending) > 0 {
		return Value{}, false, nil
	}
	g.closed = true
	out, err := g.p.Join(g.call, g.outputs)
	return out, true, err
}

// Recompute eligibility from the frozen state on completion. Even a
// structurally valid result must not publish a skipped branch as completed.
func (n *node) checkSelection(ts Types, result Value, selected []int) error {
	if n.Kind == "race" {
		if k, _ := n.Returns.parts(); k == "outcome" && (result.Tag == "Skipped") != (len(selected) == 0) {
			return fmt.Errorf("unexpected race result")
		}
		return nil
	}
	fields := ts.fields(n.Returns)
	for i, r := range n.Routes {
		if k, _ := fields[r.To].parts(); k == "outcome" {
			completed := result.Data[r.To].(map[string]any)["tag"] == "Completed"
			if completed != slices.Contains(selected, i) {
				return fmt.Errorf("unexpected completion for %s", r.To)
			}
		}
	}
	return nil
}
