//go:build integration

package eventmodel

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// Only the workflow worker is replaced. Hold both activities in a separate
// worker so A can finish after B becomes current, even across the restart.
func TestRestartWhileAgentRuns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	c, err := client.Dial(client.Options{HostPort: "127.0.0.1:7233"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id := "pull-experiment-" + uuid.NewString()
	t.Log("isolated workflow and queue", id)
	started := make(chan snapshot, 2)
	release := map[snapshot]chan struct{}{first: make(chan struct{}), second: make(chan struct{})}
	activities := worker.New(c, id, worker.Options{DisableWorkflowWorker: true})
	activities.RegisterActivityWithOptions(func(ac context.Context, s snapshot) (snapshot, error) {
		select {
		case started <- s:
		case <-ac.Done():
			return s, ac.Err()
		}
		select {
		case <-release[s]:
			return s, nil
		case <-ac.Done():
			return s, ac.Err()
		}
	}, activity.RegisterOptions{Name: "agent"})
	if err := activities.Start(); err != nil {
		t.Fatal(err)
	}
	defer activities.Stop()
	start := func() worker.Worker {
		w := worker.New(c, id, worker.Options{LocalActivityWorkerOnly: true, StickyScheduleToStartTimeout: time.Second})
		w.RegisterWorkflow(interrupted)
		if err := w.Start(); err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := start()
	defer func() {
		if w != nil {
			w.Stop()
		}
	}()
	run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, interrupted)
	if err != nil {
		t.Fatal(err)
	}
	waitForStart := func(want snapshot) {
		t.Helper()
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("unexpected activity: %+v", got)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	signal := func(e event) {
		t.Helper()
		if err := c.SignalWorkflow(ctx, id, run.GetRunID(), "events", e); err != nil {
			t.Fatal(err)
		}
	}
	waitForStart(first)
	signal(event{"refresh", second, 0})
	waitForStart(second)
	w.Stop()
	w = nil
	signal(event{"green", second, 0})
	signal(event{"green", first, 0})
	w = start()
	waitFor := func(ready func(observation) bool) {
		t.Helper()
		for {
			value, err := c.QueryWorkflow(ctx, id, run.GetRunID(), "state")
			if err != nil {
				t.Fatal(err)
			}
			var view observation
			if err := value.Get(&view); err != nil {
				t.Fatal(err)
			}
			if ready(view) {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("last observation: %+v", view)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	waiting := attempt{Current: second, Green: true}
	waitFor(func(v observation) bool { return v.Final == waiting })
	close(release[first])
	waitFor(func(v observation) bool { return v.BeforeLate == waiting && v.AfterLate == waiting })
	close(release[second])
	waitFor(func(v observation) bool { return v.Final.AgentDone })
	signal(event{"approve", first, 3})
	signal(event{"approve", second, 3})
	var result observation
	if err := run.Get(ctx, &result); err != nil {
		t.Fatal(err)
	}
	if result.Decision.Subject != second || !result.Final.Approved {
		t.Fatal(result)
	}
}
