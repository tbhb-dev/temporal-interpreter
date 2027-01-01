package main

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	common "go.temporal.io/api/common/v1"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

func TestPartitionReset(t *testing.T) {
	for _, mode := range []string{"stable", "changed", "retained", "leaf", "leaf-active", "both"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := l.queue
			job := scorePartition(t, l, id)
			w := worker.New(l.temporal, id, worker.Options{})
			w.RegisterWorkflow(runtime.Partition)
			w.RegisterActivity(l.RecordPartition)
			resetLeaf := mode == "leaf" || mode == "leaf-active" || mode == "both"
			entered, release := make(chan struct{}), make(chan struct{})
			var leaves, reducers atomic.Int32
			w.RegisterActivityWithOptions(func(ctx context.Context, c ir.Child, v ir.Value) (hierarchy.Attempt, error) {
				a, err := hierarchy.Eval(ctx, c, v)
				if activity.GetInfo(ctx).WorkflowExecution.ID == id {
					if reducers.Add(1) == 1 && mode == "leaf-active" {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return hierarchy.Attempt{}, ctx.Err()
						}
					}
				} else if leaves.Add(1) > 1 && mode != "stable" && err == nil && a.Output != nil {
					// A deliberately different Activity response under the same pinned graph.
					a.Output.Data["total"] = 8
				}
				return a, err
			}, activity.RegisterOptions{Name: "Eval"})
			must(w.Start())
			defer w.Stop()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			first, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, runtime.Partition, job)
			must(err)
			var original hierarchy.Result
			if mode == "leaf-active" {
				select {
				case <-entered:
				case <-l.ctx.Done():
					t.Fatal(l.ctx.Err())
				}
			} else {
				must(first.Get(l.ctx, &original))
				if original.Value.Data["total"] != float64(7) {
					t.Fatal(original)
				}
			}
			it := l.temporal.GetWorkflowHistory(l.ctx, id, first.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var start, reduce int64
			var leaf *common.WorkflowExecution
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				if a := e.GetStartChildWorkflowExecutionInitiatedEventAttributes(); a != nil {
					start = a.WorkflowTaskCompletedEventId
				}
				if a := e.GetChildWorkflowExecutionCompletedEventAttributes(); a != nil {
					leaf = a.WorkflowExecution
				}
				if a := e.GetActivityTaskScheduledEventAttributes(); a != nil && a.ActivityType.Name == "Eval" {
					reduce = a.WorkflowTaskCompletedEventId
				}
			}
			if leaf == nil || start == 0 || reduce <= start {
				t.Fatal(leaf, start, reduce)
			}
			reset := func(target *common.WorkflowExecution, point int64) string {
				t.Helper()
				next, err := l.temporal.ResetWorkflowExecution(l.ctx, &workflowservice.ResetWorkflowExecutionRequest{
					Namespace: "default", WorkflowExecution: target, WorkflowTaskFinishEventId: point, RequestId: target.WorkflowId + "-reset", Reason: "disposable partition reset",
				})
				must(err)
				if next.RunId == "" || next.RunId == target.RunId {
					t.Fatal(next)
				}
				must(l.temporal.GetWorkflow(l.ctx, target.WorkflowId, next.RunId).Get(l.ctx, nil))
				return next.RunId
			}
			parent := first.GetRunID()
			if resetLeaf {
				var point int64
				history := l.temporal.GetWorkflowHistory(l.ctx, leaf.WorkflowId, leaf.RunId, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
				for history.HasNext() {
					e, err := history.Next()
					must(err)
					if a := e.GetActivityTaskScheduledEventAttributes(); a != nil && a.ActivityType.Name == "Eval" {
						point = a.WorkflowTaskCompletedEventId
					}
				}
				if point == 0 {
					t.Fatal("missing leaf Eval")
				}
				reset(leaf, point)
				close(release)
			}
			wantReductions := int32(1)
			if !resetLeaf || mode == "both" {
				point := start
				if mode == "retained" || mode == "both" {
					point = reduce
				}
				parent = reset(&common.WorkflowExecution{WorkflowId: id, RunId: parent}, point)
				wantReductions = 2
			}
			total := func(id, run string) float64 {
				t.Helper()
				var result hierarchy.Result
				must(l.temporal.GetWorkflow(l.ctx, id, run).Get(l.ctx, &result))
				return result.Value.Data["total"].(float64)
			}
			parentTotal := total(id, parent)
			d, err := l.temporal.DescribeWorkflowExecution(l.ctx, leaf.WorkflowId, "")
			must(err)
			latest := d.WorkflowExecutionInfo.Execution.RunId
			leafTotal := total(leaf.WorkflowId, latest)
			history := l.temporal.GetWorkflowHistory(l.ctx, id, parent, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var consumed []string
			for history.HasNext() {
				e, err := history.Next()
				must(err)
				if a := e.GetChildWorkflowExecutionCompletedEventAttributes(); a != nil {
					consumed = append(consumed, a.WorkflowExecution.RunId)
				}
			}
			wantLeaf, wantParent := 7., 7.
			if mode == "changed" || resetLeaf {
				wantLeaf = 8
			}
			if mode == "changed" {
				wantParent = 8
			}
			calls := int32(2)
			if mode == "retained" {
				calls = 1
			}
			t.Logf("leaf calls=%d reductions=%d parent=%v latest=%v", leaves.Load(), reducers.Load(), parentTotal, leafTotal)
			if leafTotal != wantLeaf || parentTotal != wantParent || leaves.Load() != calls || reducers.Load() != wantReductions || (latest == leaf.RunId) != (mode == "retained") {
				t.Fatal(leafTotal, parentTotal)
			}
			expected := latest
			if resetLeaf {
				expected = leaf.RunId
			}
			if len(consumed) != 1 || consumed[0] != expected {
				t.Fatal(consumed, expected)
			}
			for path, run := range map[string]string{"0": first.GetRunID(), "0.0": leaf.RunId} {
				var raw []byte
				must(l.DB.QueryRowContext(l.ctx, "SELECT record FROM partitions WHERE run_id=$1 AND path=$2", id, path).Scan(&raw))
				var r hierarchy.Record
				must(json.Unmarshal(raw, &r))
				if r.Status != "completed" || r.Run != run || r.Result == nil || r.Result.Value.Data["total"] != float64(7) {
					t.Fatal(r)
				}
			}
		})
	}
}
