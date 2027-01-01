package runtime

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	enum "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Existing interpreter control. Failure can read a previous success, even
// if that success was for another input. No proposal syntax in this graph.
func TestPriorOnFailure(t *testing.T) {
	var registry ir.Registry
	_, err := registry.Register("Lookup", ir.Contract{Version: 1, Effect: ir.RecordEffect, Input: "Query", Output: "Query", Types: ir.Types{"Query": {Record: ir.Fields{"key": "string"}}}, InfraAttempts: 1, TimeoutSeconds: 5})
	if err != nil {
		t.Fatal(err)
	}
	p, err := ir.Compile([]byte(`{"version":2,"name":"Earlier answer","input":"Query","budget":4,"entry":{"to":"read"},
 "types":{"Query":{"record":{"key":"string"}},"Report":{"record":{"now":"Query","prior":{"optional":"Query"}}}},
 "nodes":[{"id":"read","kind":"activity","activity":"Lookup","input":"Query","maxVisits":2,
 "routes":[{"to":"read","send":{"make":"Query","fields":{"key":{"literal":"B"}}}}],
 "failure":{"to":"done","send":{"make":"Report","fields":{"now":{"ref":"input"},"prior":{"ref":"nodes.read.previous.output"}}}}},
 {"id":"done","kind":"end","input":"Report"}]}`), registry)
	if err != nil {
		t.Fatal(err)
	}
	initial := ir.Value{Tag: "Query", Data: map[string]any{"key": "A"}}
	s, err := p.Start(initial, "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, failed := range []bool{false, true} {
		c, err := p.Current(s)
		if err != nil {
			t.Fatal(err)
		}
		tr, err := p.Complete(s, c.Token, initial, failed)
		if err != nil {
			t.Fatal(err)
		}
		if failed && tr.Sources["nodes.read.previous.output"] != 1 {
			t.Fatal(tr)
		}
	}
	c, err := p.Current(s)
	if err != nil || c.ID != "done" || c.Input.Data["now"].(map[string]any)["key"] != "B" || c.Input.Data["prior"].(map[string]any)["key"] != "A" {
		t.Fatal(c, err)
	}
}

// Test-only interpreter for one guarded node. Nil output means absent.
// A present output with a nil Value carries an explicit JSON null.
type skipInput struct{ Key, Text string }
type skipSite struct {
	Run   string
	Visit int
}
type skipOutput struct {
	Value    *string
	Kind     string
	Producer skipSite
}
type skipVisit struct {
	Site     skipSite
	Outcome  string
	Attempts int
	Output   *skipOutput
}
type skipState struct {
	Visits  int
	Input   skipInput
	Success *skipOutput
}

func (s *skipState) step(run string, in skipInput, action string, invoke func() (*string, error)) *skipVisit {
	if action == "bypass" {
		return nil
	}
	s.Visits++
	v := &skipVisit{Site: skipSite{run, s.Visits}, Outcome: "skipped"}
	switch action {
	case "run":
		v.Attempts++
		value, err := invoke()
		if err != nil {
			v.Outcome = "failed"
			return v
		}
		v.Outcome = "succeeded"
		v.Output = &skipOutput{value, "operation", v.Site}
		s.Input, s.Success = in, v.Output
	case "literal":
		fixed := "same"
		v.Output = &skipOutput{&fixed, "literal", v.Site}
	case "null":
		v.Output = &skipOutput{nil, "literal", v.Site}
	case "input":
		v.Output = &skipOutput{&in.Text, "input", v.Site}
	case "prior":
		if s.Success != nil && s.Input == in {
			prior := *s.Success
			prior.Kind = "prior"
			v.Output = &prior
		}
	case "absent":
	default:
		panic(action)
	}
	return v
}

// Local to the reader. Never mutate the producer's visit or history.
func skipRead(v *skipVisit, fallback string) *skipOutput {
	if v == nil || v.Outcome == "failed" {
		return nil
	}
	if v.Output != nil {
		return v.Output
	}
	return &skipOutput{&fallback, "reader", skipSite{}}
}

func TestSkipOutputs(t *testing.T) {
	in := skipInput{"A", "same"}
	var s skipState
	calls := 0
	run := func() (*string, error) { calls++; return &in.Text, nil }
	if v := s.step("one", in, "bypass", run); v != nil || s.Visits != 0 || skipRead(v, "x") != nil {
		t.Fatal(v)
	}
	first := s.step("one", in, "prior", run)
	left, right := skipRead(first, "left"), skipRead(first, "right")
	if first.Site.Visit != 1 || first.Attempts != 0 || *left.Value != "left" || *right.Value != "right" || first.Output != nil {
		t.Fatal(first)
	}
	var same []skipOutput
	for _, kind := range []string{"literal", "input", "absent"} {
		v := s.step("one", in, kind, run)
		if v.Outcome != "skipped" || v.Attempts != 0 {
			t.Fatal(v)
		}
		same = append(same, *skipRead(v, "same"))
	}
	null := s.step("one", in, "null", run)
	if skipRead(null, "x").Value != nil || calls != 0 || s.Success != nil {
		t.Fatal(null, calls)
	}
	success := s.step("one", in, "run", run)
	same = append(same, *success.Output)
	failed := s.step("one", in, "run", func() (*string, error) { calls++; return nil, fmt.Errorf("failed") })
	if failed.Attempts != 1 || skipRead(failed, "x") != nil {
		t.Fatal(failed)
	}
	for range 2 {
		v := s.step("one", in, "prior", run)
		if v.Site == success.Site || v.Output.Producer != success.Site || v.Attempts != 0 {
			t.Fatal(v)
		}
		same = append(same, *v.Output)
	}
	for i, out := range same {
		if *out.Value != "same" || out.Kind != []string{"literal", "input", "reader", "operation", "prior", "prior"}[i] {
			t.Fatal(out)
		}
	}
	for _, changed := range []skipInput{{"B", "same"}, {"A", "changed"}} {
		v := s.step("one", changed, "prior", run)
		if v.Output != nil || s.Success == nil || calls != 2 {
			t.Fatal(v)
		}
	}
	// A literal whose payload agrees with the real result cannot become
	// the producer of a later prior-success substitution.
	s.step("one", in, "literal", run)
	if v := s.step("one", in, "prior", run); v.Output.Producer != success.Site {
		t.Fatal(v)
	}
	// One retained success is not a per-key cache.
	s.step("one", skipInput{"B", "same"}, "run", run)
	if v := s.step("one", in, "prior", run); v.Output != nil {
		t.Fatal(v)
	}
	// An operation returning null still supersedes an older successful value.
	n := s.step("one", in, "run", func() (*string, error) { return nil, nil })
	v := s.step("one", in, "prior", run)
	if v.Output.Producer != n.Site || skipRead(v, "wrong").Value != nil {
		t.Fatal(v)
	}
}

// Carry the one real success explicitly. Ordinary v2 does not preserve
// node slots across passes. The second execution runs only pure skips.
func skipRollover(ctx workflow.Context, s skipState) ([]skipVisit, error) {
	run := workflow.GetInfo(ctx).WorkflowExecution.RunID
	in := skipInput{"A", "same"}
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}})
	call := func() (*string, error) {
		var value string
		err := workflow.ExecuteActivity(ctx, "Lookup", s.Visits).Get(ctx, &value)
		return &value, err
	}
	if workflow.GetInfo(ctx).ContinuedExecutionRunID == "" {
		if s.step(run, in, "run", call).Outcome != "succeeded" || s.step(run, in, "run", call).Outcome != "failed" {
			return nil, fmt.Errorf("expected success and failure")
		}
		return nil, workflow.NewContinueAsNewError(ctx, skipRollover, s)
	}
	var out []skipVisit
	for _, action := range []string{"prior", "prior", "null", "absent"} {
		out = append(out, *s.step(run, in, action, call))
	}
	return out, nil
}

func TestSkipRollover(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal")
	}
	tc, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	key := fmt.Sprintf("skip%d", time.Now().UnixNano())
	w := worker.New(tc, key, worker.Options{})
	w.RegisterWorkflow(skipRollover)
	w.RegisterActivityWithOptions(func(_ context.Context, visit int) (string, error) {
		if visit == 1 {
			return "same", nil
		}
		return "", fmt.Errorf("fixture failure")
	}, activity.RegisterOptions{Name: "Lookup"})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	r, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: 30 * time.Second}, skipRollover, skipState{})
	if err != nil {
		t.Fatal(err)
	}
	first := r.GetRunID()
	var got []skipVisit
	if err := r.Get(ctx, &got); err != nil || len(got) != 4 || first == r.GetRunID() {
		t.Fatal(got, err)
	}
	for i, v := range got {
		if v.Site != (skipSite{r.GetRunID(), i + 3}) || v.Attempts != 0 || v.Outcome != "skipped" {
			t.Fatal(v)
		}
		if i < 2 && (v.Output.Producer != (skipSite{first, 1}) || v.Output.Kind != "prior" || *v.Output.Value != "same") {
			t.Fatal(v)
		}
	}
	if got[2].Output.Value != nil || got[3].Output != nil {
		t.Fatal(got)
	}
	for i, id := range []string{first, r.GetRunID()} {
		it := tc.GetWorkflowHistory(ctx, key, id, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		var h historypb.History
		scheduled := 0
		for it.HasNext() {
			e, err := it.Next()
			if err != nil {
				t.Fatal(err)
			}
			h.Events = append(h.Events, e)
			if e.GetActivityTaskScheduledEventAttributes() != nil {
				scheduled++
			}
		}
		if scheduled != []int{2, 0}[i] {
			t.Fatal(scheduled)
		}
		trace := &replayTrace{}
		rp, err := worker.NewWorkflowReplayerWithOptions(worker.WorkflowReplayerOptions{Interceptors: []interceptor.WorkerInterceptor{trace}})
		if err != nil {
			t.Fatal(err)
		}
		rp.RegisterWorkflow(skipRollover)
		if err := rp.ReplayWorkflowHistoryWithOptions(nil, &h, worker.ReplayWorkflowHistoryOptions{OriginalExecution: workflow.Execution{ID: key, RunID: id}}); err != nil {
			t.Fatal(err)
		}
		if i == 1 && !reflect.DeepEqual(got, trace.result) {
			t.Fatal(got, trace.result)
		}
		t.Logf("run %d schedules=%d replayed", i+1, scheduled)
	}
}
