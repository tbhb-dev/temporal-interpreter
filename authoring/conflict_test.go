package authoring

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// Duplicate the entire retry declaration. Both deadlines are valid alone.
func TestConflictingWaits(t *testing.T) {
	for lang, location := range map[string]string{
		"json":    "",
		"cue":     "waits.cue:19:37",
		"jsonnet": "waits.jsonnet:16:5-10 Duplicate field: retry",
		"hcl":     `waits.hcl:10,8-15: duplicate wait "retry"`,
		"pkl":     "19 | retry",
		"dhall":   "Duplicate field cannot be merged: retry.",
	} {
		t.Run(lang, func(t *testing.T) {
			if (lang == "pkl" || lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
				t.Skip("set AUTHORING_CLI=1 with pinned tools")
			}
			source := read(t, "waits."+lang)
			prefix, _, ok := strings.Cut(source, "retry")
			if !ok {
				t.Fatal("missing retry")
			}
			start := strings.LastIndex(prefix, "\n") + 1
			end := start + strings.Index(source[start:], "\n") + 1
			if lang == "json" {
				end = start + strings.Index(source[start:], `    "checkRevision":`)
			}
			five := source[start:end]
			if strings.Count(five, "5") != 1 {
				t.Fatal(five)
			}
			nine := strings.Replace(five, "5", "9", 1)
			for _, pair := range [][2]string{{five, nine}, {nine, five}, {five, five}} {
				edited := source[:start] + pair[0] + pair[1] + source[end:]
				var raw []byte
				var err error
				if lang == "hcl" {
					raw, _, err = blocks(edited)
				} else {
					raw, _, err = export(lang, edited)
				}
				if lang != "json" && !(lang == "cue" && pair[0] == pair[1]) {
					if err == nil || !strings.Contains(err.Error(), location) || (lang == "cue" && !strings.Contains(err.Error(), "waits.cue:18:37")) {
						t.Fatal(err, string(raw))
					}
					t.Log(err)
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				issues, err := problems(raw)
				want := []byte(read(t, "waits.json"))
				if pair[1] == nine {
					want = []byte(source[:start] + nine + source[end:])
				}
				if err != nil || len(issues) != 0 || !reflect.DeepEqual(exactTree(t, raw), exactTree(t, want)) {
					t.Fatal(err, issues)
				}
				t.Log("tree matches last declaration")
			}
		})
	}
}
