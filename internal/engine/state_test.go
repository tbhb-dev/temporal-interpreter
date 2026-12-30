package engine

import (
	"reflect"
	"testing"
)

func graph() Definition {
	return Definition{Version: 1, Name: "loop", Budget: 12, Entry: "test", Types: map[string]Record{"Change": {"green": "bool"}, "Feedback": {"reason": "string"}}, Nodes: []Node{
		{ID: "test", Kind: "branch", Accept: []string{"Change"}, Routes: []Route{{"out_green", "done"}, {"", "fix"}}},
		{ID: "fix", Kind: "branch", Accept: []string{"Change"}, MaxVisits: 2, Exhausted: "human", Routes: []Route{{"", "test"}}},
		{ID: "human", Kind: "approval", Accept: []string{"Change", "Feedback"}, Routes: []Route{{"", "done"}}},
		{ID: "done", Kind: "end", Accept: []string{"Change", "Feedback"}},
	}}
}
func TestFixLoop(t *testing.T) {
	p, err := Compile(graph())
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Start(Value{"Change", map[string]any{"green": false}})
	if err != nil {
		t.Fatal(err)
	}
	var path []string
	for s.Next != "" {
		a, _, err := p.Current(s)
		if err != nil {
			t.Fatal(err)
		}
		again, _, _ := p.Current(s)
		if !reflect.DeepEqual(a, again) {
			t.Fatal("retry changed visit")
		}
		id := a.ID
		if a.Exhausted {
			id += "!"
		}
		path = append(path, id)
		if err := p.Advance(s, s.Input); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(path, []string{"test", "fix", "test", "fix", "test", "fix!", "human", "done"}) || s.Visits["fix"] != 2 {
		t.Fatal(path, s)
	}
}
func TestInvalidGraphs(t *testing.T) {
	for name, change := range map[string]func(*Definition){
		"unguarded":        func(d *Definition) { d.Nodes[1].MaxVisits = 0; d.Nodes[1].Exhausted = "" },
		"exhaustion cycle": func(d *Definition) { d.Nodes[1].Exhausted = "test" },
		"wrong port":       func(d *Definition) { d.Nodes[3].Accept = []string{"Change"} },
		"wrong guard":      func(d *Definition) { d.Nodes[0].Routes[0].When = "visits+1" },
		"unknown field":    func(d *Definition) { d.Nodes[0].Routes[0].When = "out_missing" },
		"missing fallback": func(d *Definition) { d.Nodes[0].Routes = d.Nodes[0].Routes[:1] },
		"duplicate":        func(d *Definition) { d.Nodes[1].ID = "test" },
	} {
		t.Run(name, func(t *testing.T) {
			d := graph()
			change(&d)
			if _, err := Compile(d); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
func TestValueBoundaries(t *testing.T) {
	d := graph()
	d.Budget = 1
	p, err := Compile(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Value{{"Change", map[string]any{"green": "false"}}, {"Feedback", map[string]any{"reason": "x"}}, {"Change", nil}} {
		if _, err := p.Start(bad); err == nil {
			t.Fatal(bad)
		}
	}
	s, _ := p.Start(Value{"Change", map[string]any{"green": true}})
	if err := p.Advance(s, Value{}); err == nil || s.Steps != 0 {
		t.Fatal("invalid output advanced")
	}
	if err := p.Advance(s, s.Input); err != nil || s.Next != "done" {
		t.Fatal(s, err)
	}
	if _, _, err := p.Current(s); err == nil {
		t.Fatal("budget ignored")
	}
}
