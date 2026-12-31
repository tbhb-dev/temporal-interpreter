package main

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

var waitCategory = temporal.NewSearchAttributeKeyKeyword("FixtureWait")
var executionKind = temporal.NewSearchAttributeKeyKeyword("FixtureKind")

func visibleApproval(ctx workflow.Context, state approvalWait, clearWait, mutate bool) error {
	if err := workflow.SetQueryHandler(ctx, "wait", func() (approvalWait, error) { return state, nil }); err != nil {
		return err
	}
	if err := workflow.SetUpdateHandler(ctx, "approve", func(ctx workflow.Context, c approvalCommand) (string, error) {
		result := state.decide(c)
		if result == "applied" && clearWait {
			return result, workflow.UpsertTypedSearchAttributes(ctx, waitCategory.ValueUnset())
		}
		return result, nil
	}); err != nil {
		return err
	}
	var action string
	workflow.GetSignalChannel(ctx, "control").Receive(ctx, &action)
	if err := workflow.Await(ctx, func() bool { return workflow.AllHandlersFinished(ctx) }); err != nil {
		return err
	}
	if action == "roll" {
		next := state
		next.Generation++
		next.Digest = "B"
		if mutate {
			state = next
		}
		return workflow.NewContinueAsNewError(ctx, visibleApproval, next, clearWait, mutate)
	}
	return nil
}

func TestWaitVisibility(t *testing.T) {
	if os.Getenv("VISIBILITY_INTEGRATION") != "1" {
		t.Skip("starts isolated Temporal CLI server")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	path, err := exec.LookPath("temporal")
	must(err)
	attrs := temporal.NewSearchAttributes(executionKind.ValueSet("release"), waitCategory.ValueSet("approval"))
	server, err := testsuite.StartDevServer(ctx, testsuite.DevServerOptions{ExistingPath: path, SearchAttributes: attrs})
	must(err)
	defer func() { must(server.Stop()) }()
	c := server.Client()
	defer c.Close()
	for _, id := range []string{"retained", "cleared", "mutated"} {
		t.Run(id, func(t *testing.T) {
			w := worker.New(c, id, worker.Options{})
			w.RegisterWorkflow(visibleApproval)
			run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute, TypedSearchAttributes: attrs}, visibleApproval, approvalWait{Invocation: "publish", Generation: 1, Digest: "A"}, id != "retained", id == "mutated")
			if err != nil {
				t.Fatal(err)
			}
			old := run.GetRunID()
			list := func(where string, count int) string {
				t.Helper()
				deadline, stop := context.WithTimeout(ctx, 5*time.Second)
				defer stop()
				for {
					rows, err := c.ListWorkflow(deadline, &workflowservice.ListWorkflowExecutionsRequest{Namespace: "default", Query: "WorkflowId = '" + id + "' AND FixtureKind = 'release' AND " + where})
					if err != nil {
						t.Fatal(err)
					}
					if len(rows.Executions) == count {
						if count == 0 {
							return ""
						}
						return rows.Executions[0].Execution.RunId
					}
					select {
					case <-deadline.Done():
						t.Fatalf("%s rows=%d want %d", where, len(rows.Executions), count)
					case <-time.After(30 * time.Millisecond):
					}
				}
			}
			const active = "ExecutionStatus = 'Running' AND FixtureWait = 'approval'"
			if list(active, 1) != old {
				t.Fatal("missing initial wait")
			}
			offline, stop := context.WithTimeout(ctx, 300*time.Millisecond)
			_, err = c.QueryWorkflow(offline, id, old, "wait")
			timedOut := offline.Err() == context.DeadlineExceeded
			stop()
			if err == nil || !timedOut {
				t.Fatal("expected query timeout without worker", err)
			}
			t.Log("before worker", err)
			if err := w.Start(); err != nil {
				t.Fatal(err)
			}
			defer w.Stop()
			if err := c.SignalWorkflow(ctx, id, old, "control", "roll"); err != nil {
				t.Fatal(err)
			}
			list("FixtureWait = 'approval'", 2)
			next := list(active, 1)
			if next == old {
				t.Fatal("expected a new run")
			}
			query := func(runID string) approvalWait {
				v, err := c.QueryWorkflow(ctx, id, runID, "wait")
				if err != nil {
					t.Fatal(err)
				}
				var got approvalWait
				if err := v.Get(&got); err != nil {
					t.Fatal(err)
				}
				return got
			}
			pinned, current := query(old), query("")
			t.Logf("pinned=%+v current=%+v", pinned, current)
			wantOld := "A"
			if id == "mutated" {
				wantOld = "B"
			}
			if pinned.Digest != wantOld || current.Digest != "B" {
				t.Fatal("wrong run")
			}
			send := func(cmd approvalCommand, want string) {
				h, err := c.UpdateWorkflow(ctx, client.UpdateWorkflowOptions{WorkflowID: id, RunID: next, UpdateName: "approve", UpdateID: cmd.ID, Args: []any{cmd}, WaitForStage: client.WorkflowUpdateStageCompleted})
				if err != nil {
					t.Fatal(err)
				}
				var got string
				if err := h.Get(ctx, &got); err != nil || got != want {
					t.Fatal(got, err)
				}
			}
			send(approvalCommand{"old", "publish", "A", 1, 10}, "stale")
			if query("").Applied != nil {
				t.Fatal("stale applied")
			}
			send(approvalCommand{"new", "publish", "B", 2, 10}, "applied")
			if q := query(""); q.Applied == nil || q.Applied.ID != "new" {
				t.Fatal(q)
			}
			if query(old).Applied != nil {
				t.Fatal("old run acquired new receipt")
			}
			if id != "retained" {
				if list("ExecutionStatus = 'Running' AND FixtureWait IS NULL", 1) != next {
					t.Fatal("wrong running row")
				}
				list(active, 0)
			} else {
				list(active, 1)
			}
			if err := c.SignalWorkflow(ctx, id, next, "control", "finish"); err != nil {
				t.Fatal(err)
			}
			if err := run.Get(ctx, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}
