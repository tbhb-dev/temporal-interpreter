package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type RunV2 struct {
	// Zero preserves the original 40-pass behavior for existing histories.
	// Only the host selects this bound, never an editable graph.
	PassLimit  int `json:",omitempty"`
	ID         string
	Definition json.RawMessage
	Input      ir.Value
}

func (s *Store) BeginV2(ctx context.Context, id string) (int, error) {
	var offset int
	err := s.DB.QueryRowContext(ctx, `UPDATE runs SET status='running',detail='',start_pending=false
 WHERE id=$1 AND status <> 'canceled' RETURNING (SELECT coalesce(max(step),0) FROM events WHERE run_id=$1)`, id).Scan(&offset)
	if err == sql.ErrNoRows {
		// An in-flight start can reach Temporal even after the API canceled it.
		var status string
		if err := s.DB.QueryRowContext(ctx, "SELECT status FROM runs WHERE id=$1", id).Scan(&status); err != nil {
			return 0, err
		}
		return 0, temporal.NewNonRetryableApplicationError(status, "CanceledBeforeStart", nil)
	}
	return offset, err
}

// BeginV2 can commit before Temporal receives its reply. No graph invocation
// exists yet, so settle the receipt without inventing a step in the trace.
func (s *Store) CancelBeginV2(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE runs SET status='canceled',start_pending=false,
 detail='Canceled during startup' WHERE id=$1 AND status NOT IN ('completed','canceled','failed','rejected')`, id)
	return err
}

func (s *Store) InvokeV2(ctx context.Context, id string, c ir.Call) (question.Result, error) {
	if c.Kind == "script" {
		out, err := script(engine.Node{ID: c.ID, Returns: c.Returns, Code: c.Code}, c.Input)
		return question.Result{Value: out}, err
	}
	if review.IsRead(c.Activity) || c.Input.Tag == "Review" || c.Activity == "TallyPanel" || c.Input.Tag == "FactoryState" || c.Activity == "DecidePatch" {
		result, err := review.Execute(ctx, s.DB, id, c, s.judge(id, c), s.factory(id, c))
		if err == nil && (c.Activity == "PanelVote" || c.Activity == "ReviewPatch") {
			s.NATS.Publish("runs."+id+".events", []byte(c.ID))
		}
		return result, err
	}
	return question.Execute(ctx, s.DB, id, c)
}

func activityContext(ctx workflow.Context, c ir.Call) workflow.Context {
	opts := workflow.ActivityOptions{StartToCloseTimeout: time.Duration(c.Contract.TimeoutSeconds) * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: int32(c.Contract.InfraAttempts)}}
	if c.Activity == "Judge" || c.Activity == "PanelVote" || c.Activity == "BuildPatch" || c.Activity == "FixPatch" || c.Activity == "ReviewPatch" {
		opts.HeartbeatTimeout = 15 * time.Second
	}
	return workflow.WithActivityOptions(ctx, opts)
}

// Each pass has fresh visit counters and output slots. Only the durable
// domain record and monotone trace position survive a wake or timer.
func InterpretV2(ctx workflow.Context, r RunV2) (result ir.Value, err error) {
	return interpretV2(ctx, r, review.Registry())
}

func interpretV2(ctx workflow.Context, r RunV2, registry ir.Registry) (result ir.Value, err error) {
	p, err := ir.Compile(r.Definition, registry)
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
		var cause *temporal.ApplicationError
		if errors.As(err, &cause) && cause.Type() == "CanceledBeforeStart" {
			return result, temporal.NewCanceledError()
		}
		if ctx.Err() != nil && workflow.GetVersion(ctx, "cancel-during-begin", workflow.DefaultVersion, 1) != workflow.DefaultVersion {
			detached, cancel := workflow.NewDisconnectedContext(ctx)
			defer cancel()
			if cleanup := workflow.ExecuteActivity(detached, store.CancelBeginV2, r.ID).Get(detached, nil); cleanup != nil {
				workflow.GetLogger(ctx).Error("Failed to record cancellation during startup", "error", cleanup)
			}
		}
		return result, err
	}
	var call ir.Call
	host := ctx
	var interrupted string
	if p.Interruptible() {
		work, stop := workflow.WithCancel(host)
		defer stop()
		ctx = work
		workflow.Go(work, func(w workflow.Context) {
			ch := workflow.GetSignalChannel(w, "interrupt")
			for w.Err() == nil {
				var event string
				if !ch.Receive(w, &event) {
					return
				}
				if p.Handles(event) && call.Kind != "end" {
					interrupted = event
					stop()
					return
				}
			}
		})
	}
	record := func(e Event) error {
		e.Run = r.ID
		e.Call = call.Invocation
		return workflow.ExecuteActivity(ctx, store.Record, e).Get(ctx, nil)
	}
	defer func() {
		if interrupted != "" && host.Err() == nil {
			end, e := p.Interrupt(call, interrupted)
			if e == nil {
				e = workflow.ExecuteActivity(host, store.Record, Event{Run: r.ID, Call: call.Invocation, Phase: "interrupted", Detail: interrupted, Next: end.ID}).Get(host, nil)
			}
			if e == nil {
				e = workflow.ExecuteActivity(host, store.Record, Event{Run: r.ID, Call: end.Invocation, Phase: "completed", Output: &end.Input}).Get(host, nil)
			}
			if e == nil {
				result, err = end.Input, nil
				return
			}
			err = e
		}
		if err == nil || workflow.IsContinueAsNewError(err) {
			return
		}
		phase := "failed"
		if host.Err() != nil {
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
	limit := r.PassLimit
	if limit <= 0 || limit > 40 {
		limit = 40
	}
passes:
	for pass := 0; ; pass++ {
		for wake.ReceiveAsync(nil) {
		}
		// All owned children have joined and any approval or selection
		// has resolved. Only wake hints can be discarded here. The next
		// pass rereads the durable record with its original deadline.
		if pass >= limit || (pass > 0 && r.PassLimit > 0 && workflow.GetInfo(ctx).GetContinueAsNewSuggested()) {
			return result, workflow.NewContinueAsNewError(ctx, InterpretV2, r)
		}
		state, err := p.Start(r.Input, workflow.GetInfo(ctx).WorkflowExecution.RunID, offset)
		if err != nil {
			return result, err
		}
		for !state.Done() {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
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
			} else if call.Kind == "select" {
				phase = "selecting"
			} else if call.Kind == "approval" {
				phase = "waiting"
			}
			if err = record(Event{Phase: phase}); err != nil {
				return result, err
			}
			out := call.Input
			var failure error
			var winner, exit string
			if !call.Exhausted {
				switch call.Kind {
				case "call", "mapreduce":
					out, failure = hierarchyCall(ctx, p, r, call)
				case "fork", "race":
					out, winner, failure = parallel(ctx, p, r, call)
				case "foreach":
					out, failure = each(ctx, p, r, call)
				case "select":
					out, failure = selectEvent(ctx, p, call)
				case "stage", "loop", "try":
					var reply question.Result
					failure = child(ctx, r, call.ID, call.Input).Get(ctx, &reply)
					out, exit = reply.Value, reply.Exit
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
						task = activityContext(ctx, call)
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
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			var inspection ir.Inspection
			tr, e := p.StepExit(state, call.Token, out, failure != nil, exit, &inspection)
			if e != nil {
				if failure != nil {
					return result, failure
				}
				return result, e
			}
			event := Event{Decisions: inspection.Decisions, Exit: exit, Winner: winner, Phase: "advanced", Output: &out, Next: tr.Next, Route: tr.Route, Sources: tr.Sources}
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
