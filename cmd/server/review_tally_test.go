package main

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	enum "go.temporal.io/api/enums/v1"
)

// Withhold the first tally reply. Move the version delivery across the
// transaction without changing what Temporal sees on the first attempt.
func TestReviewTallyDelivery(t *testing.T) {
	for _, tc := range []struct {
		name               string
		before, incomplete bool
	}{
		{"before-complete", true, false}, {"before-incomplete", true, true},
		{"after-complete", false, false}, {"after-incomplete", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			input := ir.Value{Tag: "PanelSubject", Data: map[string]any{"subject": "review", "version": 7, "maker": "builder", "policy": "majority"}}
			entered, release := make(chan struct{}), make(chan struct{})
			var turns, tallies, asks, reads, staleAsks atomic.Int32
			receipts := make(chan string, 3)
			invoke := func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				first := c.Activity == "TallyPanel" && tallies.Add(1) == 1
				pause := func() {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				if first && tc.before {
					pause()
				}
				out, err := review.Execute(ctx, l.DB, id, c, func(context.Context, review.Record) (review.Reply, error) {
					turns.Add(1)
					if tc.incomplete && c.ID == "agy" {
						return review.Reply{}, errors.New("fixture unavailable")
					}
					return review.Reply{Verdict: "approve"}, nil
				}, nil)
				if err != nil {
					return out, err
				}
				switch c.Activity {
				case "ReadPanel":
					reads.Add(1)
				case "AskOperator":
					asks.Add(1)
					if out.Superseded {
						staleAsks.Add(1)
					}
				case "TallyPanel":
					stage, _ := out.Value.Data["stage"].(string)
					if out.Superseded {
						stage = "superseded"
					}
					receipts <- stage
					if first {
						if !tc.before {
							pause()
						}
						return ir.Result{}, errors.New("fixture lost tally reply")
					}
				}
				return out, nil
			}
			run := startReservedTurn(t, l, "panel", input, invoke, release)
			select {
			case <-entered:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			accepted, err := review.Submit(l.ctx, l.DB, l.queue, review.Change{ID: "push", Version: 8})
			finished := !tc.before && !tc.incomplete
			if finished {
				if accepted || err == nil || err.Error() != "expected a newer version on an open review" {
					t.Fatal(accepted, err)
				}
			} else if !accepted || err != nil {
				t.Fatal(accepted, err)
			}
			close(release)
			var result ir.Value
			if err := run.Get(l.ctx, &result); err != nil {
				t.Fatal(err)
			}
			var questions, deliveries, current int
			var dirty bool
			var stage string
			err = l.DB.QueryRowContext(l.ctx, `SELECT state->>'stage',state->>'current',dirty,
 (SELECT count(*) FROM questions WHERE run_id='operator-'||$1),
 (SELECT count(*) FROM review_deliveries WHERE run_id=$1)
 FROM reviews WHERE run_id=$1`, l.queue).Scan(&stage, &current, &dirty, &questions, &deliveries)
			if err != nil {
				t.Fatal(err)
			}
			if turns.Load() != 3 || tallies.Load() != 2 || len(receipts) != 2 {
				t.Fatal(turns.Load(), tallies.Load(), len(receipts))
			}
			a, b := <-receipts, <-receipts
			t.Logf("accepted=%t tally=%s/%s asks=%d superseded=%d reads=%d questions=%d result=%v", accepted, a, b, asks.Load(), staleAsks.Load(), reads.Load(), questions, result.Data)
			want, receipt, version, events := "Outdated", "superseded", 8, 1
			wantReads, wantAsks := int32(2), int32(0)
			if finished {
				want, receipt, version, events, wantReads = "Finished", "Finished", 7, 0, 1
			} else if !tc.before {
				receipt, wantAsks = "Asking", 1
			}
			if a != receipt || b != receipt || asks.Load() != wantAsks || staleAsks.Load() != wantAsks || reads.Load() != wantReads || questions != 0 || dirty || stage != want || current != version || deliveries != events || result.Data["stage"] != want || result.Data["counted"] != finished {
				t.Fatal(stage, current, deliveries, dirty, result)
			}
		})
	}
}

// Move the lost reply one step later. Does the parent still need a wake?
func TestReviewAskDelivery(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(map[bool]string{true: "buffered", false: "timer"}[early], func(t *testing.T) {
			l := newLab(t)
			dispatcher := server{Store: l.Store, temporal: wakeClient{l.temporal, l.queue}}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			input := ir.Value{Tag: "PanelSubject", Data: map[string]any{"subject": "review", "version": 7, "maker": "builder", "policy": "majority"}}
			entered, release := make(chan struct{}), make(chan struct{})
			var asks, turns atomic.Int32
			invoke := func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				out, err := review.Execute(ctx, l.DB, id, c, func(context.Context, review.Record) (review.Reply, error) {
					turns.Add(1)
					if c.ID == "agy" {
						return review.Reply{}, errors.New("fixture unavailable")
					}
					return review.Reply{Verdict: "approve"}, nil
				}, nil)
				if err == nil && c.Activity == "AskOperator" {
					if out.Superseded || out.Value.Data["stage"] != "Asking" {
						return ir.Result{}, errors.New("unexpected ask result")
					}
					if asks.Add(1) == 1 {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return ir.Result{}, ctx.Err()
						}
						return ir.Result{}, errors.New("fixture lost ask reply")
					}
				}
				return out, err
			}
			run := startReservedTurn(t, l, "panel", input, invoke, release)
			select {
			case <-entered:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			ok, err := review.Submit(l.ctx, l.DB, l.queue, review.Change{ID: "push", Version: 8})
			must(err)
			if !ok {
				t.Fatal("version refused")
			}
			pending := func(parent, question bool) {
				t.Helper()
				var p, q bool
				must(l.DB.QueryRowContext(l.ctx, `WITH scan AS (`+pendingRecords+`)
 SELECT EXISTS(SELECT FROM scan WHERE run_id=$1),EXISTS(SELECT FROM scan WHERE run_id='operator-'||$1)`, l.queue).Scan(&p, &q))
				if p != parent || q != question {
					t.Fatalf("pending parent=%t question=%t", p, q)
				}
			}
			pending(true, true)
			if early {
				must(dispatcher.wake(l.ctx, l.queue))
			}
			close(release)
			if !early {
				waitForTimer(t, l.ctx, l.temporal, l.queue, run.GetRunID(), enum.EVENT_TYPE_TIMER_STARTED)
				pending(true, true)
				must(dispatcher.wake(l.ctx, l.queue))
			}
			var result ir.Value
			must(run.Get(l.ctx, &result))
			pending(false, true)
			var sleeps, resumes int
			must(l.DB.QueryRowContext(l.ctx, `SELECT count(*) FILTER(WHERE phase='sleeping'),count(*) FILTER(WHERE phase='resumed') FROM events WHERE run_id=$1`, l.queue).Scan(&sleeps, &resumes))
			history := l.temporal.GetWorkflowHistory(l.ctx, l.queue, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var timers []enum.EventType
			var started, canceled int64
			for history.HasNext() {
				e, err := history.Next()
				must(err)
				switch e.EventType {
				case enum.EVENT_TYPE_TIMER_STARTED, enum.EVENT_TYPE_TIMER_CANCELED, enum.EVENT_TYPE_TIMER_FIRED, enum.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED:
					timers = append(timers, e.EventType)
					if start := e.GetTimerStartedEventAttributes(); start != nil {
						started = start.WorkflowTaskCompletedEventId
					}
					if cancel := e.GetTimerCanceledEventAttributes(); cancel != nil {
						canceled = cancel.WorkflowTaskCompletedEventId
					}
				}
			}
			t.Logf("history=%v startTask=%d cancelTask=%d", timers, started, canceled)
			want := []enum.EventType{enum.EVENT_TYPE_TIMER_STARTED, enum.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED, enum.EVENT_TYPE_TIMER_CANCELED}
			if early {
				want[0], want[1] = want[1], want[0]
			}
			if !slices.Equal(timers, want) || started == 0 || canceled == 0 || (started == canceled) != early {
				t.Fatal(timers, started, canceled)
			}
			t.Logf("asks=%d turns=%d sleeps=%d resumes=%d result=%v", asks.Load(), turns.Load(), sleeps, resumes, result.Data)
			if asks.Load() != 2 || turns.Load() != 3 || sleeps != 1 || resumes != 1 || result.Data["stage"] != "Outdated" || result.Data["counted"] != false {
				t.Fatal(result)
			}
		})
	}
}
