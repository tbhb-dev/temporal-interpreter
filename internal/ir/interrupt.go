package ir

import "fmt"

// Interrupts are terminal and graph-wide. Domain records (Question and
// Review) have their own retirement rules that cannot be bypassed this way.
func (p *Program) interrupts() error {
	if len(p.graph.On) == 0 {
		return nil
	}
	for _, n := range p.graph.Nodes {
		if n.Kind == "activity" {
			return fmt.Errorf("registered activities require record-driven interrupts")
		}
	}
	for _, event := range keys(p.graph.On) {
		n := p.nodes[p.graph.On[event]]
		if !ident.MatchString(event) || n == nil || n.Kind != "end" {
			return fmt.Errorf("invalid terminal interrupt %q", event)
		}
		fields := p.graph.Types[string(n.Input)].Record
		if len(fields) != 1 || fields["event"] != "string" {
			return fmt.Errorf("interrupt %s needs an event record", event)
		}
	}
	return nil
}

func (p *Program) Handles(event string) bool { return p.graph.On[event] != "" }
func (p *Program) Interruptible() bool       { return len(p.graph.On) > 0 }

func (p *Program) Interrupt(c Call, event string) (Call, error) {
	id := p.graph.On[event]
	if id == "" || c.Kind == "end" {
		return Call{}, fmt.Errorf("interrupt %q is not available", event)
	}
	var terminal Call
	terminal.Step = c.Step + 1
	terminal.Visit = 1
	terminal.ID = id
	terminal.Kind = "end"
	terminal.Input = Value{Tag: string(p.nodes[id].Input), Data: map[string]any{"event": event}}
	return terminal, nil
}
