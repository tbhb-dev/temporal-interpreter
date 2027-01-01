package main

import (
	"context"
	"strings"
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

func TestActivePartitionReset(t *testing.T) {
	for _, mode := range []string{"before", "attached"} {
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
			entered, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			w.RegisterActivityWithOptions(func(ctx context.Context, c ir.Child, v ir.Value) (hierarchy.Attempt, error) {
				if activity.GetInfo(ctx).WorkflowExecution.ID != id && calls.Add(1) == 1 {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return hierarchy.Attempt{}, ctx.Err()
					}
				}
				return hierarchy.Eval(ctx, c, v)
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
			select {
			case <-entered:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			// Wait for the parent's task acknowledging ChildWorkflowExecutionStarted.
			var leaf *common.WorkflowExecution
			var start, attached int64
			ctx, cancel := context.WithTimeout(l.ctx, 6*time.Second)
			defer cancel()
			for attached == 0 {
				it := l.temporal.GetWorkflowHistory(ctx, id, first.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
				leaf = nil
				for it.HasNext() {
					e, err := it.Next()
					must(err)
					if a := e.GetStartChildWorkflowExecutionInitiatedEventAttributes(); a != nil {
						start = a.WorkflowTaskCompletedEventId
					}
					if a := e.GetChildWorkflowExecutionStartedEventAttributes(); a != nil {
						leaf = a.WorkflowExecution
					}
					if leaf != nil && e.GetWorkflowTaskCompletedEventAttributes() != nil {
						attached = e.EventId
					}
				}
				if attached == 0 {
					time.Sleep(25 * time.Millisecond)
				}
			}
			if start == 0 || attached <= start {
				t.Fatal(start, attached)
			}
			point := start
			if mode == "attached" {
				point = attached
			}
			next, err := l.temporal.ResetWorkflowExecution(l.ctx, &workflowservice.ResetWorkflowExecutionRequest{
				Namespace: "default", WorkflowExecution: &common.WorkflowExecution{WorkflowId: id, RunId: first.GetRunID()}, WorkflowTaskFinishEventId: point, RequestId: id + "-reset", Reason: "disposable in-flight partition",
			})
			must(err)
			if next.RunId == "" || next.RunId == first.GetRunID() {
				t.Fatal(next)
			}
			orig, err := l.temporal.DescribeWorkflowExecution(l.ctx, id, first.GetRunID())
			must(err)
			if orig.WorkflowExecutionInfo.Status != enum.WORKFLOW_EXECUTION_STATUS_TERMINATED {
				t.Fatal(orig.WorkflowExecutionInfo.Status)
			}
			var result hierarchy.Result
			parent := l.temporal.GetWorkflow(l.ctx, id, next.RunId)
			if mode == "before" {
				err = parent.Get(l.ctx, &result)
				if err == nil || !strings.Contains(err.Error(), "ChildWorkflowExecutionAlreadyStartedError") {
					t.Fatal(err, result)
				}
			}
			blocked, err := l.temporal.DescribeWorkflowExecution(l.ctx, leaf.WorkflowId, leaf.RunId)
			must(err)
			if blocked.WorkflowExecutionInfo.Status != enum.WORKFLOW_EXECUTION_STATUS_RUNNING {
				t.Fatal(blocked.WorkflowExecutionInfo.Status)
			}
			if mode == "before" {
				var status string
				must(l.DB.QueryRowContext(l.ctx, "SELECT record->>'status' FROM partitions WHERE run_id=$1 AND path='0.0'", id).Scan(&status))
				if status != "running" {
					t.Fatal(status)
				}
			}
			close(release)
			if mode == "attached" {
				must(parent.Get(l.ctx, &result))
				if result.Value.Data["total"] != float64(7) {
					t.Fatal(result)
				}
			}
			must(l.temporal.GetWorkflow(l.ctx, leaf.WorkflowId, leaf.RunId).Get(l.ctx, nil))
			old, oldErr := l.temporal.DescribeWorkflowExecution(l.ctx, leaf.WorkflowId, leaf.RunId)
			must(oldErr)
			latest, latestErr := l.temporal.DescribeWorkflowExecution(l.ctx, leaf.WorkflowId, "")
			must(latestErr)
			var rootState, leafState, rootRun, leafRun string
			must(l.DB.QueryRowContext(l.ctx, `SELECT r.record->>'status',c.record->>'status',r.record->>'run',c.record->>'run'
 FROM partitions r JOIN partitions c USING(run_id) WHERE r.run_id=$1 AND r.path='0' AND c.path='0.0'`, id).Scan(&rootState, &leafState, &rootRun, &leafRun))
			want := "completed"
			if mode == "before" {
				want = "failed"
			}
			t.Logf("root=%s leaf=%s evaluations=%d", rootState, leafState, calls.Load())
			if rootState != want || leafState != "completed" || rootRun != next.RunId || leafRun != leaf.RunId {
				t.Fatal(rootState, leafState, rootRun, leafRun)
			}
			if calls.Load() != 1 || old.WorkflowExecutionInfo.Status != enum.WORKFLOW_EXECUTION_STATUS_COMPLETED || latest.WorkflowExecutionInfo.Execution.RunId != leaf.RunId {
				t.Fatal(calls.Load(), old.WorkflowExecutionInfo.Status, latest.WorkflowExecutionInfo.Execution)
			}

		})
	}
}
