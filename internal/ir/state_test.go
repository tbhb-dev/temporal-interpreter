package ir

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T) ([]byte, Value) {
	t.Helper()
	g, err := os.ReadFile("../../examples/fix-loop.v2.json")
	if err != nil {
		t.Fatal(err)
	}
	return g, Value{Tag: "Change", Data: map[string]any{"revision": 0, "ciPassAt": 1, "reviewPassAt": 2}}
}
func TestLoop(t *testing.T) {
	g, v := fixture(t)
	p, err := Compile(g, Registry{})
	if err != nil {
		t.Fatal(err)
	}
	for _, threshold := range []int{2, 9} {
		v.Data["reviewPassAt"] = threshold
		s, err := p.Start(v, "one", 0)
		if err != nil {
			t.Fatal(err)
		}
		v.Data["reviewPassAt"] = 0
		var ids []string
		for !s.Done() {
			c, err := p.Current(s)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, c.ID)
			if _, err = p.Complete(s, "wrong", Value{}, false); err == nil {
				t.Fatal("stale completion")
			}
			var out Value
			if c.Kind == "script" && !c.Exhausted {
				if _, err = p.Complete(s, c.Token, Value{}, false); err == nil {
					t.Fatal("bad output")
				}
				again, _ := p.Current(s)
				if !reflect.DeepEqual(c, again) {
					t.Fatal("changed on error")
				}
				out = Value{Tag: "Revision", Data: map[string]any{"number": c.Visit}}
			}
			if c.Step == 5 && (c.Input.Data["priorReviewed"] != nil || c.Input.Data["comment"] != "Add a test for revision 1") {
				t.Fatal(c)
			}
			if c.Step == 9 {
				x := c.Input.Data["attempted"].(map[string]any)["data"].(map[string]any)
				if fmt.Sprint(x["priorReviewed"]) != "map[number:1]" {
					t.Fatal(c)
				}
			}
			tr, err := p.Complete(s, c.Token, out, false)
			if err != nil {
				t.Fatal(err)
			}
			if threshold == 9 && c.Step == 7 && tr.Sources["nodes.review.previous.output"] != 4 {
				t.Fatal(tr)
			}
			if out.Data != nil {
				out.Data["number"] = 42
			}
		}
		want := "test fix test review fix test review merge"
		if threshold == 9 {
			want = "test fix test review fix test review fix escalate abandoned"
		}
		if strings.Join(ids, " ") != want {
			t.Fatal(ids)
		}
	}
}
func TestReject(t *testing.T) {
	g, v := fixture(t)
	for _, pair := range [][2]string{{"out.number", "out.typo"}, {"nodes.review.previous.output", "nodes.review.output"}, {"\"to\": \"escalate\"", "\"to\": \"test\""}, {"\"budget\": 40", "\"budget\": 2,\"budget\": 40"}, {"\"ref\": \"root.revision\"", "\"template\": \"text\""}} {
		b := strings.Replace(string(g), pair[0], pair[1], 1)
		if _, err := Compile([]byte(b), Registry{}); err == nil {
			t.Fatal(pair)
		}
	}
	p, _ := Compile(g, Registry{})
	for _, token := range []string{"1.0", "1e0", "9007199254740992"} {
		v.Data["revision"] = json.Number(token)
		if _, err := p.Start(v, "test", 0); err == nil {
			t.Fatal(token)
		}
	}
}
func TestParallelWire(t *testing.T) {
	g, err := os.ReadFile("../../examples/parallel.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Compile(g, Registry{})
	if err != nil {
		t.Fatal(err)
	}
	_, v := fixture(t)
	state, err := p.Start(v, "parallel", 0)
	if err != nil {
		t.Fatal(err)
	}
	call, err := p.Current(state)
	if err != nil {
		t.Fatal(err)
	}
	calls, err := p.Branches(call)
	if err != nil {
		t.Fatal(err)
	}
	if calls[0].Token == calls[1].Token {
		t.Fatal("shared identity")
	}
	for _, branch := range calls {
		b, err := json.Marshal(branch)
		if err != nil {
			t.Fatal(err)
		}
		var got Call
		if err = json.Unmarshal(b, &got); err != nil || got.Token != branch.Token {
			t.Fatal(err)
		}
	}
	calls[0].Input.Data["revision"] = 9
	if fmt.Sprint(calls[1].Input.Data["revision"]) != "0" {
		t.Fatal("shared branch state")
	}
	yes := Value{Tag: "Verdict", Data: map[string]any{"passed": true, "revision": 0}}
	outputs := map[string]Value{"review": yes}
	if _, err = p.Join(call, outputs); err == nil {
		t.Fatal("partial join")
	}
	outputs["ci"] = yes
	out, err := p.Join(call, outputs)
	if err != nil {
		t.Fatal(err)
	}
	if tr, err := p.Complete(state, call.Token, out, false); err != nil || tr.Next != "results" {
		t.Fatal(tr, err)
	}
}

func TestInterpolationIsSinglePass(t *testing.T) {
	s := scope{program: &Program{graph: Graph{Types: Types{"Issue": {Record: Fields{"title": "string"}}}}}, vars: map[string]Type{"root": "Issue"}}
	f := frame{vars: map[string]any{"root": map[string]any{"title": "${missing}"}}, sources: map[string]int{}}
	render, err := s.template(`$${root.title} · ${root.title} · ${'é}'}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := render(f)
	if err != nil || got != `${root.title} · ${missing} · é}` {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"${}", "${root.title", "${root.typo}"} {
		if _, err = s.template(bad); err == nil {
			t.Fatal(bad)
		}
	}
	large, err := s.template(strings.Repeat("é", 32769))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = large(f); err == nil {
		t.Fatal("rendered more than 64KiB")
	}
}
