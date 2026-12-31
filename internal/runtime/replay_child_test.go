package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

type childStart struct {
	run, scope, revision, input string
	limit                       int
}

func childArguments(r RunV2, scope string) childStart {
	revision, _, err := ir.Revision(r.Definition)
	if err != nil {
		panic(err)
	}
	data, err := json.Marshal(r.Input)
	if err != nil {
		panic(err)
	}
	return childStart{r.ID, scope, revision, string(data), r.PassLimit}
}

func (o *replayOutbound) ExecuteChildWorkflow(ctx workflow.Context, name string, args ...any) workflow.ChildWorkflowFuture {
	if name == "Scoped" {
		o.trace.children = append(o.trace.children, childArguments(args[0].(RunV2), args[1].(string)))
	}
	return o.Next.ExecuteChildWorkflow(ctx, name, args...)
}

func TestReplayChildBoundary(t *testing.T) {
	dc := converter.GetDefaultDataConverter()
	decode := func(p *commonpb.Payloads) childStart {
		t.Helper()
		var r RunV2
		var scope string
		if err := dc.FromPayloads(p, &r, &scope); err != nil {
			t.Fatal(err)
		}
		return childArguments(r, scope)
	}
	for _, tc := range []struct {
		parent   string
		children []string
		change   bool
	}{
		{"contest", []string{"contest-stage"}, false},
		{"loop", []string{"loop-continue", "loop-return", "loop-break"}, false},
		{"loop", []string{"loop-continue", "loop-return", "loop-break"}, true},
	} {
		name := tc.parent
		if tc.change {
			name += "-changed"
		}
		t.Run(name, func(t *testing.T) {
			h := history(t, tc.parent)
			parent := func(ctx workflow.Context, r RunV2) (ir.Value, error) {
				if tc.change {
					r.Definition = bytes.Replace(r.Definition, []byte("data['number']+1"), []byte("data['number']+2"), 1)
				}
				return InterpretV2(ctx, r)
			}
			trace, err := replay(t, h, parent)
			if err != nil {
				t.Fatal(err)
			}
			checkReplay(t, h, trace)
			if len(trace.children) != len(tc.children) {
				t.Fatal(len(trace.children))
			}
			starts := map[int64]int{}
			var sent []childStart
			completed := 0
			for _, event := range h.Events {
				if a := event.GetStartChildWorkflowExecutionInitiatedEventAttributes(); a != nil {
					starts[event.EventId] = len(sent)
					sent = append(sent, decode(a.Input))
				}
				a := event.GetChildWorkflowExecutionCompletedEventAttributes()
				if a == nil {
					continue
				}
				i, ok := starts[a.InitiatedEventId]
				if !ok || i >= len(tc.children) {
					t.Fatal(a.InitiatedEventId)
				}
				delete(starts, a.InitiatedEventId)
				child := history(t, tc.children[i])
				start := child.Events[0].GetWorkflowExecutionStartedEventAttributes()
				if a.WorkflowExecution.WorkflowId != start.WorkflowId || a.WorkflowExecution.RunId != start.OriginalExecutionRunId || sent[i] != decode(start.Input) {
					t.Fatal("child identity or input", i)
				}
				var returned, received ir.Result
				end := child.Events[len(child.Events)-1].GetWorkflowExecutionCompletedEventAttributes()
				if err := dc.FromPayloads(end.Result, &returned); err != nil {
					t.Fatal(err)
				}
				if err := dc.FromPayloads(a.Result, &received); err != nil || !reflect.DeepEqual(returned, received) {
					t.Fatal("child result", i, err)
				}
				got := trace.children[i]
				if (got.revision != sent[i].revision) != tc.change {
					t.Fatal("unexpected child revision", i)
				}
				got.revision = sent[i].revision
				if got != sent[i] {
					t.Fatal("changed non-revision arguments", i)
				}
				completed++
			}
			if completed != len(tc.children) || len(starts) != 0 {
				t.Fatal(completed, starts)
			}
			t.Logf("children=%d changed revision=%t", completed, tc.change)
			if tc.parent != "loop" {
				return
			}
			// Execute the same worker with fresh child results, starting from
			// the saved workflow input instead of a newer example file.
			var r RunV2
			if err := dc.FromPayloads(h.Events[0].GetWorkflowExecutionStartedEventAttributes().Input, &r); err != nil {
				t.Fatal(err)
			}
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.RegisterWorkflow(Scoped)
			env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
			env.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
			env.RegisterActivityWithOptions((&Store{}).InvokeV2, activity.RegisterOptions{Name: "InvokeV2"})
			env.ExecuteWorkflow(parent, r)
			if err := env.GetWorkflowError(); err != nil {
				t.Fatal(err)
			}
			var result ir.Value
			want := float64(3)
			if tc.change {
				want = 4
			}
			if err := env.GetWorkflowResult(&result); err != nil || result.Data["number"] != want {
				t.Fatal(result, err)
			}
			t.Log("fresh", result)
		})
	}
}
