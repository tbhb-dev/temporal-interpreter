package authoring

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"cuelang.org/go/cue"
)

// _retry is a valid v2 node ID. Keep the rest of each wait unchanged.
func TestWaitLabel(t *testing.T) {
	control := strings.Replace(read(t, "waits.json"), `"retry"`, `"_retry"`, 1)
	want := exactTree(t, []byte(control))
	for _, lang := range []string{"json", "cue", "jsonnet", "hcl", "pkl", "dhall"} {
		if (lang == "pkl" || lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
			continue
		}
		t.Run(lang, func(t *testing.T) {
			src := strings.Replace(read(t, "waits."+lang), "retry", "_retry", 1)
			var raw []byte
			var err error
			if lang == "hcl" {
				raw, _, err = blocks(src)
			} else {
				raw, _, err = export(lang, src)
			}
			if err != nil {
				t.Fatal(err)
			}
			issues, err := problems(raw)
			if err != nil || len(issues) != 0 {
				t.Fatal(issues, err)
			}
			tree := exactTree(t, raw)
			t.Logf("matches control=%t common issues=%d", reflect.DeepEqual(tree, want), len(issues))
			if lang == "cue" {
				missing := exactTree(t, []byte(control)).(map[string]any)
				delete(missing["steps"].(map[string]any), "_retry")
				if !reflect.DeepEqual(tree, missing) {
					t.Fatal(string(raw))
				}
				quoted := strings.Replace(src, "_retry:", `"_retry":`, 1)
				var v cue.Value
				raw, v, err = export(lang, quoted)
				if err != nil {
					t.Fatal(err)
				}
				tree = exactTree(t, raw)
				route := v.LookupPath(cue.MakePath(cue.Str("steps"), cue.Str("_retry"), cue.Str("on"), cue.Str("expired")))
				if dest, err := route.String(); err != nil || dest != "escalate" {
					t.Fatal(dest, err)
				}
				if route.Pos().String() != "waits.cue:16:22" {
					t.Fatal(route.Pos())
				}
				dotted := v.LookupPath(cue.ParsePath("steps._retry.on.expired"))
				if !dotted.Exists() || dotted.Err() == nil || !strings.Contains(dotted.Err().Error(), "hidden label") {
					t.Fatal(dotted.Err())
				}
				t.Logf("quoted route origin=%s dotted exists=%t err=%v", route.Pos(), dotted.Exists(), dotted.Err())
			}
			if !reflect.DeepEqual(tree, want) {
				t.Fatal(lang, string(raw))
			}
		})
	}
}

// The comprehension uses a quoted interpolated key. Compare the whole
// export with the original generated tree after renaming the key in JSON.
func TestGeneratedLabel(t *testing.T) {
	files := map[string]string{"generated.cue": read(t, "testdata/generated.cue"), "policy.cue": read(t, "testdata/policy.cue")}
	raw, err := generatedWaits(t, files).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	files["generated.cue"] = strings.Replace(files["generated.cue"], `"retry"`, `"_retry"`, 1)
	v := generatedWaits(t, files)
	renamed, err := v.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(string(raw), `"retry"`, `"_retry"`, 1)
	if !reflect.DeepEqual(exactTree(t, renamed), exactTree(t, []byte(want))) {
		t.Fatal(string(renamed))
	}
	field := v.LookupPath(cue.MakePath(cue.Str("steps"), cue.Str("_retry")))
	if !field.Exists() || field.Err() != nil || field.Pos().String() != "generated.cue:10:9" {
		t.Fatal(field.Err())
	}
	t.Logf("generated field=%s", field.Pos())
}

func TestKeywordLabel(t *testing.T) {
	for _, lang := range []string{"json", "cue", "jsonnet", "hcl", "pkl", "dhall"} {
		if (lang == "pkl" || lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
			continue
		}
		for _, name := range []string{"in", "true", "false", "null"} {
			want := exactTree(t, []byte(strings.Replace(read(t, "waits.json"), "retry", name, 1)))
			labels := []string{name}
			switch lang {
			case "cue", "jsonnet":
				labels = append(labels, `"`+name+`"`)
			case "pkl", "dhall":
				labels = append(labels, "`"+name+"`")
			}
			for _, label := range labels {
				src := strings.Replace(read(t, "waits."+lang), "retry", label, 1)
				var raw []byte
				var err error
				if lang == "hcl" {
					raw, _, err = blocks(src)
				} else {
					raw, _, err = export(lang, src)
				}
				reject := label == name && (lang == "jsonnet" || lang == "pkl" || lang == "dhall" && name == "in")
				if (err != nil) != reject {
					t.Fatal(lang, label, err)
				}
				if err != nil {
					t.Log(lang, label, "rejected", strings.Split(err.Error(), "\n")[0])
					continue
				}
				if !reflect.DeepEqual(exactTree(t, raw), want) {
					t.Fatal(lang, label, string(raw))
				}
				t.Log(lang, label, "exact")
			}
		}
	}
}
