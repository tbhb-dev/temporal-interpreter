package ir

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Fixture subset: one flat select with event-only guards and a final
// fallback. Use the actual compiled predicates, without starting a run.
func eventWitnesses(t *testing.T, n *node, required map[string]string) []string {
	t.Helper()
	var findings []string
	for _, event := range keys(required) {
		if event != "timeout" && !slices.Contains(n.Signals, event) {
			findings = append(findings, "undeclared "+event)
		}
	}
	simple := regexp.MustCompile(`^out\.event (==|!=) '[a-z]+'$`)
	for i, r := range n.Routes {
		if r.Group != "" || r.Case != "" || r.When != nil && !simple.MatchString(r.When.CEL) {
			return append(findings, fmt.Sprintf("unknown /routes/%d", i))
		}
	}
	for _, event := range append(slices.Clone(n.Signals), "timeout") {
		f := frame{vars: map[string]any{"out": map[string]any{"event": event}}, sources: map[string]int{}}
		var matches []int
		for i, e := range n.choices {
			if e.guard == nil {
				continue
			}
			ok, err := e.guard(f)
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				matches = append(matches, i)
			}
		}
		if len(matches) > 1 {
			findings = append(findings, fmt.Sprintf("overlap %s %v", event, matches))
		}
		selected, _, err := n.choose(f, Value{}, nil)
		if err != nil || len(selected) != 1 {
			t.Fatal(err, selected)
		}
		dest := n.choices[selected[0]].to
		want, known := required[event]
		if !known {
			findings = append(findings, "unspecified "+event)
		} else if dest != want {
			findings = append(findings, fmt.Sprintf("%s -> %s expected %s", event, dest, want))
		}
	}
	return findings
}

func TestEventWitnesses(t *testing.T) {
	const source = `{"version":2,"name":"Gate","types":{"Job":{"record":{"score":"int"}},"Decision":{"record":{"event":"string"}}},"input":"Job","entry":{"to":"gate"},"budget":2,"nodes":[
 {"id":"gate","kind":"select","input":"Job","returns":"Decision","signals":["answered"],"timeoutSeconds":4,"routes":[{"to":"consume"}]},
 {"id":"escalate","kind":"end","input":"Decision"},{"id":"consume","kind":"end","input":"Decision"}]}`
	required := map[string]string{"answered": "consume", "timeout": "escalate", "cancelled": "escalate"}
	route := func(expr, to string) Route { return Route{When: &Condition{CEL: expr}, To: to} }
	answer := route("out.event == 'answered'", "consume")
	timeout := route("out.event == 'timeout'", "escalate")
	other := route("out.event != 'answered'", "escalate")
	for _, tc := range []struct {
		name   string
		guards []Route
		want   []string
	}{
		{"correct", []Route{other}, nil},
		{"reversed", []Route{route("out.event == 'answered'", "escalate")}, []string{"answered -> escalate expected consume", "cancelled -> consume expected escalate", "timeout -> consume expected escalate"}},
		{"overlap", []Route{answer, route("out.event != 'timeout'", "escalate"), timeout}, []string{"overlap answered [0 1]"}},
		{"reordered", []Route{route("out.event != 'timeout'", "escalate"), answer, timeout}, []string{"overlap answered [0 1]", "answered -> escalate expected consume"}},
		{"missing-signal", []Route{other}, []string{"undeclared cancelled"}},
		{"missing-route", []Route{timeout}, []string{"cancelled -> consume expected escalate"}},
		{"data", []Route{route("input.score > 0", "consume"), other}, []string{"unknown /routes/0"}},
		{"extra", []Route{other}, []string{"unspecified retry"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var g Graph
			if err := Decode([]byte(source), &g); err != nil {
				t.Fatal(err)
			}
			gate := &g.Nodes[0]
			if tc.name != "missing-signal" {
				gate.Signals = append(gate.Signals, "cancelled")
			}
			if tc.name == "extra" {
				gate.Signals = append(gate.Signals, "retry")
			}
			gate.Routes = append(tc.guards, gate.Routes...)
			p := compileControl(t, g)
			got := eventWitnesses(t, p.nodes["gate"], required)
			if !slices.Equal(got, tc.want) {
				t.Fatal(got)
			}
			t.Log(got)
		})
	}
}

// Both nodes spend their sole normal visit before the limit-only cycle.
// Cutting either exhausted edge must make this same graph admissible.
func TestExhaustedWitness(t *testing.T) {
	for _, cut := range []string{"a", "b", ""} {
		loop := cut == ""
		g := Graph{Version: 2, Name: "Limits", Budget: 8, Input: "Job", Entry: Route{To: "a"}, Types: Types{"Job": {Record: Fields{"score": "int"}}}}
		for _, id := range []string{"a", "b"} {
			next := map[string]string{"a": "b", "b": "a"}[id]
			limit := next
			if id == cut {
				limit = "done"
			}
			g.Nodes = append(g.Nodes, Node{ID: id, Kind: "branch", Input: "Job", MaxVisits: 1, Routes: []Route{{To: next}}, Exhausted: &Route{To: limit, Send: &Binding{Ref: "root"}}})
		}
		g.Nodes = append(g.Nodes, Node{ID: "done", Kind: "end", Input: "Job"})
		raw, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Compile(raw, Registry{})
		if !loop && err != nil || loop && (err == nil || !strings.Contains(err.Error(), "unbounded cycle at a")) {
			t.Fatal(loop, err)
		}
		t.Logf("a.limit -> %s, b.limit -> %s: %v", g.Nodes[0].Exhausted.To, g.Nodes[1].Exhausted.To, err)
	}
}
