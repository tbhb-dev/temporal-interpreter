package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type RunV2 struct {
	ID         string
	Definition json.RawMessage
	Input      ir.Value
}

func (s *Store) BeginV2(ctx context.Context, id string) (int, error) {
	var offset int
	err := s.DB.QueryRowContext(ctx, `UPDATE runs SET status='running',detail='' WHERE id=$1 RETURNING (SELECT coalesce(max(step),0) FROM events WHERE run_id=$1)`, id).Scan(&offset)
	return offset, err
}

func (s *Store) InvokeV2(ctx context.Context, id string, c ir.Call) (question.Result, error) {
	if c.Kind == "script" {
		out, err := script(engine.Node{ID: c.ID, Returns: c.Returns, Code: c.Code}, c.Input)
		return question.Result{Value: out}, err
	}
	return question.Execute(ctx, s.DB, id, c)
}

// Each pass has fresh visit counters and output slots. Only the durable
// domain record and monotone trace position survive a wake or timer.
func InterpretV2(ctx workflow.Context, r RunV2) (result ir.Value, err error) {
	p, err := ir.Compile(r.Definition, question.Registry())
	if err != nil {
		return result, err
	}
	options := func(seconds, attempts int) workflow.ActivityOptions {
		return workflow.ActivityOptions{StartToCloseTimeout: time.Duration(seconds) * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: int32(attempts)}}
	}
	ctx = workflow.WithActivityOptions(ctx, options(15, 3))
	var store *Store
	var offset int
	if err = workflow.ExecuteActivity(ctx, store.BeginV2, r.ID).Get(ctx, &offset); err != nil {
		return result, err
	}
	var call ir.Call
	record := func(e Event) error {
		e.Run = r.ID
		e.Call = call.Invocation
		return workflow.ExecuteActivity(ctx, store.Record, e).Get(ctx, nil)
	}
	defer func() {
		if err == nil || workflow.IsContinueAsNewError(err) {
			return
		}
		phase := "failed"
		if ctx.Err() != nil {
			phase = "canceled"
		}
		if e, ok := err.(*temporal.ApplicationError); ok && e.Type() == "Rejected" {
			phase = "rejected"
		}
		detached, cancel := workflow.NewDisconnectedContext(ctx)
		defer cancel()
		_ = workflow.ExecuteActivity(detached, store.Record, Event{Run: r.ID, Call: call.Invocation, Phase: phase, Detail: err.Error()}).Get(detached, nil)
	}()
	wake := workflow.GetSignalChannel(ctx, "wake")
	decisions := workflow.GetSignalChannel(ctx, "decision")
passes:
	for pass := 0; ; pass++ {
		for wake.ReceiveAsync(nil) {
		}
		if pass >= 40 {
			return result, workflow.NewContinueAsNewError(ctx, InterpretV2, r)
		}
		state, err := p.Start(r.Input, workflow.GetInfo(ctx).WorkflowExecution.RunID, offset)
		if err != nil {
			return result, err
		}
		for !state.Done() {
			call, err = p.Current(state)
			if err != nil {
				return result, err
			}
			offset = call.Step
			if call.Kind == "wait" {
				if err = record(Event{Phase: "sleeping", Detail: fmt.Sprintf("Wake or %s", time.Unix(call.Until, 0).UTC().Format(time.RFC3339))}); err != nil {
					return result, err
				}
				delay := time.Unix(call.Until, 0).Sub(workflow.Now(ctx))
				if delay > 0 {
					timerCtx, cancel := workflow.WithCancel(ctx)
					selectNext := workflow.NewSelector(ctx)
					selectNext.AddReceive(wake, func(ch workflow.ReceiveChannel, _ bool) { ch.Receive(ctx, nil) })
					selectNext.AddFuture(workflow.NewTimer(timerCtx, delay), func(workflow.Future) {})
					selectNext.AddReceive(ctx.Done(), func(workflow.ReceiveChannel, bool) {})
					selectNext.Select(ctx)
					cancel()
					if ctx.Err() != nil {
						return result, ctx.Err()
					}
				}
				if _, err = p.Complete(state, call.Token, call.Input, false); err != nil {
					return result, err
				}
				if err = record(Event{Phase: "resumed"}); err != nil {
					return result, err
				}
				break
			}
			phase := "running"
			if call.Exhausted {
				phase = "exhausted"
			} else if call.Kind == "approval" {
				phase = "waiting"
			}
			if err = record(Event{Phase: phase}); err != nil {
				return result, err
			}
			out := call.Input
			var failure error
			if !call.Exhausted {
				switch call.Kind {
				case "fork":
					out, failure = parallel(ctx, p, r.ID, call)
				case "approval":
					for {
						var d Decision
						sel := workflow.NewSelector(ctx)
						sel.AddReceive(decisions, func(ch workflow.ReceiveChannel, _ bool) { ch.Receive(ctx, &d) })
						sel.AddReceive(ctx.Done(), func(workflow.ReceiveChannel, bool) {})
						sel.Select(ctx)
						if ctx.Err() != nil {
							return result, ctx.Err()
						}
						if d.Step != call.Step {
							continue
						}
						if !d.Approved {
							return result, temporal.NewNonRetryableApplicationError("declined", "Rejected", nil)
						}
						break
					}
				case "script", "activity":
					task := ctx
					if call.Kind == "activity" {
						task = workflow.WithActivityOptions(ctx, options(call.Contract.TimeoutSeconds, call.Contract.Attempts))
					}
					var reply question.Result
					failure = workflow.ExecuteActivity(task, store.InvokeV2, r.ID, call).Get(task, &reply)
					if ctx.Err() != nil {
						return result, ctx.Err()
					}
					if reply.Superseded {
						if err = record(Event{Phase: "superseded"}); err != nil {
							return result, err
						}
						continue passes
					}
					out = reply.Value
				}
			}
			tr, e := p.Complete(state, call.Token, out, failure != nil)
			if e != nil {
				if failure != nil {
					return result, failure
				}
				return result, e
			}
			event := Event{Phase: "advanced", Output: &out, Next: tr.Next, Route: tr.Route, Sources: tr.Sources}
			if failure != nil {
				event.Output = nil
				event.Detail = failure.Error()
			}
			if state.Done() {
				event.Phase = "completed"
			}
			if err = record(event); err != nil {
				return result, err
			}
			if state.Done() {
				return out, nil
			}
		}
	}
}

// Schedule every activity before waiting for any result. Temporal records
// completion order, but the join and error order follow the definition.
func parallel(ctx workflow.Context, p *ir.Program, id string, c ir.Call) (ir.Value, error) {
	calls, err := p.Branches(c)
	if err != nil {
		return ir.Value{}, err
	}
	group, cancel := workflow.WithCancel(ctx)
	defer cancel()
	var store *Store
	futures := make([]workflow.Future, len(calls))
	for i, call := range calls {
		futures[i] = workflow.ExecuteActivity(group, store.InvokeV2, id, call)
	}
	outputs := map[string]ir.Value{}
	for i, call := range calls {
		var result question.Result
		if err := futures[i].Get(group, &result); err != nil {
			return ir.Value{}, fmt.Errorf("%s: %w", call.ID, err)
		}
		outputs[call.ID] = result.Value
	}
	return p.Join(c, outputs)
}
