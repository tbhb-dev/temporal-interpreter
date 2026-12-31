package ir

import (
	"encoding/json"
	"os"
	"testing"
)

func controlGraph(t *testing.T, name string) Graph {
	t.Helper()
	raw, err := os.ReadFile("../../examples/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var g Graph
	if err = Decode(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}
func compileControl(t *testing.T, g Graph) *Program {
	t.Helper()
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Compile(raw, Registry{})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func TestInvalidControl(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Graph)
	}{
		{"unknown group", func(g *Graph) { g.Nodes[0].Routes[0].Group = "absent" }},
		{"split group", func(g *Graph) { g.Nodes[0].Routes[1].Group = "" }},
		{"misplaced fallback", func(g *Graph) { g.Nodes[0].Routes[0] = Route{Otherwise: true, To: "browser"} }},
		{"bad operator", func(g *Graph) { g.Nodes[0].Routes[0].When = &Condition{Or: []Condition{{CEL: "true"}}} }},
		{"unreachable invalid CEL", func(g *Graph) {
			g.Nodes[0].Routes[0].When = &Condition{Or: []Condition{{CEL: "true"}, {CEL: "input.missing"}}}
		}},
		{"unsafe optional access", func(g *Graph) { g.Nodes[5].Routes[0].When = &Condition{CEL: "input.browser.data.passed"} }},
		{"missing outcome", func(g *Graph) { g.Types["Report"].Record["service"] = "Check" }},
		{"race without fallback", func(g *Graph) {
			g.Nodes[5].Returns = "Preview"
			for i := 8; i < len(g.Nodes); i++ {
				g.Nodes[i].Input = "Preview"
			}
		}},
		{"outside loop", func(g *Graph) { g.Nodes[9].Exit = "break" }},
		{"outside dispatch", func(g *Graph) { g.Nodes[8].Mode = "all" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := controlGraph(t, "selective")
			tc.change(&g)
			if _, err := compile(g, Registry{}, false); err == nil {
				t.Fatal("accepted invalid graph")
			}
		})
	}
}
func TestDecisionShortCircuitAndEvidence(t *testing.T) {
	g := controlGraph(t, "selective")
	n := &g.Nodes[0]
	n.Mode = "first"
	bad := Condition{CEL: "1 / 0 == 0"}
	n.Routes[0].When = &Condition{Or: []Condition{{CEL: "true"}, bad}}
	n.Routes[1].When = &bad
	p := compileControl(t, g)
	s, err := p.Start(Value{Tag: "Files", Data: map[string]any{"ui": true, "api": true, "draft": false, "hotfix": false}}, "test", 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Current(s)
	if err != nil {
		t.Fatal(err)
	}
	v := Value{Tag: "Check", Data: map[string]any{"passed": true}}
	if _, err = p.Join(c, map[string]Value{"service": v}); err == nil {
		t.Fatal("accepted skipped branch")
	}
	out, err := p.Join(c, map[string]Value{"browser": v})
	if err != nil {
		t.Fatal(err)
	}
	out.Data["service"] = envelope(completed(v))
	if _, err = p.Complete(s, c.Token, out, false); err == nil {
		t.Fatal("forged completion")
	}
	out.Data["service"] = envelope(skipped())
	var d Inspection
	if _, err = p.Step(s, c.Token, out, false, &d); err != nil || d.Decisions[1].Reason != "lower priority" {
		t.Fatal(d, err)
	}
	if len(d.Evaluations) != 3 {
		t.Fatal("short circuit", d.Evaluations)
	}
}
func TestRaceFallback(t *testing.T) {
	g := controlGraph(t, "contest")
	n := &g.Nodes[4]
	if n.Kind != "race" {
		t.Fatal(n.ID)
	}
	n.Routes[0].When = &Condition{CEL: "false"}
	n.Routes[1].Otherwise = true
	g.Entry = Route{To: n.ID}
	g.Input = n.Input
	g.Nodes = g.Nodes[4:]
	p := compileControl(t, g)
	v := map[string]any{"name": "archive", "revision": 0}
	s, err := p.Start(Value{Tag: "Builds", Data: map[string]any{"mac": v, "linux": v}}, "fallback", 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Current(s)
	if err != nil {
		t.Fatal(err)
	}
	calls, err := p.Branches(c)
	if err != nil || len(calls) != 1 || calls[0].ID != "west" {
		t.Fatal(calls, err)
	}
	group, err := p.Group(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, done, err := group.Complete("west", Value{}, true); !done || err == nil {
		t.Fatal("all failed must fail")
	}
}

func TestPullEventRoutes(t *testing.T) {
	p := compileControl(t, controlGraph(t, "pull-events"))
	raw, err := os.ReadFile("../../examples/pull-event-inputs.json")
	if err != nil {
		t.Fatal(err)
	}
	var inputs map[string]Value
	if err := Decode(raw, &inputs); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"Push": "refreshHead", "Late CI": "archiveStale", "Late review": "archiveStale",
		"Failed job": "startFix", "Changes requested": "startFix",
		"Review during fix": "attachEvidence", "Job during fix": "attachEvidence",
		"Green job": "reconcile", "Advisory failure": "reconcile", "Approved": "reconcile",
		"Close": "confirmClosure", "Sync": "reconcile",
	}
	if len(inputs) != len(want) {
		t.Fatal("every event fixture needs an expected route")
	}
	for name, target := range want {
		t.Run(name, func(t *testing.T) {
			input := inputs[name]
			s, err := p.Start(input, name, 0)
			if err != nil {
				t.Fatal(err)
			}
			for !s.Done() {
				call, err := p.Current(s)
				if err != nil {
					t.Fatal(err)
				}
				if call.Kind == "end" {
					if call.ID != target {
						t.Fatalf("got %s, want %s", call.ID, target)
					}
					if target == "startFix" || target == "attachEvidence" {
						reason := map[string]string{"JobCompleted": "FailedCI", "ReviewSubmitted": "ChangesRequested"}
						if call.Input.Tag != reason[input.Tag] {
							t.Fatalf("lost repair reason: %v", call.Input)
						}
					}
				}
				if _, err := p.Complete(s, call.Token, call.Input, false); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestSubscriptionEntry(t *testing.T) {
	for _, tc := range []struct {
		index   int
		subject string
	}{{0, "github.*"}, {0, "a..b"}, {0, "runs.>"}, {1, "github.pull.wake"}} {
		g := controlGraph(t, "pull-events")
		g.Nodes[tc.index].Subscribe = tc.subject
		raw, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Compile(raw, Registry{}); err == nil {
			t.Fatalf("accepted %q at %d", tc.subject, tc.index)
		}
	}
}
