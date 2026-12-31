package runtime

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

func history(t *testing.T, name string) *historypb.History {
	t.Helper()
	f, err := os.Open("testdata/replay/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h, err := client.HistoryFromJSON(f, client.HistoryJSONOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Events) == 0 || h.Events[len(h.Events)-1].GetWorkflowExecutionCompletedEventAttributes() == nil {
		t.Fatalf("%s must contain a complete workflow", name)
	}
	return h
}

// Temporal checks the command sequence. Also check which nodes the interpreter
// invoked and where it routed them, even if the activity names stayed the same.
type replayStep struct {
	Step                                   int
	Node, Phase, Route, Next, Winner, Exit string
}

func recordedStep(e Event) replayStep {
	return replayStep{e.Call.Step, e.Call.ID, e.Phase, e.Route, e.Next, e.Winner, e.Exit}
}

type replayTrace struct {
	interceptor.WorkerInterceptorBase
	steps    []replayStep
	calls    []replayCall
	children []childStart
	result   any
}

type replayInbound struct {
	interceptor.WorkflowInboundInterceptorBase
	trace *replayTrace
}

type replayOutbound struct {
	interceptor.WorkflowOutboundInterceptorBase
	trace *replayTrace
}

func (r *replayTrace) InterceptWorkflow(_ workflow.Context, next interceptor.WorkflowInboundInterceptor) interceptor.WorkflowInboundInterceptor {
	return &replayInbound{interceptor.WorkflowInboundInterceptorBase{Next: next}, r}
}

func (i *replayInbound) Init(out interceptor.WorkflowOutboundInterceptor) error {
	return i.Next.Init(&replayOutbound{interceptor.WorkflowOutboundInterceptorBase{Next: out}, i.trace})
}

func (i *replayInbound) ExecuteWorkflow(ctx workflow.Context, in *interceptor.ExecuteWorkflowInput) (any, error) {
	v, err := i.Next.ExecuteWorkflow(ctx, in)
	i.trace.result = v
	return v, err
}

func (o *replayOutbound) ExecuteActivity(ctx workflow.Context, name string, args ...any) workflow.Future {
	switch name {
	case "Record":
		o.trace.steps = append(o.trace.steps, recordedStep(args[0].(Event)))
	case "InvokeV2":
		call := args[1].(ir.Call)
		o.trace.steps = append(o.trace.steps, replayStep{Node: call.ID, Phase: "invoke"})
		opts := workflow.GetActivityOptions(ctx)
		limits := replayLimits{opts.StartToCloseTimeout, opts.HeartbeatTimeout, opts.RetryPolicy.MaximumAttempts}
		o.trace.calls = append(o.trace.calls, replayArguments(args[0].(string), call, limits))
	}
	return o.Next.ExecuteActivity(ctx, name, args...)
}

func replay(t *testing.T, h *historypb.History, parent func(workflow.Context, RunV2) (ir.Value, error)) (*replayTrace, error) {
	t.Helper()
	trace := &replayTrace{}
	r, err := worker.NewWorkflowReplayerWithOptions(worker.WorkflowReplayerOptions{
		Interceptors: []interceptor.WorkerInterceptor{trace},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.RegisterWorkflowWithOptions(parent, workflow.RegisterOptions{Name: "InterpretV2"})
	r.RegisterWorkflow(Scoped)
	start := h.Events[0].GetWorkflowExecutionStartedEventAttributes()
	// The SDK derives automatic child workflow IDs from the parent's run ID.
	err = r.ReplayWorkflowHistoryWithOptions(nil, h, worker.ReplayWorkflowHistoryOptions{
		OriginalExecution: workflow.Execution{ID: start.GetWorkflowId(), RunID: start.GetOriginalExecutionRunId()},
	})
	return trace, err
}

func checkReplay(t *testing.T, h *historypb.History, got *replayTrace, wantDrift ...int) {
	t.Helper()
	dc := converter.GetDefaultDataConverter()
	var want []replayStep
	var calls []replayCall
	for _, event := range h.Events {
		a := event.GetActivityTaskScheduledEventAttributes()
		switch a.GetActivityType().GetName() {
		case "Record":
			var e Event
			if err := dc.FromPayloads(a.Input, &e); err != nil {
				t.Fatal(err)
			}
			want = append(want, recordedStep(e))
		case "InvokeV2":
			var id string
			var c ir.Call
			if err := dc.FromPayloads(a.Input, &id, &c); err != nil {
				t.Fatal(err)
			}
			want = append(want, replayStep{Node: c.ID, Phase: "invoke"})
			limits := replayLimits{a.StartToCloseTimeout.AsDuration(), a.HeartbeatTimeout.AsDuration(), a.RetryPolicy.GetMaximumAttempts()}
			calls = append(calls, replayArguments(id, c, limits))
		}
	}
	if !slices.Equal(got.steps, want) {
		t.Errorf("steps\n got %v\nwant %v", got.steps, want)
	}
	if len(calls) != len(got.calls) {
		t.Fatalf("InvokeV2 calls got %d want %d", len(got.calls), len(calls))
	}
	var drift []int
	for i, c := range calls {
		if got.calls[i] != c {
			drift = append(drift, i)
		}
	}
	if !slices.Equal(drift, wantDrift) {
		t.Errorf("InvokeV2 argument or limit changes at %v, expected %v", drift, wantDrift)
	}
	end := h.Events[len(h.Events)-1].GetWorkflowExecutionCompletedEventAttributes()
	if end == nil {
		if got.result != nil {
			t.Errorf("unexpected result while asleep: %v", got.result)
		}
		return
	}
	raw, err := json.Marshal(got.result)
	if err != nil {
		t.Fatal(err)
	}
	var actual, expected any
	if err := ir.Decode(raw, &actual); err != nil {
		t.Fatal(err)
	}
	if err := ir.Decode(end.Result.Payloads[0].Data, &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Errorf("result got %v, want %v", actual, expected)
	}
}

func TestReplayHistories(t *testing.T) {
	for _, name := range []string{"contest", "contest-stage", "question", "review", "selective", "cancel", "loop", "loop-continue", "loop-return", "loop-break"} {
		t.Run(name, func(t *testing.T) {
			h := history(t, name)
			if name == "cancel" && !slices.ContainsFunc(h.Events, func(e *historypb.HistoryEvent) bool {
				return e.GetActivityTaskCancelRequestedEventAttributes() != nil
			}) {
				t.Fatal("race must request cancellation of a running loser")
			}
			trace, err := replay(t, h, InterpretV2)
			if err != nil {
				t.Fatal(err)
			}
			checkReplay(t, h, trace)
		})
	}
	t.Run("sleeping-question", func(t *testing.T) {
		h := history(t, "question")
		for i, e := range h.Events {
			if e.GetTimerStartedEventAttributes() != nil {
				h.Events = h.Events[:i+1]
				trace, err := replay(t, h, InterpretV2)
				if err != nil {
					t.Fatal(err)
				}
				checkReplay(t, h, trace)
				return
			}
		}
		t.Fatal("missing question deadline")
	})
}

func TestReplayVersioning(t *testing.T) {
	h := history(t, "contest")
	_, err := replay(t, h, func(ctx workflow.Context, r RunV2) (ir.Value, error) {
		if err := workflow.Sleep(ctx, time.Second); err != nil {
			return ir.Value{}, err
		}
		return InterpretV2(ctx, r)
	})
	if err == nil || !strings.Contains(err.Error(), "TMPRL1100") {
		t.Fatalf("want nondeterministic command mismatch, got %v", err)
	}

	delay := func(ctx workflow.Context) error {
		if workflow.GetVersion(ctx, "test-delay", workflow.DefaultVersion, 1) == workflow.DefaultVersion {
			return nil
		}
		return workflow.Sleep(ctx, time.Second)
	}
	trace, err := replay(t, h, func(ctx workflow.Context, r RunV2) (ir.Value, error) {
		if err := delay(ctx); err != nil {
			return ir.Value{}, err
		}
		return InterpretV2(ctx, r)
	})
	if err != nil {
		t.Fatal(err)
	}
	checkReplay(t, h, trace)

	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	start := env.Now()
	env.ExecuteWorkflow(delay)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if elapsed := env.Now().Sub(start); elapsed != time.Second {
		t.Fatalf("fresh execution delay = %v", elapsed)
	}
}

// Before the cancel-during-begin marker, this path closed immediately
// without scheduling a projection repair.
func TestReplayCancelDuringBegin(t *testing.T) {
	replayer := worker.NewWorkflowReplayer()
	replayer.RegisterWorkflow(InterpretV2)
	if err := replayer.ReplayWorkflowHistoryFromJSONFile(nil, "testdata/replay/cancel-begin.json"); err != nil {
		t.Fatal(err)
	}
}
