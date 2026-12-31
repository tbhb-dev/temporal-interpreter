package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

func TestSelectionOrder(t *testing.T) {
	for _, mode := range []string{"online", "signal-first", "timer-first", "held-record"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			id := l.queue
			def := json.RawMessage(`{"version":2,"name":"Release","types":{"Job":{"record":{"score":"int"}},"Decision":{"record":{"event":"string"}}},"input":"Job","entry":{"to":"gate"},"budget":2,"nodes":[
 {"id":"gate","kind":"select","input":"Job","returns":"Decision","signals":["release","hold"],"timeoutSeconds":4,"routes":[{"to":"done"}]},
 {"id":"done","kind":"end","input":"Decision"}]}`)
			rev, err := l.saveRaw(l.ctx, def)
			if err != nil {
				t.Fatal(err)
			}
			input := ir.Value{Tag: "Job", Data: map[string]any{"score": 7}}
			data, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, data)
			paused := mode == "timer-first" || mode == "signal-first"
			var stop func()
			var release chan struct{}
			if mode == "held-record" {
				release = make(chan struct{})
				w := worker.New(l.temporal, id, worker.Options{})
				w.RegisterWorkflow(runtime.InterpretV2)
				w.RegisterActivity(l.BeginV2)
				w.RegisterActivityWithOptions(func(ctx context.Context, e runtime.Event) error {
					if err := l.Record(ctx, e); err != nil {
						return err
					}
					if e.Phase == "selecting" {
						select {
						case <-release:
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					return nil
				}, activity.RegisterOptions{Name: "Record"})
				if err := w.Start(); err != nil {
					t.Fatal(err)
				}
				defer w.Stop()
			} else {
				stop = l.start()
			}
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: 40 * time.Second}, "InterpretV2", runtime.RunV2{ID: id, Definition: def, Input: input})
			if err != nil {
				t.Fatal(err)
			}
			step := waitForPhase(t, l.ctx, l.server, id, "selecting", 0)
			history := l.temporal.GetWorkflowHistory(l.ctx, id, run.GetRunID(), true, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			until := func(kind enum.EventType) int64 {
				t.Helper()
				for history.HasNext() {
					e, err := history.Next()
					if err != nil {
						t.Fatal(err)
					}
					if release != nil && e.EventType == enum.EVENT_TYPE_TIMER_STARTED {
						t.Fatal("timer already started")
					}
					if e.EventType == kind {
						return e.EventId
					}
					if e.EventType == enum.EVENT_TYPE_TIMER_FIRED || e.EventType == enum.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED {
						t.Fatalf("unexpected %s before %s", e.EventType, kind)
					}
				}
				t.Fatalf("missing %s", kind)
				return 0
			}
			if release == nil {
				until(enum.EVENT_TYPE_TIMER_STARTED)
			} else {
				// Let more than the displayed interval elapse with selecting visible.
				time.Sleep(5 * time.Second)
			}
			if paused {
				stop()
			}
			var fired int64
			if mode == "timer-first" {
				fired = until(enum.EVENT_TYPE_TIMER_FIRED)
			}
			b, err := json.Marshal(runtime.Selection{Step: step, Event: "release"})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/selection", bytes.NewReader(b))
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			l.api().ServeHTTP(res, req)
			if res.Code != 200 {
				t.Fatal(res.Code, res.Body.String())
			}
			signal := until(enum.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED)
			if release != nil {
				close(release)
			}
			if mode == "signal-first" {
				fired = until(enum.EVENT_TYPE_TIMER_FIRED)
			}
			if paused {
				l.start()
			}
			var out ir.Value
			if err := run.Get(l.ctx, &out); err != nil {
				t.Fatal(err)
			}
			for history.HasNext() {
				e, err := history.Next()
				if err != nil {
					t.Fatal(err)
				}
				if e.EventType == enum.EVENT_TYPE_TIMER_FIRED {
					t.Fatal("unexpected timer fire")
				}
			}
			t.Logf("signal=%d fired=%d result=%v", signal, fired, out.Data["event"])
			want := "release"
			if mode == "timer-first" {
				want = "timeout"
			}
			if out.Data["event"] != want {
				t.Errorf("expected %s from first event", want)
			}
		})
	}
}
