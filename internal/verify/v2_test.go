package verify

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

func v2Example(t *testing.T, name string) map[string]json.RawMessage {
	t.Helper()
	read := func(file string) json.RawMessage {
		b, err := os.ReadFile("../../examples/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	definition, input := name, "change"
	if strings.HasPrefix(name, "question") {
		definition, input = "question", "ask"
	}
	return map[string]json.RawMessage{"definition": read(definition), "input": read(input), "scenario": read("scenarios/" + name)}
}

func checkV2(t *testing.T, r map[string]json.RawMessage, m *Model) Report {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	report, err := CheckJSON(t.Context(), raw, m)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestV2VerificationCoverage(t *testing.T) {
	covered := map[string]bool{}
	for _, name := range []string{"fix-loop.v2", "parallel", "question", "question-offer"} {
		r := v2Example(t, name)
		var m Model
		report := checkV2(t, r, &m)
		if report.Status != "exhaustive" || len(m.edges) != report.Transitions || len(m.bad) != 0 || len(m.terminal) == 0 {
			t.Fatal(name, report)
		}
		var g ir.Graph
		if err := ir.Decode(r["definition"], &g); err != nil {
			t.Fatal(err)
		}
		for _, n := range g.Nodes {
			if slices.Contains(report.Covered, n.ID) {
				covered[n.Kind] = true
			}
		}
		if name == "parallel" && (report.Outcomes["merge"] == 0 || report.Outcomes["stop"] == 0 || !slices.Contains(report.Covered, "review")) {
			t.Fatal(report)
		}
		if name == "question" && !slices.Contains(report.Covered, "remind") {
			t.Fatal(report)
		}
	}
	for _, kind := range ir.Kinds() {
		if !covered[kind] {
			t.Errorf("add verification coverage for %s", kind)
		}
	}
}

func TestQuestionCounterexampleReplay(t *testing.T) {
	r := v2Example(t, "question")
	r["definition"] = bytes.Replace(r["definition"], []byte(`"to":"accept"`), []byte(`"to":"done"`), 1)
	var m Model
	bad := checkV2(t, r, &m)
	if bad.Status != "counterexample" || bad.Reason != "ended before resolution" || len(m.bad) == 0 || !strings.Contains(m.TLA(), "done step") {
		t.Fatal(bad)
	}
	var s passCase
	if err := ir.Decode(r["scenario"], &s); err != nil {
		t.Fatal(err)
	}
	for _, f := range bad.Trace {
		s.Path = append(s.Path, f.Choice)
	}
	r["scenario"], _ = json.Marshal(s)
	replay := checkV2(t, r, nil)
	if replay.Reason != bad.Reason || len(replay.Trace) != len(bad.Trace) {
		t.Fatal(replay)
	}
}

func TestV2MissingEffectIncomplete(t *testing.T) {
	r := v2Example(t, "parallel")
	r["scenario"] = json.RawMessage(`{}`)
	report := checkV2(t, r, nil)
	if report.Status != "incomplete" || !strings.Contains(report.Incomplete, "missing branch outputs") {
		t.Fatal(report)
	}
}
