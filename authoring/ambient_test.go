package authoring

import (
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// Vary only a synthetic value supplied by the test. The base fixtures
// never request it. Each edited source is identical across both runs.
func TestAmbientDeadline(t *testing.T) {
	const name = "WAIT_FIXTURE_MINUTES"
	for _, tc := range []struct {
		lang, original, edited, behavior string
	}{
		{"json", `"withinMinutes": 5`, `"withinMinutes": "${WAIT_FIXTURE_MINUTES}"`, "decode"},
		{"cue", "withinMinutes: 5", "withinMinutes: 5 @tag(WAIT_FIXTURE_MINUTES,type=int)", "constant"},
		{"jsonnet", "wait(5)", "wait(std.parseInt(std.extVar('WAIT_FIXTURE_MINUTES')))", "export"},
		{"hcl", "within_minutes = 5", "within_minutes = WAIT_FIXTURE_MINUTES", "export"},
		{"pkl", "withinMinutes = 5", `withinMinutes = read("env:WAIT_FIXTURE_MINUTES").toInt()`, "ambient"},
		{"dhall", "retry = wait 5", "retry = wait (env:WAIT_FIXTURE_MINUTES : Natural)", "ambient"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			if (tc.lang == "pkl" || tc.lang == "dhall") && os.Getenv("AUTHORING_CLI") != "1" {
				t.Skip("set AUTHORING_CLI=1 with pinned tools")
			}
			base := read(t, "waits."+tc.lang)
			if strings.Count(base, tc.original) != 1 {
				t.Fatal("edit must be unique")
			}
			edited := strings.Replace(base, tc.original, tc.edited, 1)
			for _, minutes := range []string{"2", "9"} {
				t.Setenv(name, minutes)
				for _, source := range []string{base, edited} {
					var raw []byte
					var err error
					if tc.lang == "hcl" {
						raw, _, err = blocks(source)
					} else {
						raw, _, err = export(tc.lang, source)
					}
					if source == edited && tc.behavior == "export" {
						if err == nil || !strings.Contains(err.Error(), name) && !strings.Contains(err.Error(), "Variables not allowed") {
							t.Fatal(err)
						}
						t.Logf("env=%s export rejected", minutes)
						continue
					}
					if err != nil {
						t.Fatal(err)
					}
					issues, err := problems(raw)
					if source == edited && tc.behavior == "decode" {
						if err == nil || !strings.Contains(err.Error(), "withinMinutes") {
							t.Fatal(err)
						}
						t.Logf("env=%s decode rejected", minutes)
						continue
					}
					if err != nil || len(issues) > 0 {
						t.Fatal(issues, err)
					}
					want := "5"
					if source == edited && tc.behavior == "ambient" {
						want = minutes
					}
					control := strings.Replace(read(t, "waits.json"), `"withinMinutes": 5`, `"withinMinutes": `+want, 1)
					var a, b any
					if json.Unmarshal(raw, &a) != nil || json.Unmarshal([]byte(control), &b) != nil || !reflect.DeepEqual(a, b) {
						t.Fatal(string(raw), control)
					}
					t.Logf("env=%s edited=%t retry=%s", minutes, source == edited, want)
				}
			}
		})
	}
}

func TestRestrictAmbientDeadline(t *testing.T) {
	if os.Getenv("AUTHORING_CLI") != "1" {
		t.Skip("set AUTHORING_CLI=1 with pinned tools")
	}
	t.Setenv("WAIT_FIXTURE_MINUTES", "9")
	for _, tc := range []struct {
		lang, original, edited, diagnostic string
	}{
		{"pkl", "withinMinutes = 5", `withinMinutes = read("env:WAIT_FIXTURE_MINUTES").toInt()`, "Refusing to read resource"},
		{"dhall", "retry = wait 5", "retry = wait (env:WAIT_FIXTURE_MINUTES : Natural)", "Import resolution is disabled"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			base := read(t, "waits."+tc.lang)
			for _, source := range []string{base, strings.Replace(base, tc.original, tc.edited, 1)} {
				cmd := exec.Command("dhall", "normalize")
				if tc.lang == "pkl" {
					cmd = exec.Command("pkl", "eval", "--no-project", "--allowed-resources=^prop:pkl[.]outputFormat$", "-f", "json", "-")
				}
				cmd.Stdin = strings.NewReader(source)
				raw, err := cmd.CombinedOutput()
				if source != base {
					if err == nil || !strings.Contains(string(raw), tc.diagnostic) {
						t.Fatal(err, string(raw))
					}
					continue
				}
				if err != nil {
					t.Fatal(err, string(raw))
				}
				if tc.lang == "dhall" {
					raw, _, err = export("dhall", string(raw))
					if err != nil {
						t.Fatal(err)
					}
				}
				var a, b any
				if json.Unmarshal(raw, &a) != nil || json.Unmarshal([]byte(read(t, "waits.json")), &b) != nil || !reflect.DeepEqual(a, b) {
					t.Fatal(string(raw))
				}
			}
		})
	}
}
