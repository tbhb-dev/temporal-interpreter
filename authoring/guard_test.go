package authoring

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/cuecontext"
	jsonnet "github.com/google/go-jsonnet"
	ja "github.com/google/go-jsonnet/ast"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsimple"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	hjson "github.com/hashicorp/hcl/v2/json"
)

const guard = "review.score >= 3"

// Fixture subset only: ordinary double quotes, ASCII and BMP unicode escapes.
// Require the entire literal to round trip before using decoded byte offsets.
func inside(src string, literal span, start, end int) (span, bool) {
	raw := src[literal.start:literal.end]
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return span{}, false
	}
	var decoded strings.Builder
	boundaries := map[int]int{}
	for i := 1; i < len(raw)-1; {
		boundaries[decoded.Len()] = literal.start + i
		r, _, tail, err := strconv.UnquoteChar(raw[i:len(raw)-1], '"')
		if err != nil {
			return span{}, false
		}
		decoded.WriteRune(r)
		i = len(raw) - 1 - len(tail)
	}
	boundaries[decoded.Len()] = literal.end - 1
	a, ok1 := boundaries[start]
	b, ok2 := boundaries[end]
	return span{literal.file, a, b}, ok1 && ok2 && decoded.String() == guard
}

func TestGuardSource(t *testing.T) {
	for _, tc := range []struct{ lang, program string }{
		{"json", `{"review":@,"retry":@}`},
		{"cue", `#G: string & @
review: #G
retry: #G`},
		{"jsonnet", `local g = @; {review:g,retry:g}`},
		{"hcl", `guard = @`},
		{"pkl", `local g: String = @
review = g
retry = g`},
		{"dhall", `let g : Text = @ in { review = g, retry = g }`},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			if (tc.lang == "pkl" || tc.lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
				t.Skip("external exporter")
			}
			file := "guards." + tc.lang
			for _, literal := range []string{`"review.score >= 3"`, `"re\u0076iew.\u0073core >= 3"`, "3"} {
				if tc.lang == "pkl" {
					literal = strings.NewReplacer("u0076", "u{76}", "u0073", "u{73}").Replace(literal)
				}
				src := strings.ReplaceAll(tc.program, "@", literal)
				var site span
				var value cue.Value
				var raw []byte
				var err error
				if tc.lang == "hcl" {
					var block struct {
						Guard string    `hcl:"guard"`
						Range hcl.Range `hcl:"guard,attr_value_range"`
					}
					err = hclsimple.Decode(file, []byte(src), nil, &block)
					site = span{file, block.Range.Start.Byte, block.Range.End.Byte}
					raw, _ = json.Marshal(map[string]string{"review": block.Guard, "retry": block.Guard})
				} else if tc.lang == "cue" {
					value = cuecontext.New().CompileString(src, cue.Filename(file))
					raw, err = value.MarshalJSON()
				} else {
					raw, _, err = export(tc.lang, src)
				}
				if literal == "3" {
					t.Logf("numeric input: rejected=%t output=%s", err != nil, strings.TrimSpace(string(raw)))
					if tc.lang == "hcl" {
						e, d := hclsyntax.ParseExpression([]byte(src[site.start:site.end]), file, hcl.InitialPos)
						if d.HasErrors() {
							t.Fatal(d)
						}
						v, d := e.Value(nil)
						if d.HasErrors() || v.Type().FriendlyName() != "number" || string(raw) != `{"retry":"3","review":"3"}` {
							t.Fatal(v, d, string(raw))
						}
					}
					if (err != nil) != (tc.lang == "cue" || tc.lang == "pkl" || tc.lang == "dhall") {
						t.Fatal(err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				var pair map[string]string
				if json.Unmarshal(raw, &pair) != nil || len(pair) != 2 || pair["review"] != guard || pair["retry"] != guard {
					t.Fatal(string(raw))
				}
				switch tc.lang {
				case "json":
					e, d := hjson.ParseExpression([]byte(src), file)
					if d.HasErrors() {
						t.Fatal(d)
					}
					pairs, d := hcl.ExprMap(e)
					if d.HasErrors() {
						t.Fatal(d)
					}
					r := pairs[1].Value.Range()
					site = span{file, r.Start.Byte, r.End.Byte}
				case "cue":
					x := value.LookupPath(cue.ParsePath("retry"))
					root, path := x.ReferencePath()
					n := root.LookupPath(path).Source().(*ast.Field).Value.(*ast.BinaryExpr).Y
					site = span{n.Pos().Filename(), n.Pos().Offset(), n.End().Offset()}
				case "jsonnet":
					n, err := jsonnet.SnippetToAST(file, src)
					if err != nil {
						t.Fatal(err)
					}
					r := n.(*ja.Local).Binds[0].Body.Loc()
					site = span{file, r.Begin.Column - 1, r.End.Column - 1}
				case "pkl", "dhall":
					t.Log("no token range from exporter")
					continue
				}
				s, ok := inside(src, site, 7, 12)
				if !ok {
					t.Fatal(site, src[site.start:site.end])
				}
				want := "score"
				if strings.Contains(literal, "\\u") {
					want = `\u0073core`
				}
				if src[s.start:s.end] != want {
					t.Fatal(s, src[s.start:s.end])
				}
				files := map[string]string{file: src}
				r, valid := s.editor(files, files)
				if !valid {
					t.Fatal(s)
				}
				if _, ok := s.editor(files, map[string]string{file: " " + src}); ok {
					t.Fatal("stale", s)
				}
				if want != "score" && src[site.start+8:site.start+13] == "score" {
					t.Fatal("expected naive offset to fail")
				}
				t.Log(r, want)
			}
		})
	}
}

func TestSplitGuard(t *testing.T) {
	for lang, src := range map[string]string{
		"cue":     `retry: "review.sc" + "ore >= 3"`,
		"jsonnet": `{retry:"review.sc" + "ore >= 3"}`,
		"pkl":     `retry = "review.sc" + "ore >= 3"`,
		"dhall":   `{ retry = "review.sc" ++ "ore >= 3" }`,
	} {
		if (lang == "pkl" || lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
			continue
		}
		b, _, err := export(lang, src)
		var result map[string]string
		if err != nil || json.Unmarshal(b, &result) != nil || result["retry"] != guard || strings.Contains(src, "score") {
			t.Fatal(lang, string(b), err)
		}
	}
}
