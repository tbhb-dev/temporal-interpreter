package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// Force SignalWithStart onto the disposable queue even if a bug starts a
// second execution. No test activity can run on the Studio worker.
type wakeClient struct {
	client.Client
	queue string
}

func (c wakeClient) SignalWithStartWorkflow(ctx context.Context, id, signal string, value any, opts client.StartWorkflowOptions, w any, args ...any) (client.WorkflowRun, error) {
	opts.TaskQueue = c.queue
	opts.WorkflowExecutionTimeout = time.Minute
	return c.Client.SignalWithStartWorkflow(ctx, id, signal, value, opts, w, args...)
}

// A timer is durable only after Temporal has recorded TimerStarted. The
// PostgreSQL sleeping event alone cannot prove it survived a worker outage.
func waitForTimer(t *testing.T, ctx context.Context, c client.Client, id, run string, kind enum.EventType) {
	t.Helper()
	for {
		it := c.GetWorkflowHistory(ctx, id, run, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		for it.HasNext() {
			e, err := it.Next()
			if err != nil {
				t.Fatal(err)
			}
			if e.EventType == kind {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func TestDeadlineAcrossWorkerLoss(t *testing.T) {
	delay := 20 * time.Second
	if d := os.Getenv("DURABILITY_OUTAGE"); d != "" {
		var err error
		delay, err = time.ParseDuration(d)
		if err != nil || delay < 20*time.Second || delay > 6*time.Hour {
			t.Fatal("outage must be between 20s and 6h")
		}
	}
	ctx, s, id := durabilityHostFor(t, delay+100*time.Second)
	r := openQuestion(t, ctx, s, id)
	r.PassLimit = 1
	// Start with an already sent fixture. Advance only the initial deadline,
	// leaving the live reminder and the subsequent timer to the interpreter.
	deadline := time.Now().Add(delay).Truncate(time.Second)
	if _, err := s.DB.ExecContext(ctx, `UPDATE questions SET state=state || jsonb_build_object('stage','Open','sent',$2::bigint,'due',$3::bigint)
 WHERE run_id=$1`, id, time.Now().Unix(), deadline.Unix()); err != nil {
		t.Fatal(err)
	}
	start := func() worker.Worker {
		w := worker.New(s.temporal, id, worker.Options{})
		w.RegisterWorkflow(runtime.InterpretV2)
		w.RegisterActivity(s.BeginV2)
		w.RegisterActivity(s.Record)
		w.RegisterActivity(s.InvokeV2)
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
	run, err := s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: delay + 90*time.Second}, runtime.InterpretV2, r)
	if err != nil {
		t.Fatal(err)
	}
	step := waitForPhase(t, ctx, s, id, "sleeping", 0)
	if err = s.temporal.SignalWorkflow(ctx, id, "", "wake", true); err != nil {
		t.Fatal(err)
	}
	step = waitForPhase(t, ctx, s, id, "sleeping", step)
	var timerRun string
	var due int64
	if err = s.DB.QueryRowContext(ctx, `SELECT payload->>'temporalRun',(payload#>>'{call,input,data,due}')::bigint FROM events
 WHERE run_id=$1 AND step=$2 AND phase='sleeping'`, id, step).Scan(&timerRun, &due); err != nil {
		t.Fatal(err)
	}
	if timerRun == run.GetRunID() || due != deadline.Unix() {
		t.Fatal("rollover changed the deadline or reused a run", due, timerRun)
	}
	waitForTimer(t, ctx, s.temporal, id, timerRun, enum.EVENT_TYPE_TIMER_STARTED)
	w.Stop()
	w = nil
	if time.Now().After(deadline) {
		t.Fatal("worker was still running at deadline")
	}
	t.Logf("worker offline %s id=%s run=%s due=%s", time.Now().UTC().Format(time.RFC3339), id, timerRun, deadline.UTC().Format(time.RFC3339))
	select {
	case <-time.After(time.Until(deadline)):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitForTimer(t, ctx, s.temporal, id, timerRun, enum.EVENT_TYPE_TIMER_FIRED)
	w = start()
	waitForPhase(t, ctx, s, id, "sleeping", step)
	// Simulate a submitter dying after commit and before publishing a wake.
	if _, err = question.Submit(ctx, s.DB, id, question.Event{ID: "drop", Kind: "withdraw"}); err != nil {
		t.Fatal(err)
	}
	restart := server{Store: s.Store, temporal: wakeClient{s.temporal, id}}
	var pending string
	if err = s.DB.QueryRowContext(ctx, "SELECT run_id FROM ("+pendingRecords+") pending").Scan(&pending); err != nil || pending != id {
		t.Fatal("undelivered command missing", pending, err)
	}
	if err = restart.wake(ctx, pending); err != nil {
		t.Fatal(err)
	}
	var final ir.Value
	if err = run.Get(ctx, &final); err != nil {
		t.Fatal(err)
	}
	var reminders, runs, dirty int
	err = s.DB.QueryRowContext(ctx, `SELECT (state->>'reminders')::int,
 (SELECT count(distinct payload->>'temporalRun') FROM events WHERE run_id=$1),
 (SELECT count(*) FROM (`+pendingRecords+`) p WHERE p.run_id=$1) FROM questions WHERE run_id=$1`, id).Scan(&reminders, &runs, &dirty)
	if err != nil || final.Data["stage"] != "Withdrawn" || reminders != 1 || runs != 4 || dirty != 0 {
		t.Fatal(final, reminders, runs, dirty, err)
	}
	t.Logf("timer fired while offline, reminders=%d runs=%d pending=%d stage=%s", reminders, runs, dirty, final.Data["stage"])
}
