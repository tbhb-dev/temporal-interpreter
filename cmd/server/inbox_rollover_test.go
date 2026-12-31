package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// Isolate wake recovery from approval validation. One row counts the
// durable local effect and its receipt in the same commit.
func TestInboxRollover(t *testing.T) {
	for _, mode := range []string{"drained", "buffered", "missing", "lost-result", "blind-retry"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			ctx := l.ctx
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			l.exec("CREATE TABLE commands(id text PRIMARY KEY, applied int DEFAULT 0)")
			l.exec("INSERT INTO commands(id) VALUES ('yes')")
			var deliveries atomic.Int32
			apply := func(ctx context.Context, id string) (string, error) {
				deliveries.Add(1)
				query := "UPDATE commands SET applied=applied+1 WHERE id=$1"
				if mode != "blind-retry" {
					query += " AND applied=0"
				}
				if _, err := l.DB.ExecContext(ctx, query, id); err != nil {
					return "", err
				}
				if (mode == "lost-result" || mode == "blind-retry") && activity.GetInfo(ctx).Attempt == 1 {
					return "", errors.New("result lost after commit")
				}
				return "applied", nil
			}
			run, err := l.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: l.queue, TaskQueue: l.queue, WorkflowExecutionTimeout: 45 * time.Second}, inboxWait)
			must(err)
			wake := func(id string) { must(l.temporal.SignalWorkflow(ctx, l.queue, "", "wake", id)) }
			// Queue both events before the first workflow task.
			if mode == "drained" {
				wake("yes")
			}
			wake("roll")
			if mode != "drained" && mode != "missing" {
				wake("yes")
			}
			w := worker.New(l.temporal, l.queue, worker.Options{})
			w.RegisterWorkflow(inboxWait)
			w.RegisterActivityWithOptions(apply, activity.RegisterOptions{Name: "apply"})
			must(w.Start())
			defer w.Stop()
			waitForTimer(t, ctx, l.temporal, l.queue, run.GetRunID(), enum.EVENT_TYPE_WORKFLOW_EXECUTION_CONTINUED_AS_NEW)
			it := l.temporal.GetWorkflowHistory(ctx, l.queue, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			signals, scheduled := 0, 0
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				if e.GetWorkflowExecutionSignaledEventAttributes() != nil {
					signals++
				}
				if e.GetActivityTaskScheduledEventAttributes() != nil {
					scheduled++
				}
			}
			wantSignals, wantScheduled := 2, 0
			if mode == "missing" {
				wantSignals = 1
			}
			if mode == "drained" {
				wantScheduled = 1
			}
			if signals != wantSignals || scheduled != wantScheduled {
				t.Fatal(signals, scheduled)
			}
			var pending string
			must(l.DB.QueryRowContext(ctx, "SELECT coalesce(max(id),'') FROM commands WHERE applied=0").Scan(&pending))
			if (pending == "") != (mode == "drained") {
				t.Fatal("wrong recovery set", pending)
			}
			if pending != "" {
				wake(pending)
			}
			wake("finish")
			var result string
			must(run.Get(ctx, &result))
			var effects int
			must(l.DB.QueryRowContext(ctx, "SELECT applied FROM commands WHERE id='yes'").Scan(&effects))
			attempts := int(deliveries.Load())
			wantAttempts, wantEffects := 1, 1
			if mode == "blind-retry" || mode == "lost-result" {
				wantAttempts = 2
			}
			if mode == "blind-retry" {
				wantEffects = 2
			}
			if attempts != wantAttempts || effects != wantEffects {
				t.Fatal(attempts, effects)
			}
			t.Logf("old signals=%d old scheduled=%d pending=%q attempts=%d effects=%d", signals, scheduled, pending, attempts, effects)
		})
	}
}
