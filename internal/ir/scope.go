package ir

import (
	"fmt"
	"slices"
)

type Body struct {
	Budget int    `json:"budget"`
	Entry  Route  `json:"entry"`
	Nodes  []Node `json:"nodes"`
}

func (p *Program) scoped(n *node) error {
	if n.Body == nil || n.Body.Budget < 1 || n.Body.Budget > 64 {
		return fmt.Errorf("body needs a budget of 1..64")
	}
	input, output := n.Input, n.Returns
	ts := p.graph.Types
	if n.Kind == "foreach" {
		if n.Concurrency < 1 || n.Concurrency > 16 {
			return fmt.Errorf("expected concurrency of 1..16")
		}
		lists := []Type{input, output}
		for i, list := range lists {
			fields := ts[string(list)].Record
			kind, item := fields["items"].parts()
			if len(fields) != 1 || kind != "list" || ts[string(item)].Record == nil {
				return fmt.Errorf("foreach ports need a record containing items as a list of records")
			}
			lists[i] = item
		}
		input, output = lists[0], lists[1]
	}
	if ts[string(output)].Record == nil {
		return fmt.Errorf("expected named body result")
	}
	if n.Kind == "loop" {
		if input != output || n.MaxVisits == 0 || n.Exhausted == nil || len(n.Routes) != 2 || n.Routes[0].To != n.ID || n.Routes[0].When == nil || n.Groups != nil || n.Routes[0].Case != "" || n.Routes[1].To == n.ID {
			return fmt.Errorf("loop needs a typed accumulator, guarded repeat, exit and exhaustion")
		}
	}
	if n.Kind == "try" && n.Failure == nil {
		return fmt.Errorf("try needs a failure route")
	}
	// Keep child histories bounded and side effects confined to the parent.
	end := false
	for _, part := range n.Body.Nodes {
		if part.Subscribe != "" {
			return fmt.Errorf("a subscription must be at the workflow entry")
		}
		switch part.Kind {
		case "script", "branch":
		case "end":
			if part.Input != output {
				return fmt.Errorf("end %s must return %s", part.ID, output)
			}
			end = true
		default:
			return fmt.Errorf("unsupported child step %s", part.Kind)
		}
	}
	if !end {
		return fmt.Errorf("missing body end")
	}
	sub, err := compile(Graph{Version: 2, Name: n.ID, Types: ts, Input: input, Entry: n.Body.Entry, Nodes: n.Body.Nodes, Budget: n.Body.Budget}, Registry{}, n.Kind == "loop")
	if err != nil {
		return fmt.Errorf("body: %w", err)
	}
	n.sub = sub
	n.result = n.Returns
	return nil
}

func (p *Program) Body(id string) (*Program, error) {
	if n := p.nodes[id]; n != nil && n.sub != nil {
		return n.sub, nil
	}
	return nil, fmt.Errorf("no body for %s", id)
}

func (p *Program) Items(c Call) ([]Value, int, error) {
	n := p.nodes[c.ID]
	if n == nil || n.Kind != "foreach" {
		return nil, 0, fmt.Errorf("expected foreach")
	}
	items, ok := c.Input.Data["items"].([]any)
	if !ok || len(items) > 64 {
		return nil, 0, fmt.Errorf("foreach expects at most 64 items")
	}
	inputs := make([]Value, len(items))
	for i, raw := range items {
		data, ok := raw.(map[string]any)
		if !ok {
			return nil, 0, fmt.Errorf("invalid item %d", i)
		}
		inputs[i] = Value{Tag: string(n.sub.graph.Input), Data: data}
	}
	return inputs, n.Concurrency, nil
}

func (p *Program) Selection(c Call, event string) (Value, error) {
	n := p.nodes[c.ID]
	if n == nil || n.Kind != "select" || (event != "timeout" && !slices.Contains(n.Signals, event)) {
		return Value{}, fmt.Errorf("invalid selection %q", event)
	}
	return Value{Tag: c.Returns, Data: map[string]any{"event": event}}, nil
}

func (p *Program) HasExits() bool {
	return slices.ContainsFunc(p.graph.Nodes, func(n Node) bool { return n.Exit != "" })
}
