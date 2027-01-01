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
	cueerrors "cuelang.org/go/cue/errors"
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

func generatedWaits(t *testing.T, files map[string]string) cue.Value {
	t.Helper()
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
	return cuecontext.New().BuildInstance(main)
}

func TestGeneratedOrigins(t *testing.T) {
	files := map[string]string{"generated.cue": read(t, "testdata/generated.cue"), "policy.cue": read(t, "testdata/policy.cue")}
	v := generatedWaits(t, files)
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

// Equal output does not tell an editor whether it can change just the
// literal in the workflow. Rebuild after editing each contributor.
func TestGeneratedEdit(t *testing.T) {
	var baseline string
	for _, policy := range []string{`"escalte"`, `*"escalte" | string`} {
		files := map[string]string{
			"generated.cue": read(t, "testdata/generated.cue"),
			"policy.cue":    strings.Replace(read(t, "testdata/policy.cue"), "expired: string", "expired: "+policy, 1),
		}
		v := generatedWaits(t, files)
		x := v.LookupPath(cue.ParsePath("steps.retry.on.expired"))
		op, args := x.Expr()
		t.Logf("policy=%s pos=%s source=%T op=%s contributors=%d", policy, x.Pos(), x.Source(), op, len(args))
		if op != cue.AndOp || len(args) != 2 || x.Pos().Filename() != "generated.cue" {
			t.Fatal(x.Pos(), op, args)
		}
		sites := map[string]span{}
		for _, arg := range args {
			n := arg.Source().(*ast.Field).Value
			if binary, ok := n.(*ast.BinaryExpr); ok {
				n = binary.X.(*ast.UnaryExpr).X
			}
			site := span{n.Pos().Filename(), n.Pos().Offset(), n.End().Offset()}
			r, ok := site.editor(files, files)
			src := files[site.file]
			col := 33
			if site.file == "policy.cue" {
				col = 17
				if strings.HasPrefix(policy, "*") {
					col++
				}
			}
			if !ok || r != [4]int{5, col, 5, col + 9} || src[site.start:site.end] != `"escalte"` {
				t.Fatal(site, r)
			}
			sites[site.file] = site
			t.Logf("contributor %s %v", site.file, r)
		}
		if len(sites) != 2 {
			t.Fatal(sites)
		}
		for _, edit := range []string{"none", "generated.cue", "policy.cue", "both"} {
			changed := maps.Clone(files)
			for name, src := range files {
				if edit == name || edit == "both" {
					site := sites[name]
					changed[name] = src[:site.start] + `"escalate"` + src[site.end:]
				}
			}
			raw, err := generatedWaits(t, changed).MarshalJSON()
			if policy == `"escalte"` && (edit == "generated.cue" || edit == "policy.cue") {
				if err == nil || !strings.Contains(err.Error(), "conflicting values") {
					t.Fatal(edit, err)
				}
				t.Logf("edit=%s %v", edit, err)
				continue
			}
			if err != nil {
				t.Fatal(edit, err)
			}
			if edit == "none" {
				if baseline != "" && string(raw) != baseline {
					t.Fatal(string(raw), baseline)
				}
				baseline = string(raw)
			}
			issues, err := problems(raw)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"steps.retry.on.expired", "steps.review.on.expired"}
			if edit == "generated.cue" || edit == "both" {
				want = nil
			}
			if !slices.Equal(issues, want) {
				t.Fatal(policy, edit, issues)
			}
			t.Logf("edit=%s issues=%v", edit, issues)
		}
	}
}

// Compare a bound on the alternative with a bound on the whole default.
func TestImportedDeadline(t *testing.T) {
	main := strings.Replace(read(t, "testdata/generated.cue"), "escalte", "escalate", 1)
	policy := read(t, "testdata/policy.cue")
	for _, tc := range []struct {
		expr string
		want int64
	}{
		{"*1441 | (int & >0 & <=1440)", 1441},
		{"(*1441 | int) & >0 & <=1440", 0},
		{"(*1440 | int) & >0 & <=1440", 1440},
	} {
		for _, explicit := range []bool{false, true} {
			src, want := main, tc.want
			if explicit {
				src = strings.Replace(src, `": #Shared`, `": #Shared & {withinMinutes: 5}`, 1)
				want = 5
			}
			files := map[string]string{"generated.cue": src, "policy.cue": strings.Replace(policy, "*30 | (int & >0)", tc.expr, 1)}
			v := generatedWaits(t, files)
			err := v.Validate(cue.Concrete(true))
			t.Logf("expr=%s explicit=%t concrete=%s", tc.expr, explicit, cueerrors.Details(err, nil))
			if _, exportErr := v.MarshalJSON(); (exportErr == nil) != (want != 0) {
				t.Fatal(exportErr)
			}
			if want == 0 {
				if err == nil || !strings.Contains(err.Error(), "incomplete value") {
					t.Fatal("expected incomplete waits", err)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range []string{"review", "retry"} {
				n, err := v.LookupPath(cue.ParsePath("steps." + step + ".withinMinutes")).Int64()
				if err != nil || n != want {
					t.Fatal(step, n, err)
				}
			}
		}
	}
}

// Force an independent policy check even if every consumer overrides it.
func TestPolicyDefault(t *testing.T) {
	for _, n := range []string{"1440", "1441"} {
		src := strings.Replace(read(t, "testdata/policy.cue"), "*30 | (int & >0)", "*#Default | #Minutes", 1) +
			"\n#Minutes: int & >0 & <=1440\n#Default: #Minutes & " + n + "\n"
		policy := cuecontext.New().CompileString(src, cue.Filename("policy.cue"))
		err := policy.LookupPath(cue.ParsePath("#Default")).Validate(cue.Concrete(true))
		if n == "1441" {
			if err == nil {
				t.Fatal("accepted invalid default")
			}
			detail := cueerrors.Details(err, nil)
			if !strings.Contains(detail, "policy.cue:9:22") || !strings.Contains(detail, "policy.cue:10:22") {
				t.Fatal(detail)
			}
			t.Log(detail)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		v := generatedWaits(t, map[string]string{"policy.cue": src, "generated.cue": read(t, "testdata/generated.cue")})
		if got, err := v.LookupPath(cue.ParsePath("steps.retry.withinMinutes")).Int64(); err != nil || got != 1440 {
			t.Fatal(got, err)
		}
	}
}

// Both diagnostics identify the same literal. The desired routes differ.
// Compare a shared substitution with per-wait choices in the comprehension.
func TestGeneratedRouteFix(t *testing.T) {
	files := map[string]string{"generated.cue": read(t, "testdata/generated.cue"), "policy.cue": read(t, "testdata/policy.cue")}
	base := strings.Replace(files["generated.cue"], "escalate: {}", "escalate: {}\n    archive: {}", 1)
	files["generated.cue"] = base
	v := generatedWaits(t, files)
	raw, err := v.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	issues, err := problems(raw)
	if err != nil || !slices.Equal(issues, []string{"steps.retry.on.expired", "steps.review.on.expired"}) {
		t.Fatal(issues, err)
	}
	var shared span
	for i, path := range issues {
		n := v.LookupPath(cue.ParsePath(path)).Source()
		s := span{n.Pos().Filename(), n.Pos().Offset(), n.End().Offset()}
		if i > 0 && s != shared {
			t.Fatal(shared, s)
		}
		shared = s
	}
	if shared.file != "generated.cue" || base[shared.start:shared.end] != `"escalte"` {
		t.Fatal(shared)
	}
	local := func(literal string) string { return base[:shared.start] + literal + base[shared.end:] }
	split := func(routes string) string {
		return strings.Replace(local("string"), `"\(name)": #Shared`, `"\(name)": #Shared & {`+routes+"}", 1)
	}
	var defaultTree string
	for _, tc := range []struct{ name, source, review, retry, third string }{
		{"review-first", local(`"escalate"`), "escalate", "escalate", "escalate"},
		{"retry-first", local(`"archive"`), "archive", "archive", "archive"},
		{"default", split(`on: expired: *"escalate" | string, if name == "retry" {on: expired: "archive"}`), "escalate", "archive", "escalate"},
		{"explicit", split(`if name == "review" {on: expired: "escalate"}, if name == "retry" {on: expired: "archive"}`), "escalate", "archive", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, extra := range []bool{false, true} {
				src := tc.source
				if extra {
					src = strings.Replace(src, `"review", "retry"`, `"review", "retry", "recheck"`, 1)
				}
				files["generated.cue"] = src
				expanded := generatedWaits(t, files)
				b, err := expanded.MarshalJSON()
				if extra && tc.third == "" {
					if err == nil || !strings.Contains(err.Error(), "recheck.on.expired") {
						t.Fatal(err)
					}
					t.Log(err)
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if !extra && tc.name == "default" {
					defaultTree = string(b)
				}
				if !extra && tc.name == "explicit" && defaultTree != "" && defaultTree != string(b) {
					t.Fatal("different two-wait exports")
				}
				issues, err := problems(b)
				if err != nil || len(issues) != 0 {
					t.Fatal(issues, err)
				}
				for name, want := range map[string]string{"review": tc.review, "retry": tc.retry, "recheck": tc.third} {
					if name == "recheck" && !extra {
						continue
					}
					target := expanded.LookupPath(cue.ParsePath("steps." + name + ".on.expired"))
					got, err := target.String()
					if err != nil || got != want {
						t.Fatal(name, got, want, err)
					}
					if (target.Pos().Filename() == "policy.cue") != (tc.name == "default" && name != "retry") {
						t.Fatal(name, target.Pos())
					}
					t.Log(name, got, target.Pos())
				}
			}
		})
	}
}
