package runtime

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/protobuf/proto"
)

// An isolated two-leaf slice of Score tree. Both transports use the same
// mapper and reducer. Keep the children attached so we can compare cleanup.
type contribution struct {
	Path    string
	Attempt int
	Value   ir.Value
}
type comparison struct {
	Total, Stale, Duplicates int
	Missing, Canceled        bool
}

func scorePart(ctx workflow.Context, j hierarchy.Job, mode string) (ir.Value, error) {
	if mode == "cancel" {
		return ir.Value{}, workflow.Sleep(ctx, time.Minute)
	}
	var a hierarchy.Attempt
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second})
	if err := workflow.ExecuteActivity(ctx, hierarchy.Eval, j.Spec.Primary, j.Input).Get(ctx, &a); err != nil {
		return ir.Value{}, err
	}
	if a.Output == nil {
		return ir.Value{}, fmt.Errorf("mapper: %s", a.Error)
	}
	if mode == "future" {
		return *a.Output, nil
	}
	parent := workflow.GetInfo(ctx).ParentWorkflowExecution
	send := func(c contribution) error {
		return workflow.SignalExternalWorkflow(ctx, parent.ID, parent.RunID, "part", c).Get(ctx, nil)
	}
	c := contribution{Path: j.Path, Attempt: 2, Value: *a.Output}
	if j.Path == "0.0" {
		switch mode {
		case "lost":
			return ir.Value{}, nil
		case "noise":
			if err := send(contribution{Path: j.Path, Attempt: 1}); err != nil {
				return ir.Value{}, err
			}
			if err := send(c); err != nil {
				return ir.Value{}, err
			}
		}
	}
	return ir.Value{}, send(c)
}

func compareParts(ctx workflow.Context, j hierarchy.Job, mode string) (comparison, error) {
	var report comparison
	work, cancel := workflow.WithCancel(ctx)
	defer cancel()
	ch := workflow.GetSignalChannel(ctx, "part")
	parts := j.Split()
	futures := make([]workflow.ChildWorkflowFuture, len(parts))
	for i, p := range parts {
		opts := workflow.ChildWorkflowOptions{WorkflowID: j.Root + "/" + p.Path, WaitForCancellation: true, ParentClosePolicy: enum.PARENT_CLOSE_POLICY_TERMINATE}
		futures[i] = workflow.ExecuteChildWorkflow(workflow.WithChildOptions(work, opts), scorePart, p, mode)
	}
	if mode == "cancel" {
		for _, f := range futures {
			if err := f.GetChildWorkflowExecution().Get(ctx, nil); err != nil {
				return report, err
			}
		}
		cancel()
	}
	values := make([]hierarchy.Result, len(parts))
	for i, f := range futures {
		err := f.Get(ctx, &values[i].Value)
		if mode == "cancel" {
			if err == nil {
				return report, fmt.Errorf("child unexpectedly succeeded")
			}
			continue
		}
		if err != nil {
			return report, err
		}
	}
	if mode == "cancel" {
		report.Canceled = true
		return report, nil
	}
	if mode != "future" {
		// A child waits for signal acceptance before closing. Once both have
		// closed, consume the entire buffered set, including trailing duplicates.
		accepted := 0
		for {
			var c contribution
			if !ch.ReceiveAsync(&c) {
				break
			}
			slot := -1
			for i, p := range parts {
				if c.Path == p.Path {
					slot = i
				}
			}
			if slot < 0 || c.Attempt != 2 {
				report.Stale++
				continue
			}
			if values[slot].Value.Tag != "" {
				report.Duplicates++
				continue
			}
			if c.Value.Tag != string(j.Spec.Primary.Output) {
				return report, fmt.Errorf("wrong summary")
			}
			values[slot].Value = c.Value
			accepted++
		}
		if accepted != len(parts) {
			report.Missing = true
			return report, nil
		}
	}
	reducer, input, _ := j.Prepare(values)
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second})
	var a hierarchy.Attempt
	if err := workflow.ExecuteActivity(ctx, hierarchy.Eval, reducer, input).Get(ctx, &a); err != nil {
		return report, err
	}
	if a.Output == nil {
		return report, fmt.Errorf("reducer: %s", a.Error)
	}
	report.Total = int(a.Output.Data["total"].(float64))
	return report, nil
}

func TestContributionTransport(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal")
	}
	var r RunV2
	loadExample(t, "tree", &r.Definition)
	loadExample(t, "tree-input", &r.Input)
	r.Input.Data["items"] = r.Input.Data["items"].([]any)[:6]
	p, err := ir.Compile(r.Definition, ir.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	state, err := p.Start(r.Input, "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Current(state)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 90*time.Second)
	defer stop()
	tc, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	key := fmt.Sprintf("parts%d", time.Now().UnixNano())
	w := worker.New(tc, key, worker.Options{})
	w.RegisterWorkflow(compareParts)
	w.RegisterWorkflow(scorePart)
	w.RegisterActivity(hierarchy.Eval)
	if err = w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	for _, test := range []struct {
		mode string
		want comparison
	}{
		{"future", comparison{Total: 21}}, {"signal", comparison{Total: 21}},
		{"noise", comparison{Total: 21, Stale: 1, Duplicates: 1}},
		{"lost", comparison{Missing: true}}, {"cancel", comparison{Canceled: true}},
	} {
		j, err := hierarchy.Plan(p, c, key+test.mode)
		if err != nil {
			t.Fatal(err)
		}
		run, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: j.Root, TaskQueue: key, WorkflowExecutionTimeout: 35 * time.Second}, compareParts, j, test.mode)
		if err != nil {
			t.Fatal(err)
		}
		var got comparison
		if err = run.Get(ctx, &got); err != nil || got != test.want {
			t.Fatal(test.mode, got, err)
		}
		events := tc.GetWorkflowHistory(ctx, j.Root, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		var n, size, open, peak, canceled int
		var requested time.Time
		var lag time.Duration
		for events.HasNext() {
			event, err := events.Next()
			if err != nil {
				t.Fatal(err)
			}
			n++
			size += proto.Size(event)
			switch event.EventType {
			case enum.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_STARTED:
				open++
				peak = max(peak, open)
			case enum.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_COMPLETED:
				open--
			case enum.EVENT_TYPE_REQUEST_CANCEL_EXTERNAL_WORKFLOW_EXECUTION_INITIATED:
				if requested.IsZero() {
					requested = event.EventTime.AsTime()
				}
			case enum.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_CANCELED:
				canceled++
				open--
				lag = event.EventTime.AsTime().Sub(requested)
			}
		}
		if open != 0 || peak < 1 || test.mode == "cancel" && (requested.IsZero() || canceled != 2) {
			t.Fatal(test.mode, open, peak, canceled)
		}
		t.Logf("%s events=%d bytes=%d peak=%d cancelLag=%s", test.mode, n, size, peak, lag)
	}
}
