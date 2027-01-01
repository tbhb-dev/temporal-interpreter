package authoring

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestRetryRoute(t *testing.T) {
	var edits map[string]map[string][2]string
	if err := json.Unmarshal([]byte(read(t, "edits.json")), &edits); err != nil {
		t.Fatal(err)
	}
	original := read(t, "waits.json")
	// Only the second answered edge may change. Compare the entire tree.
	i := strings.LastIndex(original, `"answered": "checkRevision"`)
	if i < 0 {
		t.Fatal("missing control edge")
	}
	target := original[:i] + strings.Replace(original[i:], `"checkRevision"`, `"escalate"`, 1)
	for _, lang := range []string{"json", "cue", "jsonnet", "hcl", "pkl", "dhall"} {
		t.Run(lang, func(t *testing.T) {
			if (lang == "pkl" || lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
				t.Skip("set AUTHORING_CLI=1 with pinned tools")
			}
			source := read(t, "waits."+lang)
			change := edits["retry-only"][lang]
			if strings.Count(source, change[0]) != 1 {
				t.Fatal(change)
			}
			edited := strings.Replace(source, change[0], change[1], 1)
			if lang == "hcl" {
				if _, _, err := blocks(edited); err == nil || !strings.Contains(err.Error(), "Unsupported block type") {
					t.Fatal(err)
				}
				return
			}
			check := func(src, expected string) {
				t.Helper()
				raw, _, err := export(lang, src)
				if err != nil {
					t.Fatal(err)
				}
				if issues, err := problems(raw); err != nil || len(issues) != 0 {
					t.Fatal(issues, err)
				}
				if !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(expected))) {
					t.Fatal(string(raw))
				}
			}
			add := func(src, format string) string {
				e := edits["route"][format]
				return strings.ReplaceAll(src, e[0], e[1])
			}
			check(edited, target)
			if lang != "cue" {
				check(add(edited, lang), add(target, "json"))
				return
			}
			override := strings.Replace(source, "withinMinutes: 5}", `withinMinutes: 5, on: answered: "escalate"}`, 1)
			if _, _, err := export(lang, override); err == nil || !strings.Contains(err.Error(), "conflicting values") {
				t.Fatal(err)
			}
			// The sibling copied two fields and will miss a third.
			e := edits["route"]["json"]
			check(add(edited, lang), strings.Replace(target, e[0], e[1], 1))
			// Keep inheritance but make the reviewed route a default.
			defaulted := strings.Replace(override, `answered: "checkRevision"`, `answered: *"checkRevision" | string`, 1)
			check(defaulted, target)
			check(add(defaulted, lang), add(target, "json"))
		})
	}
}
