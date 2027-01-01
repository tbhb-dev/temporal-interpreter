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
			for _, number := range []string{"5", "5.0", "5e0", "1440", "1441", "1073741829", "4611686018427387909", "9007199254740991", "9007199254740992", "9007199254740993"} {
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
				if lang == "jsonnet" && number == "4611686018427387909" {
					want = "4611686018427387904"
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

func TestMinuteLimit(t *testing.T) {
	for _, tc := range []struct{ lang, from, to, edit string }{
		{"cue", "int & >0", "int & >0 & <=1440", "withinMinutes: 5"},
		{"pkl", "this > 0", "this > 0 && this <= 1440", "withinMinutes = 5"},
		{"jsonnet", "minutes > 0", "minutes > 0 && minutes <= 1440", "retry: wait(5)"},
		{"hcl", "", "", "within_minutes = 5"},
	} {
		if tc.lang == "pkl" && os.Getenv("AUTHORING_CLI") != "1" {
			continue
		}
		src := read(t, "waits."+tc.lang)
		if tc.lang != "hcl" {
			src = strings.Replace(src, tc.from, tc.to, 1)
		}
		if tc.lang == "jsonnet" {
			src = strings.Replace(src, "expected positive minutes", "expected minutes 1..1440", 1)
		}
		for _, n := range []string{"1440", "1441"} {
			edited := strings.Replace(src, tc.edit, strings.Replace(tc.edit, "5", n, 1), 1)
			if tc.lang == "hcl" {
				_, positions, err := blocks(edited)
				r := positions["steps.retry.withinMinutes"]
				if err != nil || edited[r.Start.Byte:r.End.Byte] != n {
					t.Fatal(err, r)
				}
				t.Log(n, r)
				continue
			}
			_, _, err := export(tc.lang, edited)
			if (err == nil) != (n == "1440") {
				t.Fatal(tc.lang, n, err)
			}
			if err != nil {
				sites := map[string][]string{
					"cue":     {"waits.cue:3:38", "waits.cue:18:37"},
					"pkl":     {"8 | withinMinutes:", "18 | retry ="},
					"jsonnet": {"waits.jsonnet:2:3", `Field "retry"`},
				}
				for _, site := range sites[tc.lang] {
					if !strings.Contains(err.Error(), site) {
						t.Fatal(tc.lang, site, err)
					}
				}
				t.Log(tc.lang, err)
			}
		}
	}
}
