package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	enum "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

func raceRegistry() ir.Registry {
	var r ir.Registry
	ts := ir.Types{"Reply": {Record: ir.Fields{"name": "string"}}}
	for _, name := range []string{"StartA", "StartB", "ReadNext", "StopA", "StopB"} {
		if _, err := r.Register(name, ir.Contract{Version: 1, Effect: ir.ExternalEffect, Types: ts, Input: "Reply", Output: "Reply", InfraAttempts: 1, TimeoutSeconds: 15}); err != nil {
			panic(err)
		}
	}
	return r
}

func raceReply(name string) ir.Value {
	return ir.Value{Tag: "Reply", Data: map[string]any{"name": name}}
}

func raceGraph(t *testing.T, mode string) RunV2 {
	t.Helper()
	raw, err := os.ReadFile("testdata/race/" + mode + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ir.Compile(raw, raceRegistry()); err != nil {
		t.Fatal(err)
	}
	return RunV2{Definition: raw, Input: raceReply("")}
}

func TestFirstSuccessDelivery(t *testing.T) {
	raceGraph(t, "expanded")
	p, err := ir.Compile(raceGraph(t, "primitive").Definition, raceRegistry())
	if err != nil {
		t.Fatal(err)
	}
	state, err := p.Start(raceReply(""), "race", 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Current(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, firstFailed := range []bool{false, true} {
		g, err := p.Group(c)
		if err != nil {
			t.Fatal(err)
		}
		var results []string
		for i, id := range []string{"A", "A", "B"} {
			out, done, err := g.Complete(id, raceReply(id), i == 0 && firstFailed)
			if err != nil {
				t.Fatal(err)
			}
			if done {
				results = append(results, out.Data["name"].(string))
			}
		}
		want := "A"
		if firstFailed {
			want = "B"
		}
		if !slices.Equal(results, []string{want}) {
			t.Fatal(results)
		}
	}
}

// Use a private worker queue. The script activities are replaced by an
// external service so a late effect is possible without granting scripts I/O.
func TestRaceBoundary(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal")
	}
	tc, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	for _, mode := range []string{"primitive", "expanded"} {
		for _, first := range []string{"A", "B"} {
			t.Run(mode+first, func(t *testing.T) {
				runBoundary(t, tc, mode, first)
			})
		}
	}
}

func runBoundary(t *testing.T, tc client.Client, mode, first string) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	last := "B"
	if first == "B" {
		last = "A"
	}
	r := raceGraph(t, mode)
	r.ID = fmt.Sprintf("race-%s-%d", mode, time.Now().UnixNano())
	type task struct {
		id         string
		token      []byte
		activityID string
	}
	started := make(chan task, 2)
	inbox := make(chan ir.Value, 3)
	stops := make(chan string, 2)
	w := worker.New(tc, r.ID, worker.Options{})
	defer func() { cancel(); w.Stop() }()
	parent := func(ctx workflow.Context, r RunV2) (ir.Value, error) {
		return Operations{contracts: raceRegistry()}.InterpretV2(ctx, r)
	}
	w.RegisterWorkflowWithOptions(parent, workflow.RegisterOptions{Name: "InterpretV2"})
	w.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
	w.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
	w.RegisterActivityWithOptions(func(ctx context.Context, _ string, c ir.Call) (question.Result, error) {
		out := question.Result{Value: c.Input}
		switch c.Activity {
		case "", "StartA", "StartB":
			info := activity.GetInfo(ctx)
			started <- task{c.ID, slices.Clone(info.TaskToken), info.ActivityID}
			if c.Kind == "script" {
				return out, activity.ErrResultPending
			}
		case "ReadNext":
			select {
			case out.Value = <-inbox:
			case <-ctx.Done():
				return out, ctx.Err()
			}
		case "StopA", "StopB":
			stops <- c.Activity[4:]
		default:
			return out, fmt.Errorf("unexpected call %s", c.Activity)
		}
		return out, nil
	}, activity.RegisterOptions{Name: "InvokeV2"})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	run, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: r.ID, TaskQueue: r.ID, WorkflowExecutionTimeout: 30 * time.Second}, "InterpretV2", r)
	if err != nil {
		t.Fatal(err)
	}
	tasks := map[string]task{}
	for len(tasks) < 2 {
		select {
		case job := <-started:
			tasks[job.id] = job
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	deliver := func(id string, late bool) {
		if mode == "expanded" {
			inbox <- raceReply(id)
			return
		}
		err := tc.CompleteActivity(ctx, tasks[id].token, question.Result{Value: raceReply(id)}, nil)
		var missing *serviceerror.NotFound
		if late && !errors.As(err, &missing) || !late && err != nil {
			t.Fatalf("delivery %s late=%t: %v", id, late, err)
		}
	}
	deliver(first, false)
	deliver(first, true)
	var got ir.Value
	if err = run.Get(ctx, &got); err != nil || got.Data["name"] != first {
		t.Fatal(got, err)
	}
	h := &historypb.History{}
	it := tc.GetWorkflowHistory(ctx, r.ID, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
	var lateID int64
	var canceled []string
	for it.HasNext() {
		e, err := it.Next()
		if err != nil {
			t.Fatal(err)
		}
		h.Events = append(h.Events, e)
		if s := e.GetActivityTaskScheduledEventAttributes(); s != nil && s.ActivityId == tasks[last].activityID {
			lateID = e.EventId
		}
		if req := e.GetActivityTaskCancelRequestedEventAttributes(); req != nil {
			if lateID == 0 || req.ScheduledEventId != lateID {
				t.Fatal("wrong cancellation target")
			}
			canceled = append(canceled, last)
		}
	}
	if mode == "expanded" {
		if len(canceled) != 0 || len(stops) != 1 {
			t.Fatal("expected one explicit stop")
		}
		canceled = append(canceled, <-stops)
	}
	if !slices.Equal(canceled, []string{last}) {
		t.Fatal(canceled)
	}
	// Hold the external commit until cancellation was requested and the
	// caller has returned. The external process can ignore either stop.
	path := filepath.Join(t.TempDir(), "writes")
	if err = os.WriteFile(path, []byte(last), 0600); err != nil {
		t.Fatal(err)
	}
	deliver(last, true)
	writes, err := os.ReadFile(path)
	if err != nil || string(writes) != last {
		t.Fatal(string(writes), err)
	}
	var unread []string
	for len(inbox) > 0 {
		unread = append(unread, (<-inbox).Data["name"].(string))
	}
	if mode == "expanded" && !slices.Equal(unread, []string{first, last}) {
		t.Fatal(unread)
	}
	trace, err := replay(t, h, parent)
	if err != nil {
		t.Fatal(err)
	}
	checkReplay(t, h, trace)
	t.Logf("winner=%s stop=%v external write=%s unread=%v history=%d", first, canceled, writes, unread, len(h.Events))
}
