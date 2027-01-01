package authoring

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Replace the explicit short deadline with a null value. Dhall uses
// None Natural to supply an absent value where a Natural is expected.
func TestNullDeadline(t *testing.T) {
	for _, tc := range []struct{ lang, old, next, diagnostic string }{
		{"json", `Minutes": 5`, `Minutes": null`, ""},
		{"cue", "withinMinutes: 5", "withinMinutes: null", "waits.cue:18:37"},
		{"hcl", "within_minutes = 5", "within_minutes = null", ""},
		{"jsonnet", "retry: wait(5)", "retry: wait(null)", "waits.jsonnet:2:3-109"},
		{"pkl", "withinMinutes = 5", "withinMinutes = null", "18 | retry = new Wait { withinMinutes = null }"},
		{"dhall", "retry = wait 5", "retry = wait (None Natural)", "(input):16:17"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			if (tc.lang == "dhall" || tc.lang == "pkl") && os.Getenv("AUTHORING_CLI") != "1" {
				t.Skip("requires pinned tools")
			}
			src := read(t, "waits."+tc.lang)
			if strings.Count(src, tc.old) != 1 {
				t.Fatal(tc.old)
			}
			src = strings.Replace(src, tc.old, tc.next, 1)
			var raw []byte
			var err error
			if tc.lang == "hcl" {
				raw, _, err = blocks(src)
			} else {
				raw, _, err = export(tc.lang, src)
			}
			if tc.diagnostic != "" {
				if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
					t.Fatal(err, string(raw))
				}
				t.Log(err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			value := "null"
			want := []string{"steps.retry.withinMinutes"}
			if tc.lang == "hcl" {
				value = "30"
				want = nil
			}
			control := strings.Replace(read(t, "waits.json"), `Minutes": 5`, `Minutes": `+value, 1)
			issues, err := problems(raw)
			if err != nil || !slices.Equal(issues, want) || !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(control))) {
				t.Fatal(err, issues, string(raw))
			}
			t.Logf("retry=%s issues=%v", value, issues)
		})
	}
}
