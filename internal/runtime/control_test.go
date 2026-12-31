package runtime

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

// Count actual activity invocations. A Skipped label alone cannot prove
// that the worker never ran an excluded branch.
func controlRun(t *testing.T, name string, syncRace bool, mutate func(*RunV2)) (ir.Value, []string, []string) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(Scoped)
	var mu sync.Mutex
	both := make(chan struct{})
	var calls, exits []string
	env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
	env.RegisterActivityWithOptions(func(_ context.Context, e Event) error {
		mu.Lock()
		defer mu.Unlock()
		if e.Exit != "" {
			exits = append(exits, e.Exit)
		}
		return nil
	}, activity.RegisterOptions{Name: "Record"})
	env.RegisterActivityWithOptions(func(ctx context.Context, id string, c ir.Call) (question.Result, error) {
		mu.Lock()
		calls = append(calls, c.ID)
		// A fast winner can cancel the other activity before it starts.
		// In the overlap case require both to start before either can win.
		wait := syncRace && (c.ID == "web" || c.ID == "server")
		if wait && slices.Contains(calls, "web") && slices.Contains(calls, "server") {
			close(both)
		}
		mu.Unlock()
		if wait {
			select {
			case <-both:
			case <-time.After(2 * time.Second):
				t.Error("race did not overlap")
			}
		}
		return (&Store{}).InvokeV2(ctx, id, c)
	}, activity.RegisterOptions{Name: "InvokeV2"})
	r := RunV2{ID: name}
	loadExample(t, name, &r.Definition)
	loadExample(t, name+"-input", &r.Input)
	mutate(&r)
	env.ExecuteWorkflow(InterpretV2, r)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var result ir.Value
	if err := env.GetWorkflowResult(&result); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	return result, slices.Clone(calls), slices.Clone(exits)
}

func TestSelectiveDispatch(t *testing.T) {
	for _, tc := range []struct {
		name           string
		ui, api, draft bool
		calls          []string
		tag            string
	}{
		{"none", true, true, true, nil, "Skipped"},
		{"fallback", false, false, false, []string{"docs"}, "Skipped"},
		{"one", false, true, false, []string{"service", "server"}, "Completed"},
		{"first", true, true, false, []string{"browser", "web"}, "Completed"},
		{"all", true, true, false, []string{"browser", "service", "server", "web"}, "Completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, calls, _ := controlRun(t, "selective", tc.name == "all", func(r *RunV2) {
				r.Input.Data["ui"], r.Input.Data["api"], r.Input.Data["draft"] = tc.ui, tc.api, tc.draft
				if tc.name == "first" {
					r.Definition = bytes.Replace(r.Definition, []byte(`"mode":"all"`), []byte(`"mode":"first"`), 1)
				}
			})
			slices.Sort(calls)
			slices.Sort(tc.calls)
			if out.Tag != tc.tag || !slices.Equal(calls, tc.calls) {
				t.Fatal(calls, out)
			}
		})
	}
}
func TestLoopExitControlsChild(t *testing.T) {
	for _, tc := range []struct {
		name         string
		stop, skip   int
		calls, exits []string
		tag          string
	}{
		{"early break", 1, 2, []string{"tick"}, []string{"break"}, "Attempt"},
		{"last break", 3, 2, []string{"tick", "tick", "check", "tick"}, []string{"continue", "break"}, "Attempt"},
		{"normal", 9, 1, []string{"tick", "check", "tick", "check"}, nil, "Attempt"},
		{"exhaust", 9, 9, []string{"tick", "tick", "tick"}, []string{"continue", "continue", "continue"}, "Exhausted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, calls, exits := controlRun(t, "iteration", false, func(r *RunV2) { r.Input.Data["skipUntil"], r.Input.Data["stopAt"] = tc.skip, tc.stop })
			if out.Tag != tc.tag || !slices.Equal(calls, tc.calls) || !slices.Equal(exits, tc.exits) {
				t.Fatal(out, calls, exits)
			}
			if tc.tag == "Exhausted" && out.Data["attempted"].(map[string]any)["number"] != float64(3) {
				t.Fatal(out)
			}
		})
	}
}
