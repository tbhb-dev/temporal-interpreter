package verify

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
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
	if name == "review" {
		input = "subject"
	}
	if name == "selective" || name == "iteration" || name == "panel" || name == "factory" {
		input = name + "-input"
	}
	if name == "tree" {
		input = "tree-input"
	}
	if name == "batch" {
		input = "batch-input"
	}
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
	for _, name := range []string{"fix-loop.v2", "parallel", "question", "question-offer", "review", "contest", "batch", "panel", "factory", "iteration", "selective", "tree"} {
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
		if name == "tree" {
			for _, end := range []string{"ready", "partial", "unavailable", "@canceled"} {
				if report.Outcomes[end] == 0 {
					t.Errorf("tree never reached %s", end)
				}
			}
		}
		if name == "parallel" && (report.Outcomes["merge"] == 0 || report.Outcomes["stop"] == 0 || !slices.Contains(report.Covered, "review")) {
			t.Fatal(report)
		}
		if name == "factory" && (report.Outcomes["ready"] == 0 || report.Outcomes["held"] == 0 || !slices.Contains(report.Covered, "fix")) {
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

func TestForkedReviewReplay(t *testing.T) {
	r := v2Example(t, "review")
	var s passCase
	if err := ir.Decode(r["scenario"], &s); err != nil {
		t.Fatal(err)
	}
	s.Simulate = true
	s.Prefix = []int{0, 0, 0}
	s.Inject = map[int]injection{3: {Version: 8, After: 20}}
	r["scenario"], _ = json.Marshal(s)
	fork := checkV2(t, r, nil)
	if fork.Status != "simulated" || fork.Outcomes["retired"] != 1 {
		t.Fatal(fork)
	}
	judge := fork.Trace[2]
	if judge.At != 21 || judge.Bindings["out.stage"] != "Outdated" || len(judge.Evaluations) != 1 || judge.Evaluations[0].Result != true || judge.Output.Data["counted"] != false || judge.Sent == nil {
		t.Fatal(judge)
	}
	s.Simulate = false
	s.Prefix = nil
	for _, f := range fork.Trace {
		s.Path = append(s.Path, f.Choice)
	}
	r["scenario"], _ = json.Marshal(s)
	replay := checkV2(t, r, nil)
	if replay.Outcomes["retired"] != 1 || replay.Trace[2].At != 21 {
		t.Fatal(replay)
	}
}

func TestScopeInjection(t *testing.T) {
	for _, tc := range []struct {
		step   int
		inject injection
		want   string
	}{
		{2, injection{Fail: true}, "empty"},
		{5, injection{After: 61}, "held"},
		{5, injection{Signal: "hold"}, "held"},
		{3, injection{Cancel: true}, "@canceled"},
	} {
		r := v2Example(t, "batch")
		var s passCase
		if err := ir.Decode(r["scenario"], &s); err != nil {
			t.Fatal(err)
		}
		s.Simulate = true
		s.Expect = []string{tc.want}
		s.Inject = map[int]injection{tc.step: tc.inject}
		r["scenario"], _ = json.Marshal(s)
		report := checkV2(t, r, nil)
		if report.Status != "simulated" || report.Outcomes[tc.want] != 1 {
			t.Fatal(tc, report)
		}
	}
}

func TestInterruptedStage(t *testing.T) {
	r := v2Example(t, "batch")
	r["scenario"] = json.RawMessage(`{"simulate":true,"inject":{"1":{"interrupt":"withdraw"}},"expect":["withdrawn"]}`)
	got := checkV2(t, r, nil)
	if got.Outcomes["withdrawn"] != 1 || len(got.Trace) != 1 || got.Trace[0].Phase != "interrupted" || got.Trace[0].Output.Data["event"] != "withdraw" {
		t.Fatal(got)
	}
}

func TestFactoryFetchFaultsStopBeforeBuild(t *testing.T) {
	for _, fetch := range []string{"denied", "exhausted"} {
		r := v2Example(t, "factory")
		r["scenario"] = json.RawMessage(`{"effects":{"issue":[{"fetch":"` + fetch + `"}]},"forbid":["build"],"expect":["@waiting"]}`)
		report := checkV2(t, r, nil)
		if report.Status != "exhaustive" || report.Outcomes["@waiting"] != 1 || !slices.Contains(report.Covered, "ask") {
			t.Fatal(fetch, report)
		}
	}
}

func TestRecordedLoopExit(t *testing.T) {
	r := v2Example(t, "iteration")
	r["scenario"] = json.RawMessage(`{"simulate":true,"effects":{"retry":[{"childExit":"break","output":{"tag":"Attempt","data":{"number":1,"stopAt":1,"skipUntil":2,"checks":0}}}]}}`)
	report := checkV2(t, r, nil)
	if len(report.Trace) != 2 || report.Trace[0].Exit != "break" || report.Trace[1].ID != "done" {
		t.Fatalf("unexpected trace %+v", report.Trace)
	}
	r["scenario"] = bytes.ReplaceAll(r["scenario"], []byte(`"break"`), []byte(`"jump"`))
	if bad := checkV2(t, r, nil); bad.Violations == 0 {
		t.Fatal("accepted an undeclared child exit")
	}
}

func TestFactoryReferences(t *testing.T) {
	r := v2Example(t, "factory")
	var g ir.Graph
	if err := ir.Decode(r["definition"], &g); err != nil {
		t.Fatal(err)
	}
	fields := g.Types["FactoryState"].Record
	fields["patch"] = "optional:artifact:string"
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ir.Compile(raw, review.Registry()); err == nil {
		t.Fatal("accepted mixed factory schemas")
	}
	fields["tests"] = "optional:artifact:string"
	r["definition"], err = json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	report := checkV2(t, r, nil)
	if report.Status != "exhaustive" || report.Outcomes["ready"] == 0 || report.Outcomes["held"] == 0 {
		t.Fatal(report)
	}
}
