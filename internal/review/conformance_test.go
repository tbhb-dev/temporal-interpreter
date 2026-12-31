package review

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// Compare exact reachable prefixes with an independently written relation.
// Replaying each prefix afresh also exercises order independence of the fixtures.
func TestV2Conformance(t *testing.T) {
	file := os.Getenv("TLC_V2")
	if file == "" {
		t.Skip("run spec/check.sh for the independent v2 model")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	type key struct{ mode, path, mask, result int }
	want := map[key]bool{}
	for _, block := range strings.Split(strings.TrimSpace(string(data)), "\n\n") {
		var k key
		var idx int
		if n, err := fmt.Sscanf(block, "State %d:\ns = <<%d, %d, %d, %d>>", &idx, &k.mode, &k.path, &k.mask, &k.result); err != nil || n != 5 {
			t.Fatal(block)
		}
		want[k] = true
	}
	total := len(want)
	raw, err := os.ReadFile("../../examples/contest.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ir.Compile(raw, ir.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	input := ir.Value{Tag: "Change", Data: map[string]any{"revision": 0, "ciPassAt": 1, "reviewPassAt": 2}}
	state, err := p.Start(input, "test", 0)
	if err != nil {
		t.Fatal(err)
	}
	fork, err := p.Current(state)
	if err != nil {
		t.Fatal(err)
	}
	artifacts := map[string]ir.Value{}
	for _, name := range []string{"linux", "mac"} {
		artifacts[name] = ir.Value{Tag: "Artifact", Data: map[string]any{"name": name, "revision": 0}}
	}
	built, err := p.Join(fork, artifacts)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		c, err := p.Current(state)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = p.Complete(state, c.Token, built, false); err != nil {
			t.Fatal(err)
		}
	}
	race, err := p.Current(state)
	if err != nil {
		t.Fatal(err)
	}
	loopRaw, err := os.ReadFile("../../examples/iteration.json")
	if err != nil {
		t.Fatal(err)
	}
	loop, err := ir.Compile(loopRaw, ir.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	observe := func(mode int, events []int) (mask, result int) {
		if mode == 4 {
			value := ir.Value{Tag: "Attempt", Data: map[string]any{"number": 0, "checks": 0, "skipUntil": 2, "stopAt": 3}}
			state, err := loop.Start(value, "loop", 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range events {
				if result != 0 {
					break
				}
				c, err := loop.Current(state)
				if err != nil {
					t.Fatal(err)
				}
				mask = c.Visit
				value.Data["checks"] = map[int]int{2: 1, 3: 1}[e]
				exit := map[int]string{1: "continue", 2: "break"}[e]
				tr, err := loop.StepExit(state, c.Token, value, false, exit, nil)
				if err != nil {
					t.Fatal(err)
				}
				if tr.Next == "done" {
					result = 8
					continue
				}
				next, err := loop.Current(state)
				if err != nil {
					t.Fatal(err)
				}
				if next.Exhausted {
					tr, err = loop.Complete(state, next.Token, ir.Value{}, false)
					if err != nil || tr.Next != "limit" {
						t.Fatal(tr, err)
					}
					result = 9
				}
			}
			return
		}
		if mode == 3 {
			r := Record{View: View{Stage: "Choosing", Current: 1}, Provider: "fixture", Input: Subject{Maker: "claude", Version: 1}}
			if err := r.Apply("ChooseReviewer", Reply{}, 1); err != nil {
				t.Fatal(err)
			}
			for _, e := range events {
				switch e {
				case 1:
					_ = r.Apply("Judge", Reply{Verdict: "approve"}, 2)
				case 4:
					_ = r.Advance(2)
				case 5:
					before := r
					if err := r.Apply("ReadReview", Reply{}, 3); err != nil || !reflect.DeepEqual(before, r) {
						t.Fatal("duplicate wake changed the record")
					}
				case 6:
					_ = r.Apply("CheckVerdict", Reply{}, 4)
				}
			}
			if r.Verdict != "" {
				mask = 1
			}
			if r.Stage == "Outdated" {
				result = 5
			}
			if r.Counted {
				result = 6
			}
			return
		}
		call := fork
		if mode == 2 {
			call = race
		}
		group, err := p.Group(call)
		if err != nil {
			t.Fatal(err)
		}
		names := []string{"linux", "mac"}
		if mode == 2 {
			names = []string{"east", "west"}
		}
		for _, e := range events {
			if e == 3 {
				group.Cancel()
				if result == 0 {
					result = 4
				}
				continue
			}
			i := (e - 1) % 2
			id := names[i]
			v := artifacts[id]
			if mode == 2 {
				v = ir.Value{Tag: "Mirror", Data: map[string]any{"name": id}}
			}
			out, done, err := group.Complete(id, v, e > 2)
			if result == 0 {
				mask |= 1 << i
			}
			if !done {
				continue
			}
			if result != 0 {
				t.Fatalf("second completion on %v", events)
			}
			switch {
			case err != nil:
				result = 7
			case out.Tag == "Builds":
				if len(out.Data) != 2 {
					t.Fatal(out)
				}
				result = 3
			case out.Data["name"] == "east":
				result = 1
			case out.Data["name"] == "west":
				result = 2
			default:
				t.Fatal(out)
			}
		}
		return
	}
	var walk func(int, int, []int, []int)
	walk = func(mode, path int, events, alphabet []int) {
		mask, result := observe(mode, events)
		k := key{mode, path, mask, result}
		if !want[k] {
			t.Fatalf("Go-only prefix %+v", k)
		}
		delete(want, k)
		if len(events) < 4 {
			for _, e := range alphabet {
				walk(mode, 10*path+e, append(events, e), alphabet)
			}
		}
	}
	for _, mode := range []int{1, 2} {
		walk(mode, 1, nil, []int{1, 2, 3, 7, 8})
	}
	walk(3, 1, nil, []int{1, 4, 5, 6})
	walk(4, 1, nil, []int{1, 2, 3, 4})
	for k := range want {
		t.Fatalf("TLC-only prefix %+v", k)
	}
	t.Logf("%d matching v2 prefixes", total)
}
