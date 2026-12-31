package locations

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/apple/pkl-go/pkl"
	dhall "github.com/philandstuff/dhall-golang/v6"
	"github.com/philandstuff/dhall-golang/v6/parser"
)

func fixture(t *testing.T, ext string) string {
	b, err := os.ReadFile("../waits." + ext)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func compare(t *testing.T, raw string, typo bool) {
	t.Helper()
	control := fixture(t, "json")
	if typo {
		control = strings.ReplaceAll(control, `"expired": "escalate"`, `"expired": "escalte"`)
	}
	var got, want any
	if json.Unmarshal([]byte(raw), &got) != nil || json.Unmarshal([]byte(control), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(raw)
	}
}

func TestDhallBinding(t *testing.T) {
	src := fixture(t, "dhall")
	for _, typo := range []bool{false, true} {
		text := src
		if typo {
			text = strings.Replace(src, `expired = "escalate"`, `expired = {- 💡 -} "escalte"`, 1)
		}
		tree, err := parser.Parse("waits.dhall", []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("term %T", tree)
		var value any
		if err := dhall.Unmarshal([]byte(text), &value); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		compare(t, string(b), typo)
	}
	bad := strings.Replace(src, "retry = wait 5", "retry = {- 💡 -}", 1)
	tree, err := parser.Parse("waits.dhall", []byte(bad))
	if tree != nil || err == nil || !strings.Contains(err.Error(), "waits.dhall:17:7") {
		t.Fatal(tree, err)
	}
	t.Logf("parse %T %s", err, strings.Split(err.Error(), "no match")[0])
}

func TestPklBinding(t *testing.T) {
	if os.Getenv("AUTHORING_CLI") != "1" {
		t.Skip("requires Pkl executable")
	}
	src := fixture(t, "pkl")
	for _, edit := range []string{"base", "typo", "broken", "zero"} {
		t.Run(edit, func(t *testing.T) {
			e, err := pkl.NewEvaluator(t.Context(), func(o *pkl.EvaluatorOptions) {
				o.OutputFormat = "json"
				o.AllowedModules = []string{"pkl:"}
				o.AllowedResources = []string{"^prop:pkl[.]outputFormat$"}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			text := src
			switch edit {
			case "typo":
				text = strings.Replace(src, `"escalate"`, `/* 💡 */ "escalte"`, 1)
			case "broken":
				text = strings.Replace(src, "withinMinutes = 5", "withinMinutes = /* 💡 */", 1)
			case "zero":
				text = strings.Replace(src, "withinMinutes = 5", "withinMinutes = 0", 1)
			}
			out, err := e.EvaluateOutputText(t.Context(), pkl.TextSource(text))
			if edit == "broken" || edit == "zero" {
				var diag *pkl.EvalError
				if !errors.As(err, &diag) || out != "" {
					t.Fatal(out, err)
				}
				if !strings.Contains(diag.ErrorOutput, "18 |") || (edit == "zero" && !strings.Contains(diag.ErrorOutput, "8 | withinMinutes")) {
					t.Fatal(diag)
				}
				t.Log(diag.ErrorOutput)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			compare(t, out, edit == "typo")
		})
	}
}
