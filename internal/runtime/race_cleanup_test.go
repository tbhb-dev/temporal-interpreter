package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

type cleanupState struct {
	Winner, Loser string
	Rejected      int
}

// Replay the A-wins schedule from TestRaceBoundary with a stronger stop.
// The workspace manager alone is assumed to know when the writer has exited.
func cleanupProbe(ctx workflow.Context, mode string) (cleanupState, error) {
	var state cleanupState
	if err := workflow.SetQueryHandler(ctx, "state", func() (cleanupState, error) { return state, nil }); err != nil {
		return state, err
	}
	opts := workflow.ActivityOptions{StartToCloseTimeout: 20 * time.Second, WaitForCancellation: true, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}}
	a := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, opts), "check", "A")
	if mode == "queued" {
		opts.TaskQueue = workflow.GetInfo(ctx).TaskQueueName + "-unpolled"
	}
	bctx, cancel := workflow.WithCancel(ctx)
	b := workflow.ExecuteActivity(workflow.WithActivityOptions(bctx, opts), "check", "B")
	if err := a.Get(ctx, &state.Winner); err != nil {
		return state, err
	}
	cancel()
	state.Loser = "requested"
	var late string
	err := b.Get(ctx, &late)
	switch {
	case temporal.IsCanceledError(err):
		state.Loser = "canceled"
	case err == nil:
		state.Loser = "completed-" + late
	default:
		return state, err
	}
	if mode == "guarded" {
		releases := workflow.GetSignalChannel(ctx, "released")
		for {
			var lease string
			releases.Receive(ctx, &lease)
			if lease == workflow.GetInfo(ctx).WorkflowExecution.RunID+"/B" {
				break
			}
			state.Rejected++
		}
	}
	return state, nil
}

func TestRaceCleanup(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal")
	}
	tc, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	for _, mode := range []string{"queued", "ack", "late", "guarded"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			key := fmt.Sprintf("cleanup-%d", time.Now().UnixNano())
			w := worker.New(tc, key, worker.Options{})
			w.RegisterWorkflow(cleanupProbe)
			type task struct {
				name  string
				token []byte
			}
			started := make(chan task, 2)
			w.RegisterActivityWithOptions(func(ctx context.Context, name string) (string, error) {
				started <- task{name, slices.Clone(activity.GetInfo(ctx).TaskToken)}
				return "", activity.ErrResultPending
			}, activity.RegisterOptions{Name: "check"})
			must(w.Start())
			defer w.Stop()
			run, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: 30 * time.Second}, cleanupProbe, mode)
			must(err)
			tokens := map[string][]byte{}
			for tokens["A"] == nil || (mode != "queued" && tokens["B"] == nil) {
				select {
				case job := <-started:
					tokens[job.name] = job.token
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			must(tc.CompleteActivity(ctx, tokens["A"], "A", nil))
			await := func(want cleanupState) {
				t.Helper()
				for {
					value, err := tc.QueryWorkflow(ctx, key, run.GetRunID(), "state")
					must(err)
					var got cleanupState
					must(value.Get(&got))
					if got == want {
						return
					}
					select {
					case <-ctx.Done():
						t.Fatalf("last state %+v want %+v", got, want)
					case <-time.After(20 * time.Millisecond):
					}
				}
			}
			want := cleanupState{Winner: "A", Loser: "canceled"}
			if mode != "queued" {
				await(cleanupState{Winner: "A", Loser: "requested"})
				if mode == "late" {
					must(tc.CompleteActivity(ctx, tokens["B"], "B", nil))
					want.Loser = "completed-B"
				} else {
					must(tc.CompleteActivity(ctx, tokens["B"], nil, temporal.NewCanceledError()))
				}
			}
			path := filepath.Join(t.TempDir(), "workspace")
			write := func(owner string) { must(os.WriteFile(path, []byte(owner), 0600)) }
			if mode == "guarded" {
				release := func(lease string) { must(tc.SignalWorkflow(ctx, key, run.GetRunID(), "released", lease)) }
				release("previous-run/B")
				want.Rejected++
				await(want)
				desc, err := tc.DescribeWorkflowExecution(ctx, key, run.GetRunID())
				must(err)
				if desc.WorkflowExecutionInfo.Status != enum.WORKFLOW_EXECUTION_STATUS_RUNNING {
					t.Fatal("premature reuse")
				}
				write("B")
				release(run.GetRunID() + "/B")
			}
			var got cleanupState
			must(run.Get(ctx, &got))
			if got != want {
				t.Fatal(got, want)
			}
			write("successor")
			owner := "successor"
			if mode == "ack" || mode == "late" {
				// An independent subprocess can outlive either activity result.
				write("B")
				owner = "B"
			}
			data, err := os.ReadFile(path)
			must(err)
			if string(data) != owner {
				t.Fatal(string(data))
			}
			it := tc.GetWorkflowHistory(ctx, key, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			starts, requests := 0, 0
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				if e.GetActivityTaskStartedEventAttributes() != nil {
					starts++
				}
				if e.GetActivityTaskCancelRequestedEventAttributes() != nil {
					requests++
				}
			}
			if starts != len(tokens) || requests != 1 {
				t.Fatal(starts, requests)
			}
			t.Logf("starts=%d requests=%d result=%+v last writer=%s", starts, requests, got, data)
		})
	}
}
