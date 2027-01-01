package verify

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
)

// Exercise the actual Studio capture function without starting a browser.
// Keep the Go-only verification suite independent of Node.
func TestCaptureWait(t *testing.T) {
	if os.Getenv("STUDIO_CAPTURE") != "1" {
		t.Skip("set STUDIO_CAPTURE=1 with Node supporting TypeScript")
	}
	graph := func(first, second, producer string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"version":2,"name":"Two prompts","input":"Decision","entry":{"to":%[1]q},"budget":4,"types":{"Decision":{"record":{"event":"string"}}},"nodes":[
 {"id":%[1]q,"kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":30,"routes":[{"to":%[2]q}]},
 {"id":%[2]q,"kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":5,"routes":[{"to":"read"}]},
 {"id":"read","kind":"branch","input":"Decision","routes":[{"to":"done","send":{"ref":"nodes.%[3]s.output"}}]},
 {"id":"done","kind":"end","input":"Decision"}]}`, first, second, producer))
	}
	run := func(def, scenario json.RawMessage) (Report, error) {
		raw, err := json.Marshal(map[string]json.RawMessage{"definition": def, "scenario": scenario, "input": json.RawMessage(`{"tag":"Decision","data":{"event":"start"}}`)})
		if err != nil {
			t.Fatal(err)
		}
		return CheckJSON(t.Context(), raw, nil)
	}
	original := graph("review", "retry", "review")
	for _, second := range []string{"answered", "timeout"} {
		report, err := run(original, json.RawMessage(fmt.Sprintf(`{"effects":{"review":[{"signal":"answered"}],"retry":[{"signal":%q}]}}`, second)))
		if err != nil || len(report.Trace) != 4 {
			t.Fatal(report, err)
		}
		seed := captureDecisions(t, original, report)
		scenario := json.RawMessage(seed.Source)
		for _, tc := range []struct {
			name, first, second, producer string
			step                          int
			result                        string
		}{
			{"original", "review", "retry", "review", 1, "answered"},
			{"rebind", "review", "retry", "retry", 2, second},
			{"swap", "retry", "review", "review", 2, "answered"},
			{"rename", "_retry", "review", "review", 0, ""},
		} {
			replay, err := run(graph(tc.first, tc.second, tc.producer), scenario)
			if tc.step == 0 {
				if err == nil || !strings.Contains(err.Error(), "invalid effect contract at retry") {
					t.Fatal(err)
				}
				continue
			}
			if err != nil || len(replay.Trace) != 4 {
				t.Fatal(replay, err)
			}
			var order []string
			for _, f := range replay.Trace {
				order = append(order, f.ID)
			}
			match := slices.Equal(order, seed.Expected)
			src := replay.Trace[2].Sources["nodes."+tc.producer+".output"]
			result := replay.Trace[3].Input.Data["event"]
			t.Logf("retry=%s edit=%s orderMatch=%t producer=%d result=%v", second, tc.name, match, src, result)
			if match != (tc.name != "swap") || src != tc.step || result != tc.result {
				t.Fatal(order, src, result)
			}
		}
	}

	// Compare holding the selected outcome with holding the arrival time.
	for _, tc := range []struct {
		after, deadline, capturedAge, timedAge int
		selected, recomputed                   string
	}{
		{4, 3, 0, 3, "answered", "timeout"},
		{5, 8, 8, 5, "timeout", "answered"},
		{6, 8, 8, 6, "timeout", "answered"},
	} {
		def := graph("review", "retry", "retry")
		timed := json.RawMessage(fmt.Sprintf(`{"effects":{"review":[{"signal":"answered"}],"retry":[{"signal":"answered"}]},"inject":{"2":{"after":%d}}}`, tc.after))
		before, err := run(def, timed)
		if err != nil || len(before.Trace) != 4 {
			t.Fatal(err)
		}
		seed := captureDecisions(t, def, before)
		edit := json.RawMessage(strings.Replace(string(def), `"timeoutSeconds":5`, fmt.Sprintf(`"timeoutSeconds":%d`, tc.deadline), 1))
		if tc.selected == "timeout" {
			// An empty select outcome supplies no signal.
			missing := json.RawMessage(`{"effects":{"review":[{"signal":"answered"}],"retry":[{}]}}`)
			absent, err := run(def, missing)
			if err != nil || !reflect.DeepEqual(absent.Trace, before.Trace) || !reflect.DeepEqual(captureDecisions(t, def, absent), seed) {
				t.Fatal(absent.Trace, before.Trace, err)
			}
			longer, err := run(edit, missing)
			if err != nil || len(longer.Trace) != 4 || longer.Trace[3].Input.Data["event"] != "timeout" || longer.Trace[1].At-longer.Trace[0].At != 8 {
				t.Fatal(longer.Trace, err)
			}
		}
		for _, trial := range []struct {
			name     string
			scenario json.RawMessage
			want     string
			age      int
		}{
			{"captured", json.RawMessage(seed.Source), tc.selected, tc.capturedAge}, {"timed", timed, tc.recomputed, tc.timedAge},
		} {
			after, err := run(edit, trial.scenario)
			if err != nil || len(after.Trace) != 4 {
				t.Fatal(err)
			}
			for i, f := range after.Trace {
				if f.ID != seed.Expected[i] {
					t.Fatal(f.ID)
				}
			}
			got := after.Trace[3].Input.Data["event"]
			t.Logf("arrival=%d deadline=%d %s selected=%v at=%d", tc.after, tc.deadline, trial.name, got, after.Trace[1].At)
			if before.Trace[3].Input.Data["event"] != tc.selected || got != trial.want || after.Trace[1].At-after.Trace[0].At != trial.age {
				t.Fatal(before.Trace[3].Input, got)
			}
		}
	}
}

type studioSeed struct {
	Source   string
	Expected []string
}

func captureDecisions(t *testing.T, definition json.RawMessage, report Report) studioSeed {
	t.Helper()
	raw, err := json.Marshal([]any{definition, report.Trace})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", "--input-type=module", "-e", `
 import {capture} from "./web/src/fixtures.ts";
 import {readFileSync} from "node:fs";
 const [graph,visits]=JSON.parse(readFileSync(0,"utf8"));
 console.log(JSON.stringify(capture(graph,visits,2))); `)
	cmd.Dir = "../.."
	cmd.Stdin = bytes.NewReader(raw)
	var seed studioSeed
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &seed); err != nil {
		t.Fatal(err)
	}

	return seed
}
