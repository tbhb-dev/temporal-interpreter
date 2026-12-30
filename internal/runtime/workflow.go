package runtime

import (
	"fmt"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

const Queue = "interpreter-v1"

type Run struct {
	ID         string
	Definition engine.Definition
	Input      engine.Value
	Provider   string
}
type Decision struct {
	Step     int  `json:"step"`
	Approved bool `json:"approved"`
}
type Task struct {
	RunID    string
	Node     engine.Node
	Call     engine.Invocation
	Provider string
}

func Interpret(ctx workflow.Context, r Run) (result engine.Value, err error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 15 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	var store *Store
	record := func(e Event) error { return workflow.ExecuteActivity(ctx, store.Record, e).Get(ctx, nil) }
	var call engine.Invocation
	defer func() {
		if err == nil {
			return
		}
		detached, cancel := workflow.NewDisconnectedContext(ctx)
		defer cancel()
		phase := "failed"
		if ctx.Err() != nil {
			phase = "canceled"
		}
		if temporal.IsApplicationError(err) {
			if a, ok := err.(*temporal.ApplicationError); ok && a.Type() == "Rejected" {
				phase = "rejected"
			}
		}
		e := Event{Run: r.ID, Call: call, Phase: phase, Detail: err.Error()}
		if failure := workflow.ExecuteActivity(detached, store.Record, e).Get(detached, nil); failure != nil {
			workflow.GetLogger(ctx).Error("projection failed", "error", failure)
		}
	}()
	p, err := engine.Compile(r.Definition)
	if err != nil {
		return result, err
	}
	state, err := p.Start(r.Input)
	if err != nil {
		return result, err
	}
	decisions := workflow.GetSignalChannel(ctx, "decision")
	for state.Next != "" {
		var n engine.Node
		call, n, err = p.Current(state)
		if err != nil {
			return result, err
		}
		out := call.Input
		phase := "running"
		if call.Exhausted {
			phase = "exhausted"
		} else if n.Kind == "approval" {
			phase = "waiting"
		}
		if err = record(Event{Run: r.ID, Call: call, Phase: phase}); err != nil {
			return result, err
		}
		if !call.Exhausted {
			switch n.Kind {
			case "approval":
				for {
					var d Decision
					selector := workflow.NewSelector(ctx)
					selector.AddReceive(decisions, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, &d) })
					selector.AddReceive(ctx.Done(), func(workflow.ReceiveChannel, bool) {})
					selector.Select(ctx)
					if ctx.Err() != nil {
						return result, ctx.Err()
					}
					if d.Step != call.Step {
						continue
					}
					if !d.Approved {
						return result, temporal.NewNonRetryableApplicationError("approval declined", "Rejected", nil)
					}
					break
				}
			case "agent", "script", "policy":
				taskCtx := ctx
				if n.Kind == "agent" {
					taskCtx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Minute, HeartbeatTimeout: 15 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}})
				}
				// Decode into a fresh value so old record fields cannot survive a tag change.
				out = engine.Value{}
				err = workflow.ExecuteActivity(taskCtx, store.Execute, Task{r.ID, n, call, r.Provider}).Get(taskCtx, &out)
				if err != nil {
					return result, fmt.Errorf("%s: %w", n.ID, err)
				}
			}
		}
		if err = p.Advance(state, out); err != nil {
			return result, err
		}
		phase = "advanced"
		if state.Next == "" {
			phase = "completed"
		}
		if err = record(Event{Run: r.ID, Call: call, Phase: phase, Output: &out, Next: state.Next}); err != nil {
			return result, err
		}
	}
	return state.Input, nil
}
