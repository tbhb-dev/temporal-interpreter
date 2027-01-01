package authoring

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Keep the destination valid. Only the event that should reach it changes.
func TestExpiryName(t *testing.T) {
	var edits map[string]map[string][2]string
	if err := json.Unmarshal([]byte(read(t, "edits.json")), &edits); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"typo", "missing", "rename-schema"} {
		t.Run(mode, func(t *testing.T) {
			var control any
			for _, lang := range []string{"json", "cue", "jsonnet", "hcl", "pkl", "dhall"} {
				if (lang == "pkl" || lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
					continue
				}
				source := read(t, "waits."+lang)
				line := edits["route"][lang][0]
				if !strings.Contains(source, line) {
					t.Fatal(lang, line)
				}
				switch mode {
				case "typo":
					source = strings.ReplaceAll(source, line, strings.Replace(line, "expired", "expierd", 1))
				case "missing":
					if lang == "json" {
						line = ",\n        " + line
					}
					source = strings.ReplaceAll(source, line, "")
				case "rename-schema":
					if lang != "json" && lang != "cue" {
						continue
					}
					source = strings.ReplaceAll(source, "expired", "expierd")
				}
				var raw []byte
				var err error
				if lang == "hcl" {
					raw, _, err = blocks(source)
				} else {
					raw, _, err = export(lang, source)
				}
				if lang == "cue" && mode != "rename-schema" {
					if err == nil || !strings.Contains(err.Error(), "waits.cue:6:18") ||
						(mode == "typo") != strings.Contains(err.Error(), "waits.cue:16:13") {
						t.Fatal(mode, err)
					}
					t.Logf("cue rejected %s: %v", mode, err)
					continue
				}
				if err != nil {
					t.Fatal(lang, err)
				}
				tree := exactTree(t, raw)
				if lang == "json" {
					control = tree
				}
				if !reflect.DeepEqual(tree, control) {
					t.Fatal(lang, string(raw))
				}
				issues, err := problems(raw)
				if err != nil || len(issues) != 0 {
					t.Fatal(lang, issues, err)
				}
				var flow struct {
					Steps map[string]struct{ On map[string]string }
				}
				if err := json.Unmarshal(raw, &flow); err != nil {
					t.Fatal(err)
				}
				for _, id := range []string{"review", "retry"} {
					routes := flow.Steps[id].On
					if routes["answered"] != "checkRevision" || routes["expired"] != "" || (routes["expierd"] == "escalate") != (mode != "missing") {
						t.Fatal(lang, id, routes)
					}
				}
				t.Logf("%s common issues=0 waits without expired=2", lang)
			}
		})
	}
}

// In the base Pkl file the default is also the declaration. Misspell
// only an assignment to an existing class to hold the schema fixed.
func TestExpiryOverride(t *testing.T) {
	if os.Getenv("AUTHORING_CLI") != "1" {
		t.Skip("requires pinned Pkl")
	}
	source := strings.Replace(read(t, "waits.pkl"), "review = new Wait {}", `review = new Wait { on { expired = "escalate" } }`, 1)
	raw, _, err := export("pkl", source)
	if err != nil || !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(read(t, "waits.json")))) {
		t.Fatal(err, string(raw))
	}
	_, _, err = export("pkl", strings.Replace(source, "expired =", "expierd =", 1))
	if err == nil || !strings.Contains(err.Error(), "expierd") {
		t.Fatal(err)
	}
	t.Log(err)
}
