package runtime

import (
	"reflect"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/verify"
)

// Execute trusted, checked-in Starlark only in tests. Detect drift between
// offline contracts and the worker for the example inputs.
func TestScriptContracts(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		escalate    bool
	}{
		{"research", "issue", false}, {"fix-loop", "change", false}, {"fix-loop", "change", true},
	} {
		var req verify.Request
		loadExample(t, tc.name, &req.Definition)
		loadExample(t, tc.input, &req.Input)
		if tc.escalate {
			req.Input.Data["reviewPassAt"] = float64(9)
		}
		loadExample(t, "scenarios/"+tc.name, &req.Scenario)
		req.Scenario.Simulate = true
		report, err := verify.Run(t.Context(), req)
		if err != nil || report.Status != "simulated" {
			t.Fatalf("%s: %v %+v", tc.name, err, report)
		}
		for _, f := range report.Trace {
			for _, n := range req.Definition.Nodes {
				if n.ID != f.ID || f.Exhausted || n.Kind != "script" {
					continue
				}
				actual, err := script(n, f.Input)
				if err != nil || !reflect.DeepEqual(f.Output, &actual) {
					t.Fatalf("%s visit %d: contract %+v, got %+v (%v)", n.ID, f.Visit, f.Output, actual, err)
				}
			}
		}
	}
}
