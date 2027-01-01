package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	common "go.temporal.io/api/common/v1"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
)

type pinnedDecision struct {
	client.Client
	runID string
}

func (p pinnedDecision) SignalWorkflow(ctx context.Context, id, _ string, name string, arg any) error {
	return p.Client.SignalWorkflow(ctx, id, p.runID, name, arg)
}

func TestApprovalReset(t *testing.T) {
	for _, mode := range []string{"reapply", "exclude", "held", "bound", "begin"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := l.queue
			def := json.RawMessage(`{"version":2,"name":"One gate","types":{"Key":{"record":{"id":"string"}}},"input":"Key","entry":{"to":"gate"},"budget":2,"nodes":[
 {"id":"gate","kind":"approval","input":"Key","routes":[{"to":"done"}]},
 {"id":"done","kind":"end","input":"Key"}]}`)
			rev, err := l.saveRaw(l.ctx, def)
			must(err)
			input := ir.Value{Tag: "Key", Data: map[string]any{"id": id}}
			data, err := json.Marshal(input)
			must(err)
			l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, data)
			l.start()
			real := l.temporal
			run, err := real.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, "InterpretV2", runtime.RunV2{ID: id, Definition: def, Input: input})
			must(err)
			step := waitForPhase(t, l.ctx, l.server, id, "waiting", 0)
			api := l.api()
			post := func(n int, approve bool, want int) {
				t.Helper()
				raw, err := json.Marshal(runtime.Decision{Step: n, Approved: approve})
				must(err)
				req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/decision", bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				api.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Fatal(rec.Code, rec.Body.String())
				}
			}
			var next string
			var waiting runtime.Event
			reset := func() {
				post(step, true, 200)
				must(run.Get(l.ctx, nil))
				sub, err := l.NATS.SubscribeSync("runs." + id + ".events")
				must(err)
				defer sub.Unsubscribe()
				must(l.NATS.Flush())
				target := "Record"
				if mode == "begin" {
					target = "BeginV2"
				}
				it := real.GetWorkflowHistory(l.ctx, id, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
				var point int64
				for it.HasNext() {
					e, err := it.Next()
					must(err)
					if a := e.GetActivityTaskScheduledEventAttributes(); a != nil && a.ActivityType.Name == target {
						point = a.WorkflowTaskCompletedEventId
						break
					}
				}
				if point == 0 || run.GetRunID() == "" {
					t.Fatal("missing reset point")
				}
				req := &workflowservice.ResetWorkflowExecutionRequest{Namespace: "default", WorkflowExecution: &common.WorkflowExecution{WorkflowId: id, RunId: run.GetRunID()}, WorkflowTaskFinishEventId: point, RequestId: id + "-reset", Reason: "disposable approval experiment"}
				if mode == "exclude" || mode == "held" || mode == "bound" {
					req.ResetReapplyExcludeTypes = []enum.ResetReapplyExcludeType{enum.RESET_REAPPLY_EXCLUDE_TYPE_SIGNAL}
				}
				res, err := real.ResetWorkflowExecution(l.ctx, req)
				must(err)
				next = res.RunId
				if next == "" || next == run.GetRunID() {
					t.Fatal(next)
				}
				msg, err := sub.NextMsg(10 * time.Second)
				must(err)
				must(json.Unmarshal(msg.Data, &waiting))
				if waiting.TemporalRun != next || waiting.Phase != "waiting" {
					t.Fatal(waiting)
				}
				if mode == "begin" {
					if waiting.Call.Step <= step {
						t.Fatal(waiting.Call.Step)
					}
					post(step, false, 409)
					post(waiting.Call.Step, true, 200)
				} else if mode != "reapply" {
					if waiting.Call.Step != step {
						t.Fatal(waiting.Call.Step)
					}
					post(step, false, 409)
				}
			}
			if mode == "held" || mode == "bound" {
				// Both declines pass the HTTP check in the original run.
				target, code := real, 200
				if mode == "bound" {
					target, code = pinnedDecision{real, run.GetRunID()}, 400
				}
				l.temporal = heldDecision{target, func() {
					l.temporal = real
					reset()
				}}
				post(step, false, code)
				if mode == "bound" {
					must(real.SignalWorkflow(l.ctx, id, next, "decision", runtime.Decision{Step: step, Approved: true}))
				}
			} else {
				reset()
				if mode == "exclude" {
					must(real.SignalWorkflow(l.ctx, id, next, "decision", runtime.Decision{Step: step, Approved: false}))
				}
			}
			err = real.GetWorkflow(l.ctx, id, next).Get(l.ctx, nil)
			declined := mode == "exclude" || mode == "held"
			if declined {
				if err == nil || !strings.Contains(err.Error(), "declined") {
					t.Fatal(err)
				}
			} else {
				must(err)
			}
			it := real.GetWorkflowHistory(l.ctx, id, next, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var votes []runtime.Decision
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				if sig := e.GetWorkflowExecutionSignaledEventAttributes(); sig != nil && sig.SignalName == "decision" {
					var d runtime.Decision
					must(converter.GetDefaultDataConverter().FromPayloads(sig.Input, &d))
					votes = append(votes, d)
				}
			}
			var status string
			must(l.DB.QueryRowContext(l.ctx, "SELECT status FROM runs WHERE id=$1", id).Scan(&status))
			t.Logf("wait=%d votes=%+v declined=%t SQL=%s", waiting.Call.Step, votes, declined, status)
			count := 1
			if mode == "begin" {
				count = 2
				if len(votes) != 2 || votes[0] != (runtime.Decision{Step: step, Approved: true}) {
					t.Fatal(votes)
				}
			}
			if status != "completed" || len(votes) != count || votes[count-1].Step != waiting.Call.Step || votes[count-1].Approved == declined {
				t.Fatal(status, votes)
			}
		})
	}
}
