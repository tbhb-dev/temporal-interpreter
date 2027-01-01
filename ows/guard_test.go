package ows

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/itchyny/gojq"
	"go.yaml.in/yaml/v3"
)

// Proofs are conditional on a flat object with required boolean enabled
// and string state. Extra fields may be present. -1 means unknown count.
type proof struct {
	kind  string
	count int
}

var unknown = proof{"?", -1}

func infer(q *gojq.Query, reads map[string]bool) proof {
	if q.Meta != nil || len(q.Imports)+len(q.FuncDefs) != 0 {
		return unknown
	}
	if q.Left != nil {
		a, b := infer(q.Left, reads), infer(q.Right, reads)
		switch q.Op {
		case gojq.OpComma:
			if a.count < 0 || b.count < 0 {
				return unknown
			}
			if a.count == 0 {
				return b
			}
			if b.count == 0 {
				return a
			}
			return proof{"array", a.count + b.count}
		case gojq.OpEq, gojq.OpNe, gojq.OpAnd, gojq.OpOr:
			if a.count == 1 && b.count == 1 {
				return proof{"bool", 1}
			}
		}
		return unknown
	}
	x := q.Term
	if x == nil || len(x.SuffixList) != 0 {
		return unknown
	}
	switch x.Type {
	case gojq.TermTypeQuery:
		return infer(x.Query, reads)
	case gojq.TermTypeTrue, gojq.TermTypeFalse:
		return proof{"bool", 1}
	case gojq.TermTypeNull:
		return proof{"null", 1}
	case gojq.TermTypeString:
		if x.Str.Queries == nil {
			return proof{"string", 1}
		}
	case gojq.TermTypeIndex:
		if name := x.Index.Name; name != "" {
			reads[name] = true
			switch name {
			case "enabled":
				return proof{"bool", 1}
			case "state":
				return proof{"string", 1}
			}
		}
	case gojq.TermTypeFunc:
		if x.Func.Name == "empty" && len(x.Func.Args) == 0 {
			return proof{"null", 0}
		}
	}
	return unknown
}

func analyze(src string) (string, proof, []string) {
	if len(src) > 256 {
		return "unknown", unknown, nil
	}
	q, err := gojq.Parse(src)
	if err != nil {
		return "syntax", unknown, nil
	}
	reads := map[string]bool{}
	p := infer(q, reads)
	if p == unknown {
		return "unknown", p, nil
	}
	state := "invalid"
	if p.count == 1 && p.kind == "bool" {
		state = "valid"
	}
	return state, p, slices.Sorted(maps.Keys(reads))
}

func TestAnalysis(t *testing.T) {
	for _, c := range []struct {
		src, state string
		n          int
		deps       string
	}{
		{`.enabled and (.state == "ok")`, "valid", 1, "[enabled state]"},
		{`.state != null or false`, "valid", 1, "[state]"},
		{"empty, true", "valid", 1, "[]"},
		{"empty", "invalid", 0, "[]"}, {"null", "invalid", 1, "[]"},
		{".state", "invalid", 1, "[state]"}, {"true,false", "invalid", 2, "[]"},
		{".missing", "unknown", -1, "[]"}, {"true or .missing", "unknown", -1, "[]"},
		{".enabled?", "unknown", -1, "[]"}, {"now", "unknown", -1, "[]"},
		{".[]", "unknown", -1, "[]"}, {"$context.x", "unknown", -1, "[]"},
		{`true,error("late")`, "unknown", -1, "[]"},
		{".enabled ==", "syntax", -1, "[]"},
	} {
		state, p, reads := analyze(c.src)
		if state != c.state || p.count != c.n || fmt.Sprint(reads) != c.deps {
			t.Errorf("%s: %s %v %v", c.src, state, p, reads)
		}
	}
	// The parser supplies the start of the containing YAML scalar.
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("if: '${ .state }'\n"), &doc); err != nil {
		t.Fatal(err)
	}
	n := doc.Content[0].Content[1]
	if state, _, _ := analyze(n.Value[2 : len(n.Value)-1]); state != "invalid" || n.Line != 1 || n.Column != 5 {
		t.Fatal(n)
	}
}

const predicate = `.enabled and (.state == "ok")`

func TestFiniteGuards(t *testing.T) {
	atoms := []string{".enabled", `.state == "ok"`, "true", "false"}
	count := 0
	for _, a := range atoms {
		for _, b := range atoms {
			for _, op := range []string{"and", "or", "==", "!="} {
				src := "(" + a + ") " + op + " (" + b + ")"
				state, _, deps := analyze(src)
				if state != "valid" {
					t.Fatal(src, state)
				}
				for _, enabled := range []bool{false, true} {
					for _, s := range []string{"ok", "other"} {
						values := map[string]bool{".enabled": enabled, `.state == "ok"`: s == "ok", "true": true}
						l, r := values[a], values[b]
						want := map[string]bool{"and": l && r, "or": l || r, "==": l == r, "!=": l != r}[op]
						input := object{"enabled": enabled, "state": s}
						for k := range input {
							if !slices.Contains(deps, k) {
								delete(input, k)
							}
						}
						got, f := jq(src, input, nil)
						if f != nil || got != want {
							t.Fatalf("%s on %v: want %v got %v %v", src, input, want, got, f)
						}
						count++
					}
				}
			}
		}
	}
	t.Log("finite evaluations", count)
}

func BenchmarkGuard(b *testing.B) {
	input := object{"enabled": true, "state": "ok"}
	q, _ := gojq.Parse(predicate)
	code, err := gojq.Compile(q)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("author", func(b *testing.B) {
		for b.Loop() {
			analyze(predicate)
		}
	})
	b.Run("current", func(b *testing.B) {
		for b.Loop() {
			jq(predicate, input, nil)
		}
	})
	b.Run("compiled", func(b *testing.B) {
		for b.Loop() {
			it := code.Run(input)
			if v, ok := it.Next(); !ok || v != true {
				b.Fatal(v)
			}
			if _, ok := it.Next(); ok {
				b.Fatal("extra")
			}
		}
	})
}

// Only generate reviewed, finite forms. Shrinking the byte string removes
// suffix operations or simplifies a choice within the grammar.
func FuzzGuardProof(f *testing.F) {
	f.Add([]byte{0, 1, 2})
	f.Add([]byte{3, 5, 0, 2})
	f.Add([]byte{4, 0, 1, 5})
	f.Fuzz(func(t *testing.T, choices []byte) {
		if len(choices) == 0 || len(choices) > 6 {
			return
		}
		atoms := []string{".enabled", ".state", "true", "null", "empty", `"ok"`}
		ops := []string{"and", "or", "==", "!=", ","}
		src := atoms[int(choices[0])%len(atoms)]
		for _, v := range choices[1:] {
			src = fmt.Sprintf("(%s) %s %s", src, ops[int(v)/len(atoms)%len(ops)], atoms[int(v)%len(atoms)])
		}
		state, p, _ := analyze(src)
		if state == "unknown" {
			return
		}
		q, err := gojq.Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		it := q.Run(object{"enabled": choices[0]%2 == 0, "state": "ok"})
		n, kind := 0, "null"
		for v, ok := it.Next(); ok; v, ok = it.Next() {
			n++
			switch v.(type) {
			case bool:
				kind = "bool"
			case string:
				kind = "string"
			case nil:
				kind = "null"
			default:
				t.Fatal(src, v)
			}
		}
		if n > 1 {
			kind = "array"
		}
		if n != p.count || kind != p.kind || (state == "valid") != (n == 1 && kind == "bool") {
			t.Fatal(src, state, p, n, kind)
		}
	})
}
