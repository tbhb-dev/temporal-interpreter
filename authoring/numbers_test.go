package authoring

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestDeadlineNumbers(t *testing.T) {
	var edits map[string]map[string][2]string
	if err := json.Unmarshal([]byte(read(t, "edits.json")), &edits); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"json", "cue", "jsonnet", "hcl", "pkl", "dhall"} {
		t.Run(lang, func(t *testing.T) {
			if (lang == "pkl" || lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
				t.Skip("set AUTHORING_CLI=1 with pinned tools")
			}
			source := read(t, "waits."+lang)
			literal := edits["shorter"][lang][0]
			if strings.Count(source, literal) != 1 || strings.Count(literal, "5") != 1 {
				t.Fatal(literal)
			}
			for _, number := range []string{"5", "5.0", "5e0", "9007199254740991", "9007199254740992", "9007199254740993"} {
				edited := strings.Replace(source, literal, strings.Replace(literal, "5", number, 1), 1)
				var raw []byte
				var err error
				if lang == "hcl" {
					raw, _, err = blocks(edited)
				} else {
					raw, _, err = export(lang, edited)
				}
				fraction := number == "5.0" || number == "5e0"
				if fraction && (lang == "cue" || lang == "pkl" || lang == "dhall") {
					if err == nil {
						t.Fatal("expected export error", number)
					}
					t.Logf("%s %s export rejected", lang, number)
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				want := number
				if fraction && lang != "json" {
					want = "5"
				}
				if lang == "jsonnet" && number == "9007199254740993" {
					want = "9007199254740992"
				}
				var a, b any
				control := strings.Replace(read(t, "waits.json"), `"withinMinutes": 5`, `"withinMinutes": `+number, 1)
				if json.Unmarshal(raw, &a) != nil || json.Unmarshal([]byte(control), &b) != nil {
					t.Fatal(control)
				}
				issues, decodeErr := problems(raw)
				exact := reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(control)))
				expected := strings.Replace(read(t, "waits.json"), `"withinMinutes": 5`, `"withinMinutes": `+want, 1)
				if !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(expected))) || !reflect.DeepEqual(a, b) || exact != (number == want) || len(issues) != 0 || (decodeErr != nil) != (fraction && lang == "json") {
					t.Fatal(number, string(raw), issues, decodeErr)
				}
				t.Logf("%s %s exported=%s floatEqual=true exact=%t checked=%t", lang, number, want, exact, decodeErr == nil)
			}
		})
	}
}
