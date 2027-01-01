package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	common "go.temporal.io/api/common/v1"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
)

// Reset while the left prompt is open. Choose right in the replacement.
// Both prompts support yes, but each also has one distinct answer.
func TestSelectionReset(t *testing.T) {
	for _, target := range []string{"Record", "BeginV2"} {
		t.Run(target, func(t *testing.T) {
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
			l.start()
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: 2 * time.Minute}, "InterpretV2", runtime.RunV2{ID: id, Definition: def, Input: input})
			must(err)
			post := func(step int, event string, code int) {
				t.Helper()
				body, err := json.Marshal(runtime.Selection{Step: step, Event: event})
				must(err)
				req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/selection", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				res := httptest.NewRecorder()
				l.api().ServeHTTP(res, req)
				t.Logf("step=%d event=%s HTTP=%d", step, event, res.Code)
				if res.Code != code {
					t.Fatal(res.Body.String())
				}
			}
			waitForPhase(t, l.ctx, l.server, id, "selecting", 0)
			post(1, "left", 200)
			waitForPhase(t, l.ctx, l.server, id, "selecting", 1)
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
			first := 1
			if target == "BeginV2" {
				first = 3
			}
			prompt("choose", first)
			if first == 1 {
				post(1, "right", 409)
				// Drive the replacement's actual wait when the old SQL maximum
				// prevents the Studio route from targeting it.
				must(l.temporal.SignalWorkflow(l.ctx, id, next, "selection", runtime.Selection{Step: 1, Event: "right"}))
			} else {
				post(first, "right", 200)
			}
			right := prompt("right", first+1)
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
			if first == 1 {
				if row.Call.ID != "left" || row.TemporalRun != run.GetRunID() {
					t.Fatal(row)
				}
				post(2, "rightOnly", 409)
				post(2, "leftOnly", 200)
				post(2, "yes", 200)
				want = "yes"
			} else {
				if row.Call.ID != "right" || row.TemporalRun != next {
					t.Fatal(row)
				}
				post(2, "yes", 409)
				post(4, "leftOnly", 409)
				post(4, "rightOnly", 200)
			}
			var out ir.Value
			must(l.temporal.GetWorkflow(l.ctx, id, next).Get(l.ctx, &out))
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
