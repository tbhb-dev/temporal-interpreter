package ir

import "fmt"

// BindingOptions describes ordinary route bindings without enabling any
// additional history slots on the compiled program. The compiler still checks
// the final edit. The empty field name means replace the entire payload.
type BindingOptions struct {
	Type    Type     `json:"type"`
	Choices []string `json:"choices"`
}

func (p *Program) BindingOptions(id string, index int) (map[string]*BindingOptions, error) {
	n := p.nodes[id]
	if n == nil || index < 0 || index >= len(n.choices) || n.parallel() || n.owner != "" && n.Kind != "join" {
		return nil, fmt.Errorf("expected an ordinary route")
	}
	r := n.Routes[index]
	ts := p.graph.Types
	fields := map[string]*BindingOptions{"": {Type: p.nodes[r.To].Input}}
	if r.Send != nil && r.Send.Make != "" {
		for key, t := range ts[r.Send.Make].Record {
			fields[key] = &BindingOptions{Type: t}
		}
	}
	out := n.result
	if r.Case != "" {
		out = Type(r.Case)
	}
	// Offer direct fields and nested record paths. Bound the picker even for
	// graphs with many repeated types. Deeper paths remain available in JSON.
	remaining := 1024
	var add func(string, Type, int)
	add = func(name string, t Type, depth int) {
		if remaining <= 0 {
			return
		}
		remaining--
		for _, f := range fields {
			if ts.assign(t, f.Type) {
				f.Choices = append(f.Choices, name)
			}
		}
		if depth == 0 {
			return
		}
		if k, arg := t.parts(); k == "outcome" {
			add(name+".tag", "string", 0)
			add(name+".data", "optional:"+arg, 0)
			return
		}
		nested := ts.fields(t)
		for _, key := range keys(nested) {
			add(name+"."+key, nested[key], depth-1)
		}
	}
	add("out", out, 3)
	add("input", n.Input, 3)
	add("root", p.graph.Input, 3)
	add("visits", "int", 0)
	for _, spec := range p.graph.Nodes {
		a := p.nodes[spec.ID]
		if a.owner != "" && a.Kind != "join" || a.Kind == "end" {
			continue
		}
		counts := p.prior(a.ID, id)
		if counts == [3]bool{false, true, false} {
			add("nodes."+a.ID+".output", a.result, 3)
		}
		if counts[1] || counts[2] {
			add("nodes."+a.ID+".previous.output", "optional:"+a.result, 0)
		}
	}
	return fields, nil
}
