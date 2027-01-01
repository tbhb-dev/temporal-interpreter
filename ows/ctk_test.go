// Package ows is an isolated executable probe of the pinned CTK.
package ows

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/cucumber/gherkin/go/v26"
	messages "github.com/cucumber/messages/go/v21"
	"go.temporal.io/sdk/testsuite"
	"go.yaml.in/yaml/v3"
)

type object = map[string]any

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
func encoded(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func field(v any, path string) (any, bool) {
	for _, name := range strings.Split(path, ".") {
		m, ok := v.(object)
		if !ok {
			return nil, false
		}
		v, ok = m[name]
		if !ok {
			return nil, false
		}
	}
	return v, true
}
func subset(actual, expected object) bool {
	for k, w := range expected {
		if v, ok := actual[k]; !ok || encoded(v) != encoded(w) {
			return false
		}
	}
	return true
}

func runLocal(t *testing.T, in request) result {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivity(service)
	env.ExecuteWorkflow(interpret, in)
	var r result
	if err := env.GetWorkflowResult(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

var prop = regexp.MustCompile(`'([^']+)'`)
var order = regexp.MustCompile(`^(\w+) should run (first|last|after)(?: (\w+))?$`)

func check(step string, want any, r result) bool {
	if strings.HasPrefix(step, "the workflow should fault") {
		return r.Fault != nil && (want == nil || subset(r.Fault, want.(object)))
	}
	if r.Fault != nil {
		return false
	}
	switch step {
	case "the workflow should complete":
		return true
	case "the workflow should complete with output:":
		return encoded(r.Output) == encoded(want)
	}
	if m := order.FindStringSubmatch(step); m != nil {
		i := slices.Index(r.Order, m[1])
		j := slices.Index(r.Order, m[3])
		return i >= 0 && (m[2] == "first" && i == 0 || m[2] == "last" && i == len(r.Order)-1 || m[2] == "after" && j >= 0 && i > j)
	}
	if strings.HasPrefix(step, "the workflow output should have ") {
		props := prop.FindAllStringSubmatch(step, -1)
		for _, p := range props {
			v, ok := field(r.Output, p[1])
			if !ok {
				return false
			}
			switch {
			case strings.HasSuffix(step, "property with value:"):
				return encoded(v) == encoded(want)
			case strings.HasSuffix(step, "property containing 1 items"):
				a, ok := v.([]any)
				return ok && len(a) == 1
			case !strings.Contains(step, "have properties "):
				return false
			}
		}
		return len(props) > 0
	}
	return false
}

func scenario(t *testing.T, p *messages.Pickle, explicit bool, run func(request) result) (string, string) {
	var in request
	var r result
	executed := false
	checks := 0
	for _, step := range p.Steps {
		var arg any
		if step.Argument != nil {
			arg = decode(t, step.Argument.DocString.Content)
		}
		switch step.Text {
		case "a workflow with definition:":
			in.Def = arg.(object)
			if explicit {
				in.Def["evaluate"] = object{"mode": "strict"}
			}
		case "given the workflow input is:":
			in.Input = arg
		case "the workflow is executed":
			r = run(in)
			executed = true
			if r.Unsupported != "" {
				return "unsupported", r.Unsupported
			}
		default:
			if !executed {
				return "pending", "unbound step: " + step.Text
			}
			checks++
			if !check(step.Text, arg, r) {
				reason := step.Text
				if r.Fault != nil {
					reason += " — " + fmt.Sprint(r.Fault["title"])
				}
				return "fail", reason
			}
		}
	}
	if checks == 0 {
		return "pending", "no assertions"
	}
	return "pass", fmt.Sprintf("checks=%d", checks)
}

// The second corpus exists only in a temporary directory. Both corpora
// are pinned before execution. Never apply the patch in the source tree.
func correctedCopy(t *testing.T) string {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "apply", "--no-index", "strict.patch")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return filepath.Join(dir, "features")
}

func corpus(t *testing.T, dir, want string) []*messages.Pickle {
	files, err := filepath.Glob(filepath.Join(dir, "*.feature"))
	if err != nil || len(files) != 12 {
		t.Fatal(files, err)
	}
	digest := sha256.New()
	ids := &messages.Incrementing{}
	var cases []*messages.Pickle
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		digest.Write(raw)
		doc, err := gherkin.ParseGherkinDocument(bytes.NewReader(raw), ids.NewId)
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, gherkin.Pickles(*doc, filepath.Base(file), ids.NewId)...)
	}
	if len(cases) != 27 || fmt.Sprintf("%x", digest.Sum(nil)) != want {
		t.Fatal("fixture drift", dir)
	}
	return cases
}

func strictRunner(t *testing.T) func(request) result {
	run := func(in request) result { return runLocal(t, in) }
	if os.Getenv("OWS_LIVE") == "1" {
		run = liveRunner(t)
	}
	schema := releaseSchema(t)
	return func(in request) result {
		if schema != nil {
			if err := schema.Validate(in.Def); err != nil {
				t.Fatal(err)
			}
		}
		return run(in)
	}
}

func TestCTK(t *testing.T) {
	upstream := corpus(t, "testdata/features", "7db8a469c1109057c92c7138c963414408632407255d428648dc71d1e5ca7e33")
	corrected := corpus(t, correctedCopy(t), "85aed193a7cfa4e0bb5cbe8b516502617fd1eef500648b49a231019918828afe")
	for i, p := range upstream {
		q := corrected[i]
		if p.Name != q.Name || p.Uri != q.Uri || encoded(p.Steps[1:]) != encoded(q.Steps[1:]) || p.Steps[0].Text != q.Steps[0].Text {
			t.Fatal("non-definition change", p.Name)
		}
	}
	for _, mode := range []string{"default", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			run := strictRunner(t)
			var report strings.Builder
			fmt.Fprintln(&report, "| Feature | Expanded case | Upstream strict | Corrected strict |")
			fmt.Fprintln(&report, "|---|---|---|---|")
			counts := [2]map[string]int{{}, {}}
			for i, p := range upstream {
				fmt.Fprintf(&report, "| %s | %s |", p.Uri, p.Name)
				for j, c := range []*messages.Pickle{p, corrected[i]} {
					state, why := scenario(t, c, mode == "explicit", func(in request) result {
						r := run(in)
						if r.Fault["title"] == "bare expression in strict mode" && !subset(r.Fault, object{"type": errorsURL + "configuration", "status": 400}) {
							t.Fatal(p.Name, r)
						}
						// The generic "should fault" assertion can accept an unrelated error.
						if p.Name == "Try Raise Uncaught Error" && !subset(r.Fault, object{"type": errorsURL + "communication", "status": 404, "instance": "/do/0/tryGetPet/try/0/getPet"}) {
							t.Fatal("wrong uncaught fault", r)
						}
						// Completion alone cannot prove that the corrected filter ran.
						if j == 1 && p.Name == "Call OpenAPI With Content Output" && encoded(r.Output) != "1" {
							t.Fatal("wrong projection", r)
						}
						if j == 1 && p.Uri == "expression.feature" && strings.HasPrefix(p.Name, "Expression raising") && !strings.Contains(fmt.Sprint(r.Fault["title"]), "boom") {
							t.Fatal("missing late error", r)
						}
						return r
					})
					counts[j][state]++
					fmt.Fprintf(&report, " %s (%s) |", state, why)
				}
				fmt.Fprintln(&report)
			}
			for j, label := range []string{"Upstream strict", "Corrected strict"} {
				c := counts[j]
				line := fmt.Sprintf("%s — %d pass, %d fail, %d pending, %d unsupported", label, c["pass"], c["fail"], c["pending"], c["unsupported"])
				t.Log(line)
				fmt.Fprintln(&report, "\n"+line)
			}
			existing, err := os.ReadFile("matrix.md")
			if err != nil || string(existing) != report.String() || counts[1]["pass"] != 27 {
				t.Fatalf("strict matrix differs: %v\n%s", err, report.String())
			}
		})
	}
}
