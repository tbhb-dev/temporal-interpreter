package verify

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestCapturePanel(t *testing.T) {
	if os.Getenv("STUDIO_CAPTURE") != "1" {
		t.Skip("set STUDIO_CAPTURE=1 with Node supporting TypeScript")
	}
	req := v2Example(t, "panel")
	var example passCase
	if err := json.Unmarshal(req["scenario"], &example); err != nil {
		t.Fatal(err)
	}
	input := req["input"]
	run := func(s passCase, subject json.RawMessage) Report {
		t.Helper()
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		req["scenario"], req["input"] = raw, subject
		r := checkV2(t, req, nil)
		if len(r.Trace) < 4 || r.Violations != 0 {
			t.Fatal(r)
		}
		return r
	}
	unanimous := example.Effects["panel"][1]
	s := passCase{Effects: map[string][]effect{"panel": {unanimous}}}
	approved := run(s, input)
	s.Effects["tally"] = []effect{{Version: 8}}
	retired := run(s, input)
	a, b := captureDecisions(t, req["definition"], approved), captureDecisions(t, req["definition"], retired)
	t.Log(a.Expected, b.Expected)
	if a.Source != b.Source || slices.Equal(a.Expected, b.Expected) {
		t.Fatal(a, b)
	}
	var replay passCase
	if err := json.Unmarshal([]byte(b.Source), &replay); err != nil {
		t.Fatal(err)
	}
	check := func(r Report, expected []string, version json.Number, counted bool) {
		t.Helper()
		var path []string
		for _, f := range r.Trace {
			path = append(path, f.ID)
		}
		end := r.Trace[len(r.Trace)-1].Input.Data
		t.Log(path, end)
		verdict, stage := "", "Outdated"
		if counted {
			verdict, stage = "approve", "Finished"
		}
		if end["verdict"] != verdict || end["stage"] != stage {
			t.Fatal(end)
		}
		if !slices.Equal(path, expected) || end["counted"] != counted || end["current"] != version {
			t.Fatal(path, end)
		}
	}
	check(approved, a.Expected, "7", true)
	check(retired, b.Expected, "8", false)
	check(run(replay, input), a.Expected, "7", true)
	edited := bytes.Replace(input, []byte(`"version":7`), []byte(`"version":8`), 1)
	check(run(replay, edited), a.Expected, "8", true)
	replay.Effects["tally"] = s.Effects["tally"]
	restored := run(replay, input)
	check(restored, b.Expected, "8", false)
	if !reflect.DeepEqual(restored.Trace, retired.Trace) {
		t.Fatal("version did not restore trace")
	}
}
