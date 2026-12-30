package eventmodel

import (
	"testing"
	"time"

	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// The SDK test environment replaces both activity calls with delayed replies.
func agent(s snapshot) (snapshot, error) { return s, nil }

type observation struct {
	BeforeLate, AfterLate, Final attempt
	Decision                     event
}

func interrupted(ctx workflow.Context) (observation, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
	a := attempt{Current: first}
	var result observation
	if err := workflow.SetQueryHandler(ctx, "state", func() (observation, error) {
		view := result
		view.Final = a
		return view, nil
	}); err != nil {
		return result, err
	}
	var activityErr error
	signals := workflow.GetSignalChannel(ctx, "events")
	sel := workflow.NewSelector(ctx)
	start := func(subject snapshot) {
		f := workflow.ExecuteActivity(ctx, agent, subject)
		sel.AddFuture(f, func(done workflow.Future) {
			var completed snapshot
			if err := done.Get(ctx, &completed); err != nil {
				if a.Current == subject {
					activityErr = err
				}
				return
			}
			before := a
			a.apply(event{"agent", subject, 1})
			if completed == first {
				result.BeforeLate, result.AfterLate = before, a
			}
		})
	}
	start(first)
	sel.AddReceive(signals, func(c workflow.ReceiveChannel, _ bool) {
		var e event
		c.Receive(ctx, &e)
		prior := a.Current
		a.apply(e)
		if a.Approved {
			result.Decision = e
		}
		// Deliberately leave the old activity running to test a lost cancellation.
		if prior != a.Current && !a.Current.Dropped {
			start(a.Current)
		}
	})
	for !a.Approved && activityErr == nil && !a.Current.Dropped {
		sel.Select(ctx)
	}
	result.Final = a
	return result, activityErr
}

func TestSignalDuringActivity(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.OnActivity(agent, first).Return(first, nil).After(3 * time.Second).Once()
	env.OnActivity(agent, second).Return(second, nil).After(4 * time.Second).Once()
	for sec, e := range map[int]event{
		1: {"refresh", second, 0},
		2: {"green", second, 0},
		4: {"approve", second, 3},
		6: {"approve", first, 3},
		7: {"approve", second, 3},
	} {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow("events", e) }, time.Duration(sec)*time.Second)
	}
	env.ExecuteWorkflow(interrupted)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var got observation
	if err := env.GetWorkflowResult(&got); err != nil {
		t.Fatal(err)
	}
	waiting := attempt{Current: second, Green: true}
	if got.BeforeLate != waiting || got.AfterLate != waiting {
		t.Fatalf("late activity affected B: %+v", got)
	}
	if got.Final != (attempt{Current: second, AgentDone: true, Green: true, Approved: true}) {
		t.Fatal(got)
	}
	if got.Decision.Subject != second {
		t.Fatal("stale approval accepted")
	}
	env.AssertExpectations(t)
}
