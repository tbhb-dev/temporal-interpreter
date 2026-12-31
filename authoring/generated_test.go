package authoring

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/build"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/token"
)

// All ranges are half-open. Compare the entire tiny input set before
// resolving byte offsets, including imports that supplied constraints.
type span struct {
	file       string
	start, end int
}

func (s span) editor(built, current map[string]string) ([4]int, bool) {
	src, ok := built[s.file]
	if !ok || !maps.Equal(built, current) {
		return [4]int{}, false
	}
	pos := func(i int) (int, int) {
		prefix := src[:i]
		return strings.Count(prefix, "\n"), len(utf16.Encode([]rune(prefix[strings.LastIndexByte(prefix, '\n')+1:])))
	}
	a, b := pos(s.start)
	c, d := pos(s.end)
	return [4]int{a, b, c, d}, true
}

func TestGeneratedOrigins(t *testing.T) {
	files := map[string]string{"generated.cue": read(t, "testdata/generated.cue"), "policy.cue": read(t, "testdata/policy.cue")}
	ctx := build.NewContext()
	policy := ctx.NewInstance("", nil)
	if err := policy.AddFile("policy.cue", files["policy.cue"]); err != nil {
		t.Fatal(err)
	}
	main := ctx.NewInstance("", func(_ token.Pos, path string) *build.Instance {
		if path != "example.org/policy" {
			t.Fatal(path)
		}
		return policy
	})
	if err := main.AddFile("generated.cue", files["generated.cue"]); err != nil {
		t.Fatal(err)
	}
	if err := main.Complete(); err != nil {
		t.Fatal(err)
	}
	v := cuecontext.New().BuildInstance(main)
	b, err := v.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	issues, err := problems(b)
	if err != nil || !slices.Equal(issues, []string{"steps.retry.on.expired", "steps.review.on.expired"}) {
		t.Fatal(issues, err)
	}
	check := func(n ast.Node, want string) span {
		t.Helper()
		s := span{n.Pos().Filename(), n.Pos().Offset(), n.End().Offset()}
		got := files[s.file][s.start:s.end]
		r, ok := s.editor(files, files)
		if !ok || got != want {
			t.Fatal(s, got, want)
		}
		t.Log(s.file, r, got)
		return s
	}
	for _, path := range issues {
		x := v.LookupPath(cue.ParsePath(path))
		primary := check(x.Source(), `"escalte"`)
		r, _ := primary.editor(files, files)
		if r != [4]int{5, 33, 5, 42} {
			t.Fatal(r)
		}
		for name := range files {
			changed := maps.Clone(files)
			changed[name] = "\n" + changed[name]
			if _, ok := primary.editor(files, changed); ok {
				t.Fatal("accepted outdated", name)
			}
		}
		op, args := x.Expr()
		if op != cue.AndOp || len(args) != 2 {
			t.Fatal(op, args)
		}
		for _, a := range args {
			field := a.Source().(*ast.Field)
			if field.Pos().Filename() == "policy.cue" {
				check(field.Value, "string")
			} else {
				check(field.Value, `"escalte"`)
			}
		}
	}
	check(v.LookupPath(cue.ParsePath("steps.retry")).Source(), `"\(name)": #Shared`)
	minutes := v.LookupPath(cue.ParsePath("steps.retry.withinMinutes"))
	d, ok := minutes.Default()
	if n, err := d.Int64(); !ok || err != nil || n != 30 {
		t.Fatal(n, err)
	}
	// Expr can omit a subsumed default. Inspect the declaration's syntax.
	field := d.Source().(*ast.Field)
	check(field, "withinMinutes: *30 | (int & >0)")
	check(field.Value.(*ast.BinaryExpr).X.(*ast.UnaryExpr).X, "30")
}
