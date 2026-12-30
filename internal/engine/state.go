package engine

import "fmt"

// State is the continuation between invocations. Only a successful Advance
// changes it, so retrying an effect cannot consume a second visit.
type State struct {
	Next   string
	Input  Value
	Steps  int
	Visits map[string]int
}
type Invocation struct {
	Step      int    `json:"step"`
	ID        string `json:"id"`
	Visit     int    `json:"visit"`
	Exhausted bool   `json:"exhausted"`
	Input     Value  `json:"input"`
}

func (p *Program) Start(input Value) (*State, error) {
	id := p.definition.Entry
	if err := p.definition.Check(input, p.nodes[id].Accept); err != nil {
		return nil, err
	}
	return &State{Next: id, Input: input, Visits: map[string]int{}}, nil
}

func (p *Program) Current(s *State) (Invocation, Node, error) {
	n := p.nodes[s.Next]
	if n.ID == "" {
		return Invocation{}, n, fmt.Errorf("no current node")
	}
	if s.Steps >= p.definition.Budget {
		return Invocation{}, n, fmt.Errorf("transition budget exhausted at %s", n.ID)
	}
	count := s.Visits[n.ID]
	exhausted := n.MaxVisits > 0 && count >= n.MaxVisits
	if !exhausted {
		count++
	}
	return Invocation{s.Steps + 1, n.ID, count, exhausted, s.Input}, n, nil
}

func (p *Program) Advance(s *State, out Value) error {
	call, n, err := p.Current(s)
	if err != nil {
		return err
	}
	next := ""
	if call.Exhausted {
		if n.Exhausted == "" {
			return fmt.Errorf("%s: exhausted after %d visits", n.ID, call.Visit)
		}
		next = n.Exhausted
		out = call.Input
	} else {
		allowed := []string{call.Input.Tag}
		if n.Returns != "" {
			allowed = []string{n.Returns}
		}
		if err := p.definition.Check(out, allowed); err != nil {
			return fmt.Errorf("%s: %w", n.ID, err)
		}
		if n.Kind != "end" {
			next, err = p.route(n, out, call.Visit)
			if err != nil {
				return err
			}
		}
		s.Visits[n.ID] = call.Visit
	}
	s.Steps++
	s.Next, s.Input = next, out
	return nil
}

func (p *Program) bindings(out Value, visit int) map[string]any {
	bindings := map[string]any{"tag": out.Tag, "visits": int64(visit)}
	for k, v := range out.Data {
		if p.definition.Types[out.Tag][k] == "int" {
			switch x := v.(type) {
			case float64:
				v = int64(x)
			case int:
				v = int64(x)
			}
		}
		bindings["out_"+k] = v
	}
	return bindings
}

func (p *Program) route(n Node, out Value, visit int) (string, error) {
	bindings := p.bindings(out, visit)
	for i, g := range p.guards[n.ID] {
		result, _, err := g.Eval(bindings)
		if err != nil {
			return "", fmt.Errorf("%s route %d: %w", n.ID, i, err)
		}
		if result.Value() == true {
			return n.Routes[i].To, nil
		}
	}
	return n.Routes[len(n.Routes)-1].To, nil
}
