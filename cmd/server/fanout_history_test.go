package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"google.golang.org/protobuf/proto"
)

func TestFanoutHistory(t *testing.T) {
	ctx, c := historyServer(t)
	raw, err := os.ReadFile("../../examples/batch.json")
	if err != nil {
		t.Fatal(err)
	}
	var g ir.Graph
	if err := ir.Decode(raw, &g); err != nil {
		t.Fatal(err)
	}
	g.On = nil
	g.Nodes = []ir.Node{g.Nodes[0], {ID: "done", Kind: "end", Input: "Batch"}}
	g.Nodes[0].Routes = []ir.Route{{To: "done"}}
	w := worker.New(c, "fanout", worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterWorkflow(runtime.Scoped)
	w.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
	w.RegisterActivityWithOptions(func(context.Context, runtime.Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
	w.RegisterActivityWithOptions((&runtime.Store{}).InvokeV2, activity.RegisterOptions{Name: "InvokeV2"})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	for _, tc := range []struct {
		name         string
		count, width int
	}{
		{"single", 1, 1}, {"serial", 16, 1}, {"wide", 16, 16}, {"full", 64, 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g.Nodes[0].Concurrency = tc.width
			def, err := json.Marshal(g)
			if err != nil {
				t.Fatal(err)
			}
			items := make([]any, tc.count)
			for i := range items {
				items[i] = map[string]any{"score": i}
			}
			r := runtime.RunV2{ID: tc.name, Definition: def, Input: ir.Value{Tag: "Batch", Data: map[string]any{"items": items}}, PassLimit: 1}
			run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: r.ID, TaskQueue: "fanout", WorkflowExecutionTimeout: time.Minute}, runtime.InterpretV2, r)
			if err != nil {
				t.Fatal(err)
			}
			var result ir.Value
			if err := run.Get(ctx, &result); err != nil {
				t.Fatal(err)
			}
			out := result.Data["items"].([]any)
			if len(out) != len(items) {
				t.Fatal(len(out))
			}
			for i, v := range out {
				if v.(map[string]any)["score"] != float64(2*i) {
					t.Fatal(i, v)
				}
			}
			it := c.GetWorkflowHistory(ctx, r.ID, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var events, flag, starts, late, complete, size, payload int
			for it.HasNext() {
				e, err := it.Next()
				if err != nil {
					t.Fatal(err)
				}
				events++
				size += proto.Size(e)
				if flag == 0 && e.GetWorkflowTaskStartedEventAttributes().GetSuggestContinueAsNew() {
					flag = events
				}
				if a := e.GetStartChildWorkflowExecutionInitiatedEventAttributes(); a != nil {
					starts++
					if flag > 0 {
						late++
					}
					if bytes.Count(a.Input.Payloads[0].Data, def) != 1 {
						t.Fatal("expected one graph copy per child")
					}
					for _, p := range a.Input.Payloads {
						payload += len(p.Data)
					}
				}
				if e.GetChildWorkflowExecutionCompletedEventAttributes() != nil {
					complete++
				}
				if e.GetWorkflowExecutionContinuedAsNewEventAttributes() != nil {
					t.Fatal("rolled inside a pass")
				}
			}
			t.Logf("events=%d first flag=%d later starts=%d definition=%d arguments=%d parent=%d", events, flag, late, starts*len(def), payload, size)
			if starts != tc.count || complete != starts || (flag != 0) != (tc.count > 1) || (tc.count == 64 && late == 0) {
				t.Fatal(starts, complete, flag, late)
			}
		})
	}
}
