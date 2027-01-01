package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/verify"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

// A complete list of allowed ends may hide a wrong pairing of event and
// destination. Run the same definition against the verifier and SDK clock.
func TestSelectionGuard(t *testing.T) {
	for _, literal := range []string{"timeout", "timeuot", "answered"} {
		for _, signal := range []string{"answered", "timeout"} {
			t.Run(literal+"/"+signal, func(t *testing.T) {
				def := json.RawMessage(fmt.Sprintf(`{"version":2,"name":"Answer","types":{"Job":{"record":{"score":"int"}},"Decision":{"record":{"event":"string"}}},"input":"Job","entry":{"to":"gate"},"budget":2,"nodes":[
 {"id":"gate","kind":"select","input":"Job","returns":"Decision","signals":["answered"],"timeoutSeconds":4,
 "routes":[{"when":"out.event == '%s'","to":"escalate"},{"to":"consume"}]},
 {"id":"escalate","kind":"end","input":"Decision"},{"id":"consume","kind":"end","input":"Decision"}]}`, literal))
				input := ir.Value{Tag: "Job", Data: map[string]any{"score": 7}}
				check := func(signals, ends []string) verify.Report {
					t.Helper()
					var choices []map[string]string
					for _, event := range signals {
						choices = append(choices, map[string]string{"signal": event})
					}
					raw, err := json.Marshal(map[string]any{"definition": def, "input": input, "scenario": map[string]any{"expect": ends, "effects": map[string]any{"gate": choices}}})
					if err != nil {
						t.Fatal(err)
					}
					report, err := verify.CheckJSON(t.Context(), raw, nil)
					if err != nil {
						t.Fatal(err)
					}
					return report
				}
				expected := "consume"
				if signal == "timeout" {
					expected = "escalate"
				}
				broad := check([]string{"answered", "timeout"}, []string{"consume", "escalate"})
				specific := check([]string{signal}, []string{expected})
				var suite testsuite.WorkflowTestSuite
				env := suite.NewTestWorkflowEnvironment()
				env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
				terminal := make(chan string, 1)
				env.RegisterActivityWithOptions(func(_ context.Context, e Event) error {
					if e.Phase == "completed" {
						terminal <- e.Call.ID
					}
					return nil
				}, activity.RegisterOptions{Name: "Record"})
				if signal == "answered" {
					env.RegisterDelayedCallback(func() { env.SignalWorkflow("selection", Selection{Step: 1, Event: signal}) }, time.Second)
				}
				env.ExecuteWorkflow(InterpretV2, RunV2{ID: "question", Definition: def, Input: input})
				var result ir.Value
				if err := env.GetWorkflowResult(&result); err != nil || result.Data["event"] != signal {
					t.Fatal(err, result)
				}
				if len(terminal) != 1 {
					t.Fatal("missing terminal record")
				}
				end := <-terminal
				t.Logf("allowed=%s outcomes=%v paired=%s event=%s end=%s", broad.Status, broad.Outcomes, specific.Status, signal, end)
				want, status := "consume", "exhaustive"
				if literal == signal {
					want = "escalate"
				}
				if want != expected {
					status = "counterexample"
				}
				escalations := 1
				if literal == "timeuot" {
					escalations = 0
				}
				if broad.Status != "exhaustive" || broad.Violations != 0 ||
					broad.Outcomes["escalate"] != escalations || broad.Outcomes["consume"] != 2-escalations ||
					specific.Status != status || specific.Outcomes[end] != 1 || end != want {
					t.Fatal(broad.Status, broad.Outcomes, specific.Status, specific.Reason, end)
				}
			})
		}
	}
}
