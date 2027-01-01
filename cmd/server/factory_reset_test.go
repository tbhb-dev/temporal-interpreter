package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	common "go.temporal.io/api/common/v1"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

// Stop after the real reservation commits, without starting an agent.
func TestFactoryReset(t *testing.T) {
	for _, schedule := range []string{"begin", "build", "bound", "judge-begin", "judge", "late-begin", "late-build", "late-bound", "late-judge"} {
		t.Run(schedule, func(t *testing.T) {
			mode, late := strings.CutPrefix(schedule, "late-")
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := l.queue
			judge := strings.HasPrefix(mode, "judge")
			path, op := "factory", "BuildPatch"
			input := ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}
			if judge {
				path, op = "review", "Judge"
				input = ir.Value{Tag: "Subject", Data: map[string]any{"subject": "fixture", "version": 1, "maker": "builder"}}
			}
			entered, release := make(chan struct{}), make(chan struct{})
			returned := make(chan error, 1)
			var launches atomic.Int32
			var original atomic.Value
			invoke := func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				if c.Activity == op {
					if mode == "bound" && original.Load() != nil {
						c.Token = original.Load().(string)
					}
					task, cancel := context.WithCancel(ctx)
					defer cancel()
					ran := false
					interrupt := func() {
						ran = true
						launches.Add(1)
						original.Store(c.Token)
						if late {
							close(entered)
							select {
							case <-release:
							case <-task.Done():
							}
						} else {
							cancel()
						}
					}
					r, err := review.Execute(task, l.DB, id, c, func(context.Context, review.Record) (review.Reply, error) {
						interrupt()
						return review.Reply{Verdict: "approve"}, task.Err()
					}, func(context.Context, review.Record) (review.Evidence, error) {
						interrupt()
						return review.Evidence{Round: review.Round{Source: "late", Digest: "late", Patch: "late"}}, task.Err()
					})
					if late && ran {
						returned <- err
					}
					if task.Err() != nil {
						return ir.Result{}, temporal.NewNonRetryableApplicationError("fixture interrupted", "Stopped", err)
					}
					return r, err
				}
				return review.Execute(ctx, l.DB, id, c, nil, func(context.Context, review.Record) (review.Evidence, error) {
					return review.Evidence{Title: "fixture issue", Body: "fixture", Attempts: 1}, nil
				})
			}
			run := startReservedTurn(t, l, path, input, invoke, release)
			var state []byte
			if late {
				select {
				case <-entered:
				case <-l.ctx.Done():
					t.Fatal(l.ctx.Err())
				}
			} else if err := run.Get(l.ctx, nil); err == nil || !strings.Contains(err.Error(), "fixture interrupted") {
				t.Fatal(err)
			}
			it := l.temporal.GetWorkflowHistory(l.ctx, id, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var point int64
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				a := e.GetActivityTaskScheduledEventAttributes()
				if a == nil {
					continue
				}
				if strings.HasSuffix(mode, "begin") && a.ActivityType.Name == "BeginV2" {
					point = a.WorkflowTaskCompletedEventId
					break
				}
				if a.ActivityType.Name == "InvokeV2" {
					var key string
					var call ir.Call
					must(converter.GetDefaultDataConverter().FromPayloads(a.Input, &key, &call))
					if call.Activity == op && key == id && call.Token == original.Load() {
						point = a.WorkflowTaskCompletedEventId
						break
					}
				}
			}
			if point == 0 || run.GetRunID() == "" || launches.Load() != 1 {
				t.Fatal(point, launches.Load())
			}
			res, err := l.temporal.ResetWorkflowExecution(l.ctx, &workflowservice.ResetWorkflowExecutionRequest{
				Namespace: "default", WorkflowExecution: &common.WorkflowExecution{WorkflowId: id, RunId: run.GetRunID()}, WorkflowTaskFinishEventId: point, RequestId: id + "-reset", Reason: "disposable interrupted turn",
			})
			must(err)
			if res.RunId == "" || res.RunId == run.GetRunID() {
				t.Fatal(res)
			}
			next := l.temporal.GetWorkflow(l.ctx, id, res.RunId)
			switch mode {
			case "bound", "judge", "judge-begin":
				waitForPhase(t, l.ctx, l.server, id, "sleeping", 0)
				must(l.temporal.CancelWorkflow(l.ctx, id, res.RunId))
				if err := next.Get(l.ctx, nil); !temporal.IsCanceledError(err) {
					t.Fatal(err)
				}
			case "begin":
				var out ir.Value
				must(next.Get(l.ctx, &out))
				if out.Data["stage"] != "Building" || out.Data["ready"] != false {
					t.Fatal(out)
				}
			case "build":
				if err := next.Get(l.ctx, nil); err == nil || !strings.Contains(err.Error(), "factory effect already reserved") {
					t.Fatal(err)
				}
			}
			if late {
				desc, err := l.temporal.DescribeWorkflowExecution(l.ctx, id, run.GetRunID())
				must(err)
				if desc.WorkflowExecutionInfo.Status != enum.WORKFLOW_EXECUTION_STATUS_TERMINATED {
					t.Fatal(desc.WorkflowExecutionInfo.Status)
				}
				close(release)
				select {
				case err := <-returned:
					must(err)
				case <-l.ctx.Done():
					t.Fatal(l.ctx.Err())
				}
			}
			must(l.DB.QueryRowContext(l.ctx, "SELECT state FROM reviews WHERE run_id=$1", id).Scan(&state))
			var final review.Record
			must(json.Unmarshal(state, &final))
			if judge {
				t.Logf("launches=%d stage=%s pending=%t question=%t", launches.Load(), final.Stage, final.PendingJudge != "", final.Question != "")
				if launches.Load() != 1 || final.PendingJudge != original.Load() || final.Stage != "Asking" || final.Counted || final.Question == "" || final.Reviewer != "operator" {
					t.Fatal(final)
				}
				return
			}
			t.Logf("launches=%d stage=%s pending=%t question=%t", launches.Load(), final.Stage, final.Factory.Pending != "", final.Question != "")
			if late && mode != "bound" {
				if launches.Load() != 1 || final.Stage != "Testing" || final.Factory.Pending != "" || len(final.Factory.Rounds) != 1 || final.Factory.Latest().Patch != "late" {
					t.Fatal(final)
				}
				return
			}
			if launches.Load() != 1 || len(final.Factory.Rounds) != 0 {
				t.Fatal(final)
			}
			if mode == "bound" {
				if final.Stage != "Asking" || final.Factory.Pending != "" || final.Question == "" {
					t.Fatal(final)
				}
			} else if final.Stage != "Building" || final.Factory.Pending != original.Load() || final.Question != "" {
				t.Fatal(final)
			}
		})
	}
}

func startReservedTurn(t *testing.T, l *lab, path string, input ir.Value, invoke func(context.Context, string, ir.Call) (ir.Result, error), release chan struct{}) client.WorkflowRun {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	id := l.queue
	raw, err := os.ReadFile("../../examples/" + path + ".json")
	must(err)
	rev, err := l.saveRaw(l.ctx, raw)
	must(err)
	record, err := review.New(input, "fixture")
	must(err)
	state, err := json.Marshal(record)
	must(err)
	data, err := json.Marshal(input)
	must(err)
	l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, data)
	l.exec("INSERT INTO reviews(run_id,state) VALUES($1,$2)", id, state)
	w := worker.New(l.temporal, id, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(l.BeginV2)
	w.RegisterActivity(l.Record)
	w.RegisterActivityWithOptions(invoke, activity.RegisterOptions{Name: "InvokeV2"})
	must(w.Start())
	t.Cleanup(w.Stop)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, runtime.InterpretV2, runtime.RunV2{ID: id, Definition: raw, Input: input})
	must(err)
	return run
}
