package authoring

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/parser"
	jsonnet "github.com/google/go-jsonnet"
	ja "github.com/google/go-jsonnet/ast"
	"github.com/google/go-jsonnet/toolutils"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	hjson "github.com/hashicorp/hcl/v2/json"
)

func TestIncompleteWait(t *testing.T) {
	text := strings.Replace(read(t, "waits.cue"), "withinMinutes: 5", "withinMinutes: ", 1)
	f, err := parser.ParseFile("waits.cue", text, parser.AllErrors)
	if err == nil || f == nil {
		t.Fatal(err)
	}
	var labels []string
	ast.Walk(f, func(n ast.Node) bool {
		if field, ok := n.(*ast.Field); ok {
			name, _, _ := ast.LabelName(field.Label)
			labels = append(labels, name)
		}
		return true
	}, nil)
	if !slices.Contains(labels, "review") || !slices.Contains(labels, "retry") || slices.Contains(labels, "escalate") {
		t.Fatal(labels)
	}
	t.Log("CUE", labels, err)
	text = strings.Replace(read(t, "waits.hcl"), "within_minutes = 5", "within_minutes = ", 1)
	hf, diags := hclsyntax.ParseConfig([]byte(text), "waits.hcl", hcl.InitialPos)
	if !diags.HasErrors() || hf == nil {
		t.Fatal(diags)
	}
	body := hf.Body.(*hclsyntax.Body)
	if len(body.Blocks) != 2 || body.Blocks[1].Type != "waits" || diags[0].Subject.Start.Line != 9 {
		t.Fatal(diags)
	}
	t.Log("HCL", len(body.Blocks), diags[0].Subject, diags[0].Summary)
	text = strings.Replace(read(t, "waits.jsonnet"), "retry: wait(5)", "retry: ", 1)
	n, err := jsonnet.SnippetToAST("waits.jsonnet", text)
	if n != nil || err == nil {
		t.Fatal(n, err)
	}
	loc := err.(interface{ Loc() ja.LocationRange }).Loc()
	if loc.Begin.Line != 15 {
		t.Fatal(err)
	}
	t.Log("Jsonnet", loc.String())
	text = strings.Replace(read(t, "waits.json"), "Minutes\": 5", "Minutes\": ", 1)
	d := json.NewDecoder(strings.NewReader(text))
	count := 0
	for {
		if _, err := d.Token(); err != nil {
			if _, ok := err.(*json.SyntaxError); !ok || count != 30 {
				t.Fatal(count, err)
			}
			t.Log("JSON", count, d.InputOffset(), err)
			break
		}
		count++
	}
}

func TestRouteRanges(t *testing.T) {
	check := func(file, src string, s span, want [4]int) {
		t.Helper()
		files := map[string]string{file: src}
		r, ok := s.editor(files, files)
		if !ok || r != want || (src[s.start:s.end] != `"escalte"` && src[s.start:s.end] != "'escalte'") {
			t.Fatal(s, r, src[s.start:s.end])
		}
		if _, ok := s.editor(files, map[string]string{file: "\n" + src}); ok {
			t.Fatal("stale", file)
		}
		t.Log(file, r, src[s.start:s.end])
	}
	// The second occurrence in the control has its own syntax node.
	j := strings.ReplaceAll(read(t, "waits.json"), `"expired": "escalate"`, `"💡": "escalate", "expired": "escalte"`)
	expr, diags := hjson.ParseExpression([]byte(j), "waits.json")
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for _, key := range []string{"steps", "retry", "on", "expired"} {
		pairs, d := hcl.ExprMap(expr)
		if d.HasErrors() {
			t.Fatal(d)
		}
		expr = nil
		for _, p := range pairs {
			k, d := p.Key.Value(nil)
			if d.HasErrors() {
				t.Fatal(d)
			}
			if k.AsString() == key {
				expr = p.Value
			}
		}
		if expr == nil {
			t.Fatal(key)
		}
	}
	r := expr.Range()
	check("waits.json", j, span{r.Filename, r.Start.Byte, r.End.Byte}, [4]int{18, 37, 18, 46})
	h := strings.Replace(read(t, "waits.hcl"), `"escalate"`, `/* 💡 */ "escalte"`, 1)
	raw, positions, err := blocks(h)
	if err != nil {
		t.Fatal(err)
	}
	issues, err := problems(raw)
	if err != nil || !slices.Equal(issues, []string{"steps.retry.on.expired", "steps.review.on.expired"}) {
		t.Fatal(issues, err)
	}
	if _, ok := positions["steps.review.withinMinutes"]; ok {
		t.Fatal("default has no authored token")
	}
	r = positions["steps.retry.on.expired"]
	if r != positions["steps.review.on.expired"] {
		t.Fatal(positions)
	}
	check("waits.hcl", h, span{r.Filename, r.Start.Byte, r.End.Byte}, [4]int{5, 31, 5, 40})
	// Collect candidates from the template. No evaluated path is available.
	src := strings.Replace(read(t, "waits.jsonnet"), "'escalate'", "/* 💡 */ 'escalte'", 1)
	root, err := jsonnet.SnippetToAST("waits.jsonnet", src)
	if err != nil {
		t.Fatal(err)
	}
	var walk func(ja.Node)
	found := 0
	walk = func(n ja.Node) {
		if o, ok := n.(*ja.DesugaredObject); ok {
			for _, f := range o.Fields {
				if k, ok := f.Name.(*ja.LiteralString); ok && k.Value == "expired" {
					loc := f.Body.Loc()
					offset := func(p ja.Location) int {
						lines := strings.SplitAfter(src, "\n")
						return len(strings.Join(lines[:p.Line-1], "")) + p.Column - 1
					}
					check("waits.jsonnet", src, span{loc.FileName, offset(loc.Begin), offset(loc.End)}, [4]int{6, 22, 6, 31})
					found++
				}
			}
		}
		for _, c := range toolutils.Children(n) {
			walk(c)
		}
	}
	walk(root)
	if found != 1 {
		t.Fatal(found)
	}
}

// Different branches of one imported function produce identical output.
// The path and the value alone cannot select an edit.
func TestImportedTemplate(t *testing.T) {
	const lib = `function(side, minutes=30) {
  assert minutes > 0 : "positive",
  receive: "review.answer",
  withinMinutes: minutes,
  on: if side then {expired: "escalte"}
              else {expired: "escalte"},
}`
	const main = `local wait = import "policy.libsonnet";
{ steps: { [name]: wait(std.extVar("side") == "left") for name in ["review", "retry"] } }`
	vm := jsonnet.MakeVM()
	vm.Importer(&jsonnet.MemoryImporter{Data: map[string]jsonnet.Contents{"policy.libsonnet": jsonnet.MakeContents(lib)}})
	var previous string
	for _, side := range []string{"left", "right"} {
		vm.ExtVar("side", side)
		raw, err := vm.EvaluateAnonymousSnippet("generated.jsonnet", main)
		if err != nil {
			t.Fatal(err)
		}
		issues, err := problems([]byte(raw))
		if err != nil || !slices.Equal(issues, []string{"steps.retry.on.expired", "steps.review.on.expired"}) || (previous != "" && previous != raw) {
			t.Fatal(raw, issues, err)
		}
		previous = raw
	}
	_, err := vm.EvaluateAnonymousSnippet("zero.jsonnet", `(import "policy.libsonnet")(true,0)`)
	if err == nil || !strings.Contains(err.Error(), "policy.libsonnet:2:") {
		t.Fatal(err)
	}
	t.Log(err)
}

// Can an editor still navigate from the shared route to the later target
// while the user is replacing the shorter deadline?
func TestDeadlineRecovery(t *testing.T) {
	for _, lang := range []string{"cue", "hcl"} {
		for _, layout := range []string{"inline", "lines"} {
			for _, edit := range []string{"", "5 +", "(", "0", "5"} {
				t.Run(lang+"/"+layout+"/"+edit, func(t *testing.T) {
					var names []string
					var syntax, expanded bool
					var issues []string
					var raw []byte
					var err error
					src := read(t, "waits."+lang)
					field := "withinMinutes: "
					if lang == "hcl" {
						field = " within_minutes = "
					}
					replacement := field + edit
					if layout == "lines" {
						replacement = "\n    " + replacement + "\n  "
					}
					src = strings.Replace(src, field+"5", replacement, 1)
					if lang == "cue" {
						f, e := parser.ParseFile("waits.cue", src, parser.AllErrors)
						syntax = e == nil
						if f == nil {
							t.Fatal(e)
						}
						ast.Walk(f, func(n ast.Node) bool {
							if field, ok := n.(*ast.Field); ok {
								name, _, _ := ast.LabelName(field.Label)
								if name == "retry" || name == "checkRevision" || name == "escalate" {
									names = append(names, name)
								}
							}
							return true
						}, nil)
						raw, _, err = export(lang, src)
					} else {
						f, d := hclsyntax.ParseConfig([]byte(src), "waits.hcl", hcl.InitialPos)
						syntax = !d.HasErrors()
						if f == nil {
							t.Fatal(d)
						}
						for _, b := range f.Body.(*hclsyntax.Body).Blocks {
							if b.Type == "step" {
								for i, name := range b.Labels {
									r := b.LabelRanges[i]
									if got := src[r.Start.Byte:r.End.Byte]; got != `"`+name+`"` {
										t.Fatal(name, r, got)
									}
									names = append(names, name)
								}
							}
							if b.Type == "waits" {
								for _, w := range b.Body.Blocks {
									if w.Type == "wait" && slices.Contains(w.Labels, "retry") {
										names = append(names, "retry")
									}
								}
							}
						}
						raw, _, err = blocks(src)
					}
					expanded = err == nil
					if expanded {
						issues, err = problems(raw)
						if err != nil {
							t.Fatal(err)
						}
					}
					complete := edit == "0" || edit == "5"
					want := []string{"retry"}
					if complete || (lang == "hcl" && layout == "lines" && edit != "(") {
						want = append(want, "checkRevision", "escalate")
					}
					var wantIssues []string
					if lang == "hcl" && edit == "0" {
						wantIssues = []string{"steps.retry.withinMinutes"}
					}
					if !slices.Equal(names, want) || syntax != complete || expanded != (edit == "5" || len(wantIssues) > 0) || !slices.Equal(issues, wantIssues) {
						t.Errorf("want names=%v syntax=%t issues=%v", want, complete, wantIssues)
					}
					t.Logf("%s %s %q names=%v syntax=%t expanded=%t issues=%v", lang, layout, edit, names, syntax, expanded, issues)
				})
			}
		}
	}
}
