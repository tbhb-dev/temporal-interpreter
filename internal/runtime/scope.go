package runtime

import (
	"fmt"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// Each child reopens the pinned definition. Its local steps never share the
// parent's trace keys or slots. Child history is available in Temporal.
func Scoped(ctx workflow.Context, r RunV2, id string) (question.Result, error) {
	var zero question.Result
	parent, err := ir.Compile(r.Definition, review.Registry())
	if err != nil {
		return zero, err
	}
	p, err := parent.Body(id)
	if err != nil {
		return zero, err
	}
	state, err := p.Start(r.Input, workflow.GetInfo(ctx).WorkflowExecution.RunID, 0)
	if err != nil {
		return zero, err
	}
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 15 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}})
	var store *Store
	var result question.Result
	for !state.Done() {
		c, err := p.Current(state)
		if err != nil {
			return zero, err
		}
		result = question.Result{Value: c.Input, Exit: c.Exit}
		if !c.Exhausted && c.Kind == "script" {
			// Temporal decodes into the destination. Do not merge the prior input map into the result.
			result = question.Result{}
			if err = workflow.ExecuteActivity(ctx, store.InvokeV2, r.ID, c).Get(ctx, &result); err != nil {
				return zero, err
			}
		}
		if _, err = p.Complete(state, c.Token, result.Value, false); err != nil {
			return zero, err
		}
	}
	return result, nil
}

func child(ctx workflow.Context, r RunV2, id string, input ir.Value) workflow.Future {
	r.Input = input
	return workflow.ExecuteChildWorkflow(ctx, Scoped, r, id)
}

func each(ctx workflow.Context, p *ir.Program, r RunV2, c ir.Call) (ir.Value, error) {
	items, limit, err := p.Items(c)
	if err != nil {
		return ir.Value{}, err
	}
	ctx, cancel := workflow.WithCancel(ctx)
	defer cancel()
	results := make([]any, len(items))
	sel := workflow.NewSelector(ctx)
	var failure error
	active := 0
	for next := 0; next < len(items) || active > 0; {
		for active < limit && next < len(items) {
			i := next
			next++
			active++
			sel.AddFuture(child(ctx, r, c.ID, items[i]), func(f workflow.Future) {
				active--
				var reply question.Result
				if err := f.Get(ctx, &reply); err != nil {
					failure = err
					return
				}
				results[i] = reply.Value.Data
			})
		}
		sel.Select(ctx)
		if failure != nil {
			return ir.Value{}, failure
		}
	}
	return ir.Value{Tag: c.Returns, Data: map[string]any{"items": results}}, nil
}

func parallel(ctx workflow.Context, p *ir.Program, r RunV2, c ir.Call) (ir.Value, string, error) {
	calls, err := p.Branches(c)
	if err != nil {
		return ir.Value{}, "", err
	}
	if len(calls) == 0 {
		out, err := p.EmptyParallel(c)
		return out, "", err
	}
	group, err := p.Group(c)
	if err != nil {
		return ir.Value{}, "", err
	}
	ctx, cancel := workflow.WithCancel(ctx)
	defer cancel()
	var store *Store
	futures := make([]workflow.Future, len(calls))
	sel := workflow.NewSelector(ctx)
	var winner string
	var out ir.Value
	var done bool
	for i, b := range calls {
		if b.Kind == "stage" {
			futures[i] = child(ctx, r, b.ID, b.Input)
		} else {
			task := ctx
			if b.Kind == "activity" {
				task = activityContext(ctx, b)
			}
			futures[i] = workflow.ExecuteActivity(task, store.InvokeV2, r.ID, b)
		}
		if c.Kind == "race" {
			sel.AddFuture(futures[i], func(f workflow.Future) {
				var reply question.Result
				failure := f.Get(ctx, &reply)
				out, done, err = group.Complete(b.ID, reply.Value, failure != nil)
				if done && err == nil {
					winner = b.ID
				}
			})
		}
	}
	if c.Kind == "race" {
		for !done && ctx.Err() == nil {
			sel.Select(ctx)
		}
		if ctx.Err() != nil {
			return ir.Value{}, "", ctx.Err()
		}
		return out, winner, err
	}
	// Preserve declaration order and error precedence of existing fork histories.
	for i, b := range calls {
		var reply question.Result
		if failure := futures[i].Get(ctx, &reply); failure != nil {
			return ir.Value{}, "", fmt.Errorf("%s: %w", b.ID, failure)
		}
		out, done, err = group.Complete(b.ID, reply.Value, false)
		if done {
			return out, "", err
		}
	}
	return ir.Value{}, "", fmt.Errorf("incomplete join")
}

type Selection struct {
	Step  int    `json:"step"`
	Event string `json:"event"`
}

func selectEvent(ctx workflow.Context, p *ir.Program, c ir.Call) (ir.Value, error) {
	ctx, cancel := workflow.WithCancel(ctx)
	defer cancel()
	ch := workflow.GetSignalChannel(ctx, "selection")
	timer := workflow.NewTimer(ctx, time.Duration(c.Timeout)*time.Second)
	for ctx.Err() == nil {
		var e Selection
		sel := workflow.NewSelector(ctx)
		sel.AddFuture(timer, func(f workflow.Future) {
			if f.Get(ctx, nil) == nil {
				e = Selection{c.Step, "timeout"}
			}
		})
		sel.AddReceive(ch, func(ch workflow.ReceiveChannel, _ bool) {
			ch.Receive(ctx, &e)
			if e.Event == "timeout" {
				e.Step = 0
			}
		})
		sel.Select(ctx)
		if e.Step == c.Step {
			if out, err := p.Selection(c, e.Event); err == nil {
				return out, nil
			}
		}
	}
	return ir.Value{}, ctx.Err()
}
