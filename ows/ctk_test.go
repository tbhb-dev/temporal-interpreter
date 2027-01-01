// Package ows is an isolated executable probe of the pinned CTK.
package ows

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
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

func scenario(t *testing.T, p *messages.Pickle, compat bool, run func(request) result) (string, string) {
	in := request{Compat: compat}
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

func TestCTK(t *testing.T) {
	run := func(in request) result { return runLocal(t, in) }
	if os.Getenv("OWS_LIVE") == "1" {
		run = liveRunner(t)
	}
	schema := releaseSchema(t)
	invalid := 0
	files, err := filepath.Glob("testdata/features/*.feature")
	if err != nil || len(files) != 12 {
		t.Fatal(files, err)
	}
	var report strings.Builder
	fmt.Fprintln(&report, "| Feature | Expanded case | Strict | Explicit compatibility |")
	fmt.Fprintln(&report, "|---|---|---|---|")
	ids := &messages.Incrementing{}
	counts := [2]map[string]int{{}, {}}
	total := 0
	digest := sha256.New()
	var sources [][]byte
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		digest.Write(raw)
		sources = append(sources, raw)
	}
	if fmt.Sprintf("%x", digest.Sum(nil)) != "7db8a469c1109057c92c7138c963414408632407255d428648dc71d1e5ca7e33" {
		t.Fatal("release drift")
	}
	for i, file := range files {
		raw := sources[i]
		doc, err := gherkin.ParseGherkinDocument(bytes.NewReader(raw), ids.NewId)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range gherkin.Pickles(*doc, file, ids.NewId) {
			total++
			if schema != nil {
				if err := schema.Validate(decode(t, p.Steps[0].Argument.DocString.Content)); err != nil {
					invalid++
					t.Logf("schema: %s: %v", p.Name, err)
				}
			}
			fmt.Fprintf(&report, "| %s | %s |", filepath.Base(file), p.Name)
			for i := range counts {
				state, why := scenario(t, p, i == 1, run)
				counts[i][state]++
				fmt.Fprintf(&report, " %s (%s) |", state, why)
			}
			fmt.Fprintln(&report)
		}
	}
	if schema != nil {
		t.Logf("schema rejected %d/%d", invalid, total)
	}
	if total != 27 || invalid != 0 {
		t.Fatal("release count or schema drift", total, invalid)
	}
	for i, name := range []string{"Strict", "Compatibility"} {
		c := counts[i]
		line := fmt.Sprintf("%s — %d pass, %d fail, %d pending, %d unsupported", name, c["pass"], c["fail"], c["pending"], c["unsupported"])
		t.Log(line)
		fmt.Fprintln(&report, "\n"+line)
	}
	if os.Getenv("WRITE_MATRIX") == "1" {
		if err := os.WriteFile("matrix.md", []byte(report.String()), 0644); err != nil {
			t.Fatal(err)
		}
	}
	existing, err := os.ReadFile("matrix.md")
	if err != nil || string(existing) != report.String() {
		t.Fatalf("matrix differs: %v\n%s", err, report.String())
	}
}
