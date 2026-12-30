package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The dump carries the full result path. Equality of both prefix sets
// catches extra as well as missing transitions, including early stops.
func TestInterpreterConformance(t *testing.T) {
	file := os.Getenv("TLC_STATES")
	if file == "" {
		t.Skip("run spec/check.sh to generate the independent state set")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	type state struct{ limit, budget, no, yes, exit, work, branch, end, path, steps, pc, bit int }
	want := map[state]bool{}
	for _, block := range strings.Split(strings.TrimSpace(string(data)), "\n\n") {
		var s state
		var index int
		n, err := fmt.Sscanf(block, "State %d:\n/\\ visits = <<%d, %d, %d>>\n/\\ cfg = <<%d, %d, %d, %d, %d>>\n/\\ path = %d\n/\\ steps = %d\n/\\ pc = %d\n/\\ bit = %d",
			&index, &s.work, &s.branch, &s.end, &s.limit, &s.budget, &s.no, &s.yes, &s.exit, &s.path, &s.steps, &s.pc, &s.bit)
		if err != nil || n != 13 {
			t.Fatalf("unexpected TLC dump: %s (%v)", block, err)
		}
		want[s] = true
	}
	total := len(want)
	ids := []string{"", "work", "branch", "end"}
	check := func(limit, budget, no, yes, exit int) {
		fallback := "work"
		if exit == 2 {
			fallback = "end"
		}
		tags := []string{"Bit"}
		d := Definition{Version: 1, Name: "conformance", Budget: budget, Entry: "work", Types: map[string]Record{"Bit": {"bit": "int"}}, Nodes: []Node{
			{ID: "work", Kind: "script", Accept: tags, Returns: "Bit", Code: "def run(tag, data):\n    return data", MaxVisits: limit, Exhausted: ids[exit], Routes: []Route{{"out_bit == 1", ids[yes]}, {"", ids[no]}}},
			{ID: "branch", Kind: "branch", Accept: tags, Routes: []Route{{"out_bit == 1", "end"}, {"", fallback}}},
			{ID: "end", Kind: "end", Accept: tags},
		}}
		p, err := Compile(d)
		if err != nil {
			t.Fatal(err)
		}
		value := func(bit int) Value { return Value{"Bit", map[string]any{"bit": float64(bit)}} }
		start, err := p.Start(value(0))
		if err != nil {
			t.Fatal(err)
		}
		var visit func(*State, int)
		visit = func(s *State, path int) {
			bit := int(s.Input.Data["bit"].(float64))
			pc := map[string]int{"work": 1, "branch": 2, "end": 3, "": 0}[s.Next]
			k := state{limit, budget, no, yes, exit, s.Visits["work"], s.Visits["branch"], s.Visits["end"], path, s.Steps, pc, bit}
			if !want[k] {
				t.Fatalf("Go-only prefix %+v", k)
			}
			delete(want, k)
			call, _, err := p.Current(s)
			if err != nil {
				if s.Next != "" && s.Steps != budget {
					t.Fatal(err)
				}
				return
			}
			b, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			choices := []int{bit}
			if call.ID == "work" {
				if call.Exhausted {
					choices = []int{1 - bit}
				} else {
					choices = []int{0, 1}
				}
			}
			for _, choice := range choices {
				var restored State
				if err := json.Unmarshal(b, &restored); err != nil {
					t.Fatal(err)
				}
				retry, _, err := p.Current(&restored)
				if err != nil || !reflect.DeepEqual(call, retry) {
					t.Fatalf("changed on retry: %+v", k)
				}
				if err := p.Advance(&restored, value(choice)); err != nil {
					t.Fatal(err)
				}
				visit(&restored, 2*path+int(restored.Input.Data["bit"].(float64)))
			}
		}
		visit(start, 1)
	}
	for limit := 1; limit <= 2; limit++ {
		for budget := 1; budget <= 6; budget++ {
			for no := 1; no <= 3; no++ {
				for yes := 1; yes <= 3; yes++ {
					for exit := 2; exit <= 3; exit++ {
						check(limit, budget, no, yes, exit)
					}
				}
			}
		}
	}
	for k := range want {
		t.Fatalf("TLC-only prefix %+v", k)
	}
	t.Logf("Go and TLC agree on %d prefixes across 216 graph configurations", total)
}
