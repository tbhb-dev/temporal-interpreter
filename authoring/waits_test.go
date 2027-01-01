package authoring

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	cueerrors "cuelang.org/go/cue/errors"
	jsonnet "github.com/google/go-jsonnet"
	"github.com/hashicorp/hcl/v2"
)

func export(lang, source string) ([]byte, cue.Value, error) {
	var value cue.Value
	switch lang {
	case "pkl", "dhall":
		cmd := exec.Command("dhall-to-json")
		if lang == "pkl" {
			cmd = exec.Command("pkl", "eval", "--no-project", "-f", "json", "-")
		}
		cmd.Stdin = strings.NewReader(source)
		raw, err := cmd.Output()
		if exit, ok := err.(*exec.ExitError); ok {
			return nil, value, fmt.Errorf("%s: %s", exit, exit.Stderr)
		}
		return raw, value, err
	case "cue":
		value = cuecontext.New().CompileString(source, cue.Filename("waits.cue"))
		if err := value.Validate(cue.Concrete(true)); err != nil {
			return nil, value, fmt.Errorf("%s", cueerrors.Details(err, nil))
		}
		raw, err := value.MarshalJSON()
		return raw, value, err
	case "jsonnet":
		vm := jsonnet.MakeVM()
		vm.Importer(&jsonnet.MemoryImporter{})
		out, err := vm.EvaluateAnonymousSnippet("waits.jsonnet", source)
		return []byte(out), value, err
	default:
		return []byte(source), value, nil
	}
}

// Fixture semantics only. Both entry waits listen for the same question.
// Reading an answer requires an answered edge for that question on every
// incoming path. Declaring the property itself does not read an answer.
func problems(raw []byte) ([]string, error) {
	var f struct {
		Properties map[string]struct{ AnswerOf string }
		Steps      map[string]struct {
			Receive, Read string
			WithinMinutes int
			On            map[string]string
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	var issues []string
	for name, prop := range f.Properties {
		if f.Steps[prop.AnswerOf].Receive != prop.AnswerOf+".answer" {
			issues = append(issues, "properties."+name+".answerOf")
		}
	}
	for name, w := range f.Steps {
		if w.Receive == "" {
			continue
		}
		if w.WithinMinutes <= 0 {
			issues = append(issues, "steps."+name+".withinMinutes")
		}
		for event, to := range w.On {
			dest, exists := f.Steps[to]
			if !exists {
				issues = append(issues, "steps."+name+".on."+event)
				continue
			}
			if dest.Read == "" {
				continue
			}
			prop, ok := f.Properties[dest.Read]
			if !ok || event != "answered" || prop.AnswerOf+".answer" != w.Receive {
				issues = append(issues, "steps."+to+".read")
			}
		}
	}
	slices.Sort(issues)
	return slices.Compact(issues), nil
}

func read(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Preserve JSON number tokens while ignoring whitespace and object order.
func exactTree(t *testing.T, raw []byte) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var tree any
	if err := d.Decode(&tree); err != nil || !json.Valid(raw) {
		t.Fatal("invalid JSON tree", err)
	}
	return tree
}

func TestWaits(t *testing.T) {
	var edits map[string]map[string][2]string
	if err := json.Unmarshal([]byte(read(t, "edits.json")), &edits); err != nil {
		t.Fatal(err)
	}
	langs := []string{"json", "cue", "jsonnet", "hcl"}
	if os.Getenv("AUTHORING_CLI") == "1" {
		langs = append(langs, "pkl", "dhall")
	}
	for _, tc := range []struct{ name, want string }{
		{"base", ""}, {"shorter", ""}, {"route", ""}, {"zero", "steps.retry.withinMinutes"},
		{"typo", "steps.retry.on.answered steps.review.on.answered"},
		{"expired", "steps.escalate.read"},
		{"unknown", "properties.reply.answerOf steps.checkRevision.read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var control any
			for _, lang := range langs {
				source := read(t, "waits."+lang)
				if tc.name != "base" {
					edit := edits[tc.name][lang]
					if edit[0] == "" || !strings.Contains(source, edit[0]) {
						t.Fatal(lang, "missing edit")
					}
					source = strings.ReplaceAll(source, edit[0], edit[1])
				}
				var raw []byte
				var err error
				var v cue.Value
				var positions map[string]hcl.Range
				if lang == "hcl" {
					raw, positions, err = blocks(source)
				} else {
					raw, v, err = export(lang, source)
				}
				if tc.name == "zero" && (lang == "cue" || lang == "jsonnet" || lang == "pkl") {
					if err == nil || lang == "pkl" && !strings.Contains(err.Error(), "this > 0") {
						t.Fatal(lang, "expected duration rejection", err)
					}
					t.Logf("%s rejected at export: %v", lang, err)
					continue
				}
				if err != nil {
					t.Fatal(lang, err)
				}
				tree := exactTree(t, raw)
				if lang == "json" {
					control = tree
				} else if !reflect.DeepEqual(control, tree) {
					t.Fatalf("%s differs: %s vs %v", lang, raw, control)
				}
				issues, err := problems(raw)
				if err != nil || strings.Join(issues, " ") != tc.want {
					t.Fatal(lang, issues, err)
				}
				if lang == "hcl" {
					for _, path := range issues {
						pos := positions[path]
						if pos.Start.Line == 0 || tc.name == "typo" && pos.Start.Line != 5 {
							t.Fatal("missing HCL position", path, pos)
						}
						t.Logf("%s -> %s", path, pos.String())
					}
				}
				if lang == "cue" {
					for _, path := range append(issues, "steps.retry.withinMinutes") {
						pos := v.LookupPath(cue.ParsePath(path)).Pos()
						if tc.name == "typo" && strings.HasSuffix(path, "answered") && pos.Line() != 15 {
							t.Fatal("lost shared source", pos)
						}
						t.Logf("%s -> %v", path, pos)
					}
				}
			}
		})
	}
}

// Conjunction with a default permits a different concrete value. Conjunction
// with an explicitly set value constrains both instances.
func TestIndependentDeadline(t *testing.T) {
	src := read(t, "waits.cue")
	first := strings.Replace(src, "review: #Wait & {", "review: #Wait & {\n        withinMinutes: 20", 1)
	_, _, err := export("cue", first)
	if err == nil || !strings.Contains(err.Error(), "conflicting values") {
		t.Fatal("unexpected explicit deadline result", err)
	}
	t.Log(err)
	shared := strings.Replace(src, "review: #Wait & {", "#Shared: #Wait & {", 1)
	shared = strings.Replace(shared, "retry: review &", "review: #Shared & {withinMinutes: 20}\n    retry: #Shared &", 1)
	control := strings.Replace(read(t, "waits.json"), "Minutes\": 30", "Minutes\": 20", 1)
	cases := map[string]string{"cue": shared, "jsonnet": strings.Replace(read(t, "waits.jsonnet"), "review: wait()", "review: wait(20)", 1)}
	if os.Getenv("AUTHORING_CLI") == "1" {
		cases["pkl"] = strings.Replace(read(t, "waits.pkl"), "review = new Wait {}", "review = new Wait { withinMinutes = 20 }", 1)
		cases["dhall"] = strings.Replace(read(t, "waits.dhall"), "review = wait defaultMinutes", "review = wait 20", 1)
	}
	for lang, source := range cases {
		raw, _, err := export(lang, source)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(control))) {
			t.Fatal(lang, string(raw))
		}
	}
}

func TestSourceMistakes(t *testing.T) {
	for _, tc := range []struct{ lang, from, to, stage string }{
		{"json", "withinMinutes", "withinMinuts", "decode"},
		{"pkl", "withinMinutes = 5", "withinMinuts = 5", "export"},
		{"dhall", "withinMinutes", "withinMinuts", "decode"},
		{"pkl", "retry = new Wait", "retry {}\n  retry = new Wait", "export"},
		{"dhall", ", retry = wait 5", ", retry = {=}\n      , retry = wait 5", "silent"},
		{"cue", "withinMinutes: 5", "withinMinuts: 5", "export"},
		{"jsonnet", "withinMinutes", "withinMinuts", "decode"},
		{"hcl", "within_minutes", "within_minuts", "export"},
		{"json", `"retry": {`, `"retry": {}, "retry": {`, "silent"},
		{"cue", "retry: review", "retry: {}\n    retry: review", "silent"},
		{"jsonnet", "retry: wait(5)", "retry: {}, retry: wait(5)", "export"},
		{"hcl", `wait "retry"`, "wait \"retry\" {}\n  wait \"retry\"", "export"},
	} {
		if (tc.lang == "pkl" || tc.lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
			continue
		}
		t.Run(tc.lang+"/"+tc.from, func(t *testing.T) {
			src := read(t, "waits."+tc.lang)
			edit := strings.Replace(src, tc.from, tc.to, 1)
			if src == edit {
				t.Fatal("missing edit")
			}
			var raw []byte
			var err error
			if tc.lang == "hcl" {
				raw, _, err = blocks(edit)
			} else {
				raw, _, err = export(tc.lang, edit)
			}
			stage := "export"
			if err == nil {
				stage = "decode"
				issues, decodeErr := problems(raw)
				err = decodeErr
				if err == nil && len(issues) == 0 {
					stage = "silent"
					if !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(read(t, "waits.json")))) {
						t.Fatal("unexpected tree")
					}
				}
			}
			if stage != tc.stage {
				t.Fatal(stage, err)
			}
			t.Log(stage, err)
		})
	}
}
