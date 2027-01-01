package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
)

// Keep the stored event fixed while the timer starts and is canceled.
func TestWaitProjection(t *testing.T) {
	l := newLab(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	r := openQuestion(t, l.ctx, l.server, l.queue)
	w := worker.New(l.temporal, l.queue, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(l.BeginV2)
	w.RegisterActivity(l.InvokeV2)
	sleep, resume := make(chan struct{}, 1), make(chan struct{}, 1)
	release := make(chan struct{})
	pause := func(ctx context.Context, entered chan struct{}) error {
		entered <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	w.RegisterActivityWithOptions(func(ctx context.Context, e runtime.Event) error {
		if e.Phase == "resumed" {
			if err := pause(ctx, resume); err != nil {
				return err
			}
		}
		if err := l.Record(ctx, e); err != nil {
			return err
		}
		if e.Phase == "sleeping" {
			return pause(ctx, sleep)
		}
		return nil
	}, activity.RegisterOptions{Name: "Record"})
	must(w.Start())
	defer w.Stop()
	defer close(release)
	run := l.wake(r)
	api := l.api()
	var baseline []byte
	check := func(starts, cancels int) {
		t.Helper()
		it := l.temporal.GetWorkflowHistory(l.ctx, l.queue, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		var s, c int
		for it.HasNext() {
			e, err := it.Next()
			must(err)
			switch e.EventType {
			case enum.EVENT_TYPE_TIMER_STARTED:
				s++
			case enum.EVENT_TYPE_TIMER_CANCELED:
				c++
			case enum.EVENT_TYPE_TIMER_FIRED:
				t.Fatal("unexpected expiry")
			}
		}
		req := httptest.NewRequestWithContext(l.ctx, "GET", "http://127.0.0.1:8090/api/runs/"+l.queue, nil)
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		var view struct{ Status string }
		must(json.Unmarshal(res.Body.Bytes(), &view))
		if baseline == nil {
			baseline = res.Body.Bytes()
		}
		same := bytes.Equal(baseline, res.Body.Bytes())
		t.Logf("status=%s started=%d canceled=%d identical=%t", view.Status, s, c, same)
		if res.Code != 200 || view.Status != "sleeping" || s != starts || c != cancels || !same {
			t.Fatal("unexpected projection")
		}
	}
	select {
	case <-sleep:
	case <-l.ctx.Done():
		t.Fatal(l.ctx.Err())
	}
	check(0, 0)
	release <- struct{}{}
	waitForTimer(t, l.ctx, l.temporal, l.queue, run.GetRunID(), enum.EVENT_TYPE_TIMER_STARTED)
	check(1, 0)
	must(l.temporal.SignalWorkflow(l.ctx, l.queue, run.GetRunID(), "wake", true))
	select {
	case <-resume:
	case <-l.ctx.Done():
		t.Fatal(l.ctx.Err())
	}
	check(1, 1)
	ok, err := question.Submit(l.ctx, l.DB, l.queue, question.Event{ID: "drop", Kind: "withdraw"})
	must(err)
	if !ok {
		t.Fatal("withdrawal refused")
	}
	release <- struct{}{}
	var out ir.Value
	must(run.Get(l.ctx, &out))
	if out.Data["stage"] != "Withdrawn" {
		t.Fatal(out)
	}
}
