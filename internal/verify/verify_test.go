package verify

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

func fixture(t testing.TB, name string) Request {
	t.Helper()
	var r Request
	read := func(file string, v any) {
		data, err := os.ReadFile("../../examples/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if err := engine.Decode(data, v); err != nil {
			t.Fatal(err)
		}
	}
	read("scenarios/"+name, &r.Scenario)
	if name == "fix-loop" {
		read(name, &r.Definition)
		read("change", &r.Input)
	} else if r.Scenario.Model == "" {
		read("research", &r.Definition)
		read("issue", &r.Input)
	}
	return r
}

func run(t *testing.T, r Request, status string) Report {
	t.Helper()
	report, err := Run(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != status {
		t.Fatalf("want %s, got %+v", status, report)
	}
	return report
}

func TestRaceAndReplay(t *testing.T) {
	for _, tc := range []struct {
		name, status       string
		states, violations int
	}{
		{"withdrawal", "counterexample", 13, 2}, {"atomic", "exhaustive", 11, 0}, {"stale", "counterexample", 10, 3},
	} {
		r := fixture(t, tc.name)
		report := run(t, r, tc.status)
		if report.States != tc.states || report.Violations != tc.violations {
			t.Fatal(report)
		}
		for _, f := range report.Trace {
			r.Scenario.Path = append(r.Scenario.Path, f.Choice)
		}
		if tc.name == "withdrawal" && !slices.Equal(r.Scenario.Path, []int{0, 1, 2, 4}) {
			t.Fatal(r.Scenario.Path)
		}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var replay Request
		if err := engine.Decode(data, &replay); err != nil {
			t.Fatal(err)
		}
		status := "simulated"
		if tc.violations > 0 {
			status = "counterexample"
		}
		got := run(t, replay, status)
		if !reflect.DeepEqual(report.Trace, got.Trace) || report.Reason != got.Reason {
			t.Fatal(got)
		}
		replay.Scenario.Path = append(replay.Scenario.Path, 0)
		if _, err := Run(t.Context(), replay); err == nil {
			t.Fatal("extra replay step accepted")
		}
	}
}

func TestFaults(t *testing.T) {
	r := fixture(t, "research")
	report := run(t, r, "exhaustive")
	if report.Policies != 1 || report.PolicyCases != 2 || len(report.Outcomes) != 6 {
		t.Fatal(report)
	}
	for _, outcome := range r.Scenario.Expect {
		if report.Outcomes[outcome] != 1 {
			t.Fatal(outcome)
		}
	}
	r.Scenario.Simulate = true
	sim := run(t, r, "simulated")
	last := sim.Trace[len(sim.Trace)-1]
	if last.At != 1209603 || last.ID != "complete" || last.Step != 6 || last.Facts.Approval != 1 {
		t.Fatal(last)
	}
	events := strings.Join(sim.Trace[4].Events, " ")
	for _, word := range []string{"duplicate", "restored", "ignored"} {
		if !strings.Contains(events, word) {
			t.Fatal(events)
		}
	}
	if r.Scenario.Effects["extract"][0].Output.Data["research"] != "" {
		t.Fatal("agent mutated script output")
	}
	r.Scenario.Effects["review"] = []Outcome{{Events: []Event{{Kind: "approve", Lost: true}}}}
	if run(t, r, "counterexample").Outcomes["@waiting"] != 1 {
		t.Fatal("lost decision advanced")
	}
	r.Scenario.Effects["extract"] = []Outcome{{Events: []Event{{Kind: "fail"}, {Kind: "restart"}, {Kind: "fail"}, {Kind: "fail"}}}}
	if run(t, r, "simulated").Outcomes["@failed"] != 1 {
		t.Fatal("retry limit reset")
	}
}

func TestBoundsAndGuards(t *testing.T) {
	r := fixture(t, "fix-loop")
	if run(t, r, "exhaustive").Outcomes["merge"] != 1 {
		t.Fatal("wrong terminal")
	}
	r.Input.Data["reviewPassAt"] = 9
	report := run(t, r, "exhaustive")
	count := 0
	for _, f := range report.Trace {
		if f.ID == "fix" && !f.Exhausted {
			count++
		}
		if f.Exhausted && (f.Next != "escalate" || f.Visit != 2 || len(f.Events) != 0) {
			t.Fatal(f)
		}
	}
	if count != 2 || report.Outcomes["abandoned"] != 1 {
		t.Fatal(report)
	}
	r.Scenario.Forbid = []string{"escalate"}
	run(t, r, "counterexample")
	r.Scenario.Limit = 2
	run(t, r, "incomplete")
	r = fixture(t, "fix-loop")
	r.Scenario.Assert["merge"] = "out_revision > 10"
	run(t, r, "counterexample")
	delete(r.Scenario.Effects, "fix")
	run(t, r, "incomplete")
	r = fixture(t, "fix-loop")
	r.Definition.Budget = 2
	run(t, r, "counterexample")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(ctx, r); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestAuthoring(t *testing.T) {
	for _, modify := range []func(*Request){
		func(r *Request) {
			r.Definition.Nodes[2].Code = `permit(principal, action == Action::"typo", resource);`
		},
		func(r *Request) { r.Definition.Nodes[0].Code = "def run(tag, data):\n    return missing" },
		func(r *Request) { r.Definition.Nodes[0].Code = "def run(data):\n    return data" },
		func(r *Request) { r.Definition.Nodes[1].Routes[0].When = "out_title" },
		func(r *Request) { r.Scenario.PolicyCases[1].Want = "allow" },
		func(r *Request) { r.Scenario.Assert["complete"] = "out_number == 1" },
		func(r *Request) { r.Scenario.Effects["extract"][0].Output.Data["title"] = false },
		func(r *Request) { r.Scenario.Effects["review"][0].Events[0].Kind = "unknown" },
	} {
		r := fixture(t, "research")
		modify(&r)
		if _, err := Run(t.Context(), r); err == nil {
			t.Fatal("accepted invalid request", r)
		}
	}
	r := fixture(t, "research")
	r.Definition.Nodes[1].Routes[0].To = "research"
	report := run(t, r, "counterexample")
	if len(report.Warnings) != 2 || !strings.Contains(report.Reason, "without authorize") {
		t.Fatal(report)
	}
	r = fixture(t, "research")
	r.Definition.Nodes[2].Code = "forbid(principal, action, resource);"
	r.Scenario.PolicyCases = nil
	if run(t, r, "exhaustive").Outcomes["@denied"] == 0 {
		t.Fatal("Cedar bypassed")
	}
	r = fixture(t, "fix-loop")
	warnings := Analyze(r.Definition, map[string][]string{"abandoned": {"review"}})
	if len(warnings) != 1 {
		t.Fatal("missed exhaustion bypass", warnings)
	}
}
