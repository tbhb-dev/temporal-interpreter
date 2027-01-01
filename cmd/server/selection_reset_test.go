package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/faultlab"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	common "go.temporal.io/api/common/v1"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
)

// Reset while the left prompt is open. Choose right in the replacement.
// Both prompts support yes, but each also has one distinct answer.
func TestSelectionReset(t *testing.T) {
	for _, tc := range []struct {
		name, target    string
		retained, first int
	}{
		{"Record", "Record", 2, 1},
		{"history", "Record", 2, 1},
		{"BeginV2", "BeginV2", 2, 3},
		{"partial", "BeginV2", 1, 2},
		{"empty", "BeginV2", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, first := tc.target, tc.first
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := l.queue
			def := json.RawMessage(`{"version":2,"name":"Choose prompt","types":{"Decision":{"record":{"event":"string"}}},"input":"Decision","entry":{"to":"choose"},"budget":3,"nodes":[
 {"id":"choose","kind":"select","input":"Decision","returns":"Decision","signals":["left","right"],"timeoutSeconds":60,"routes":[{"when":"out.event == 'left'","to":"left"},{"to":"right"}]},
 {"id":"left","kind":"select","input":"Decision","returns":"Decision","signals":["yes","leftOnly"],"timeoutSeconds":60,"routes":[{"to":"done"}]},
 {"id":"right","kind":"select","input":"Decision","returns":"Decision","signals":["yes","rightOnly"],"timeoutSeconds":60,"routes":[{"to":"done"}]},
 {"id":"done","kind":"end","input":"Decision"}]}`)
			rev, err := l.saveRaw(l.ctx, def)
			must(err)
			input := ir.Value{Tag: "Decision", Data: map[string]any{"event": "start"}}
			raw, err := json.Marshal(input)
			must(err)
			l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, raw)
			var armed atomic.Bool
			entered, apply, reply := make(chan struct{}), make(chan struct{}), make(chan struct{})
			releaseApply := sync.OnceFunc(func() { close(apply) })
			releaseReply := sync.OnceFunc(func() { close(reply) })
			defer releaseApply()
			defer releaseReply()
			l.start(&activityHooks{hit: func(ctx context.Context, point faultlab.Point, attempt int) error {
				if !armed.Load() || point.Step != "Record/2/selecting" || attempt != 1 {
					return nil
				}
				gate := reply
				if point.Edge == "before" {
					close(entered)
					gate = apply
				}
				select {
				case <-gate:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}})
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: 2 * time.Minute}, "InterpretV2", runtime.RunV2{ID: id, Definition: def, Input: input})
			must(err)
			choice := func(step int, event string) []byte {
				t.Helper()
				body, err := json.Marshal(runtime.Selection{Step: step, Event: event})
				must(err)
				return body
			}
			post := func(body []byte, code int) {
				t.Helper()
				req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/selection", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				res := httptest.NewRecorder()
				l.api().ServeHTTP(res, req)
				t.Logf("body=%s HTTP=%d", body, res.Code)
				if res.Code != code {
					t.Fatal(res.Body.String())
				}
			}
			waitForPhase(t, l.ctx, l.server, id, "selecting", 0)
			post(choice(1, "left"), 200)
			left := waitForPhase(t, l.ctx, l.server, id, "selecting", 1)
			saved := choice(left, "yes")
			if tc.name == "history" {
				checkPromptHistory(l, run.GetRunID(), "left", true)
			}
			// Remove only the tail of this disposable run's event projection.
			l.exec("DELETE FROM events WHERE run_id=$1 AND step>$2", id, tc.retained)
			it := l.temporal.GetWorkflowHistory(l.ctx, id, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var point int64
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				if a := e.GetActivityTaskScheduledEventAttributes(); a != nil && a.ActivityType.Name == target {
					point = a.WorkflowTaskCompletedEventId
					break
				}
			}
			if point == 0 {
				t.Fatal("missing reset point")
			}
			sub, err := l.NATS.SubscribeSync("runs." + id + ".events")
			must(err)
			defer sub.Unsubscribe()
			must(l.NATS.Flush())
			res, err := l.temporal.ResetWorkflowExecution(l.ctx, &workflowservice.ResetWorkflowExecutionRequest{
				Namespace: "default", WorkflowExecution: &common.WorkflowExecution{WorkflowId: id, RunId: run.GetRunID()}, WorkflowTaskFinishEventId: point,
				RequestId: id + "-reset", Reason: "disposable selection experiment", ResetReapplyExcludeTypes: []enum.ResetReapplyExcludeType{enum.RESET_REAPPLY_EXCLUDE_TYPE_SIGNAL}})
			must(err)
			next := res.RunId
			prompt := func(node string, step int) runtime.Event {
				t.Helper()
				for {
					msg, err := sub.NextMsg(10 * time.Second)
					must(err)
					var e runtime.Event
					must(json.Unmarshal(msg.Data, &e))
					if e.TemporalRun != next || e.Phase != "selecting" {
						continue
					}
					if e.Call.ID != node || e.Call.Step != step {
						t.Fatal(e)
					}
					return e
				}
			}
			prompt("choose", first)
			armed.Store(tc.name == "history")
			if target == "Record" {
				post(choice(1, "right"), 409)
				// Drive the replacement's actual wait when the old SQL maximum
				// prevents the Studio route from targeting it.
				must(l.temporal.SignalWorkflow(l.ctx, id, next, "selection", runtime.Selection{Step: 1, Event: "right"}))
			} else {
				post(choice(first, "right"), 200)
			}
			if armed.Load() {
				select {
				case <-entered:
				case <-l.ctx.Done():
					t.Fatal(l.ctx.Err())
				}
				checkPromptHistory(l, next, "right", false)
				post(choice(2, "yes"), 409)
				releaseApply()
			}
			right := prompt("right", first+1)
			if armed.Load() {
				checkPromptHistory(l, next, "right", false)
			}
			var row, stored runtime.Event
			var data []byte
			must(l.DB.QueryRowContext(l.ctx, "SELECT payload FROM events WHERE run_id=$1 AND step=$2 AND phase='selecting'", id, first+1).Scan(&data))
			must(json.Unmarshal(data, &row))
			obj, err := l.Objects.GetObject(l.ctx, "workflow-io", right.Object, minio.GetObjectOptions{})
			must(err)
			defer obj.Close()
			must(json.NewDecoder(obj).Decode(&stored))
			t.Logf("step=%d SQL=%s object=%s", right.Call.Step, row.Call.ID, stored.Call.ID)
			if stored.TemporalRun != next || stored.Call.ID != "right" {
				t.Fatal(stored)
			}
			want := "rightOnly"
			if target == "Record" {
				if row.Call.ID != "left" || row.TemporalRun != run.GetRunID() {
					t.Fatal(row)
				}
				post(choice(2, "rightOnly"), 409)
				post(choice(2, "leftOnly"), 200)
			} else {
				if row.Call.ID != "right" || row.TemporalRun != next {
					t.Fatal(row)
				}
				post(choice(first+1, "leftOnly"), 409)
			}
			if bytes.Equal(saved, choice(first+1, "yes")) {
				post(saved, 200)
				want = "yes"
			} else {
				post(saved, 409)
				post(choice(first+1, "rightOnly"), 200)
			}
			releaseReply()
			var out ir.Value
			must(l.temporal.GetWorkflow(l.ctx, id, next).Get(l.ctx, &out))
			if armed.Load() {
				checkPromptHistory(l, next, "right", true)
			}
			var advanced runtime.Event
			must(l.DB.QueryRowContext(l.ctx, "SELECT payload FROM events WHERE run_id=$1 AND step=$2 AND phase='advanced'", id, first+1).Scan(&data))
			must(json.Unmarshal(data, &advanced))
			t.Logf("selecting=%s advanced=%s result=%v", row.Call.ID, advanced.Call.ID, out.Data["event"])
			if advanced.TemporalRun != next || advanced.Call.ID != "right" || advanced.Output == nil || advanced.Output.Data["event"] != want || out.Data["event"] != want {
				t.Fatal(out)
			}
		})
	}
}

// Only the test's two-branch graph has one selecting Record at step 2
// per execution. Read scheduled input separately from completion.
func checkPromptHistory(l *lab, run, node string, completed bool) {
	l.t.Helper()
	it := l.temporal.GetWorkflowHistory(l.ctx, l.queue, run, completed, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
	var scheduled int64
	var observed string
	var done bool
	for it.HasNext() {
		e, err := it.Next()
		if err != nil {
			l.t.Fatal(err)
		}
		if a := e.GetActivityTaskScheduledEventAttributes(); a != nil && a.ActivityType.Name == "Record" {
			var event runtime.Event
			if err := converter.GetDefaultDataConverter().FromPayloads(a.Input, &event); err != nil {
				l.t.Fatal(err)
			}
			if event.Call.Step == 2 && event.Phase == "selecting" {
				scheduled, observed = e.EventId, event.Call.ID
			}
		}
		if a := e.GetActivityTaskCompletedEventAttributes(); a != nil && a.ScheduledEventId == scheduled {
			done = true
			break
		}
	}
	l.t.Logf("history step=2 node=%s completed=%t", observed, done)
	if observed != node || done != completed {
		l.t.Fatal(node, completed, observed, done)
	}
}
