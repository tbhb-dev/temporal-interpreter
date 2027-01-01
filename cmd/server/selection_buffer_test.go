package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tbhb-dev/faultlab"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
)

// Hold the selecting record reply to queue signals before the
// first select reads its channel. Compare Studio with direct delivery.
func TestSelectionBuffer(t *testing.T) {
	for _, mode := range []string{"studio", "duplicate", "future-first", "future-last", "fresh"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := l.queue
			def := json.RawMessage(`{"version":2,"name":"Two waits","types":{"Decision":{"record":{"event":"string"}}},"input":"Decision","entry":{"to":"first"},"budget":3,"nodes":[
 {"id":"first","kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":30,"routes":[{"to":"second"}]},
 {"id":"second","kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":3,"routes":[{"to":"done"}]},
 {"id":"done","kind":"end","input":"Decision"}]}`)
			rev, err := l.saveRaw(l.ctx, def)
			must(err)
			input := ir.Value{Tag: "Decision", Data: map[string]any{"event": "start"}}
			raw, err := json.Marshal(input)
			must(err)
			l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, raw)
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			l.start(&activityHooks{hit: func(ctx context.Context, point faultlab.Point, _ int) error {
				if point.Step == "Record/1/selecting" && point.Edge == "after" {
					select {
					case <-gate:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			}})
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, "InterpretV2", runtime.RunV2{ID: id, Definition: def, Input: input})
			must(err)
			first := waitForPhase(t, l.ctx, l.server, id, "selecting", 0)
			if first != 1 {
				t.Fatal(first)
			}
			post := func(step, code int) {
				t.Helper()
				body, err := json.Marshal(runtime.Selection{Step: step, Event: "answered"})
				must(err)
				req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/selection", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				res := httptest.NewRecorder()
				l.api().ServeHTTP(res, req)
				if res.Code != code {
					t.Fatal(step, res.Code, res.Body.String())
				}
			}
			future := func() {
				must(l.temporal.SignalWorkflow(l.ctx, id, run.GetRunID(), "selection", runtime.Selection{Step: 2, Event: "answered"}))
			}
			if mode == "future-first" {
				future()
			}
			post(1, 200)
			switch mode {
			case "duplicate":
				post(1, 200)
			case "studio":
				post(2, 409)
			case "future-last":
				future()
			}
			release()
			if waitForPhase(t, l.ctx, l.server, id, "selecting", 1) != 2 {
				t.Fatal("second step")
			}
			if mode == "fresh" {
				post(1, 409)
				post(2, 200)
			}
			var out ir.Value
			must(run.Get(l.ctx, &out))
			var steps []int
			var firstRecord int64
			before := -1
			it := l.temporal.GetWorkflowHistory(l.ctx, id, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				if a := e.GetWorkflowExecutionSignaledEventAttributes(); a != nil && a.SignalName == "selection" {
					var choice runtime.Selection
					must(converter.GetDefaultDataConverter().FromPayloads(a.Input, &choice))
					steps = append(steps, choice.Step)
				}
				if a := e.GetActivityTaskScheduledEventAttributes(); a != nil && firstRecord == 0 && a.ActivityType.Name == "Record" {
					firstRecord = e.EventId
				}
				if a := e.GetActivityTaskCompletedEventAttributes(); a != nil && a.ScheduledEventId == firstRecord {
					before = len(steps)
				}
			}
			t.Logf("signals=%v beforeRecordReply=%d second=%v", steps, before, out.Data["event"])
			want := map[string][]int{"studio": {1}, "duplicate": {1, 1}, "future-first": {2, 1}, "future-last": {1, 2}, "fresh": {1, 2}}[mode]
			result := "timeout"
			if mode == "future-last" || mode == "fresh" {
				result = "answered"
			}
			buffered := len(want)
			if mode == "fresh" {
				buffered = 1
			}
			if before != buffered || !slices.Equal(want, steps) || out.Data["event"] != result {
				t.Fatal(steps, out)
			}
		})
	}
}
