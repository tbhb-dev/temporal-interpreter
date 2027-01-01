package main

import (
	"testing"
	"time"

	common "go.temporal.io/api/common/v1"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

func TestUpdateReset(t *testing.T) {
	for _, mode := range []string{"reapply", "exclude", "exclude-reverse"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			w := worker.New(l.temporal, l.queue, worker.Options{})
			w.RegisterWorkflow(updateWait)
			must(w.Start())
			defer w.Stop()
			state := approvalWait{Invocation: "publish", Digest: "A", Generation: 1, Tick: 10}
			first := approvalCommand{"yes", "publish", "A", 1, 11}
			changed := first
			changed.Expires = 12
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: l.queue, TaskQueue: l.queue, WorkflowExecutionTimeout: time.Minute}, updateWait, state, false)
			must(err)
			query := func(id string) int {
				v, err := l.temporal.QueryWorkflow(l.ctx, l.queue, id, "wait")
				must(err)
				var q approvalWait
				must(v.Get(&q))
				if q.Applied == nil {
					return 0
				}
				return q.Applied.Expires
			}
			send := func(id, transport string, c approvalCommand) string {
				h, err := l.temporal.UpdateWorkflow(l.ctx, client.UpdateWorkflowOptions{WorkflowID: l.queue, RunID: id, UpdateID: transport, UpdateName: "approve", Args: []any{c}, WaitForStage: client.WorkflowUpdateStageCompleted})
				must(err)
				var got string
				must(h.Get(l.ctx, &got))
				return got
			}
			old := run.GetRunID()
			if old == "" || query(old) != 0 {
				t.Fatal(old)
			}
			// The original worker has initialized but no approval has been sent.
			it := l.temporal.GetWorkflowHistory(l.ctx, l.queue, old, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var point int64
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				if e.GetWorkflowTaskCompletedEventAttributes() != nil {
					point = e.EventId
				}
			}
			if point == 0 || send(old, first.ID, first) != "applied" || query(old) != 11 {
				t.Fatal(point)
			}
			must(l.temporal.SignalWorkflow(l.ctx, l.queue, old, "control", "finish"))
			must(run.Get(l.ctx, nil))
			req := &workflowservice.ResetWorkflowExecutionRequest{Namespace: "default", WorkflowExecution: &common.WorkflowExecution{WorkflowId: l.queue, RunId: old}, WorkflowTaskFinishEventId: point, RequestId: l.queue + "-reset", Reason: "disposable Update receipt trial", ResetReapplyExcludeTypes: []enum.ResetReapplyExcludeType{enum.RESET_REAPPLY_EXCLUDE_TYPE_SIGNAL}}
			if mode != "reapply" {
				req.ResetReapplyExcludeTypes = append(req.ResetReapplyExcludeTypes, enum.RESET_REAPPLY_EXCLUDE_TYPE_UPDATE)
			}
			res, err := l.temporal.ResetWorkflowExecution(l.ctx, req)
			must(err)
			next := res.RunId
			if next == "" || next == old {
				t.Fatal(next)
			}
			before := query(next)
			a, b := changed, first
			if mode == "exclude-reverse" {
				a, b = b, a
			}
			one, two := send(next, a.ID, a), send(next, b.ID, b)
			after := query(next)
			check11, check12 := send(next, "bound-11", first), send(next, "bound-12", changed)
			var original string
			must(l.temporal.GetWorkflowUpdateHandle(client.GetWorkflowUpdateHandleOptions{WorkflowID: l.queue, RunID: old, UpdateID: first.ID}).Get(l.ctx, &original))
			must(l.temporal.SignalWorkflow(l.ctx, l.queue, next, "control", "finish"))
			var final approvalWait
			must(l.temporal.GetWorkflow(l.ctx, l.queue, next).Get(l.ctx, &final))
			t.Logf("before=%d replies=%q,%q after=%d independent=%q,%q original=%q", before, one, two, after, check11, check12, original)
			wantBefore, wantAfter := 0, a.Expires
			if mode == "reapply" {
				wantBefore, wantAfter = 11, 11
			}
			want11, want12 := "already applied", "conflict"
			if wantAfter == 12 {
				want11, want12 = want12, want11
			}
			if before != wantBefore || after != wantAfter || one != "applied" || two != "applied" || original != "applied" || check11 != want11 || check12 != want12 || final.Applied == nil || final.Applied.Expires != after {
				t.Fatal("unexpected reset state", final)
			}
		})
	}
}

// Replay the same wake against retained or partially restored domain records.
// The wake carries only the ID, so reusing its slot can change its meaning.
func TestInboxReset(t *testing.T) {
	for _, tc := range []struct {
		mode, changed, result, original string
		expiry                          int
	}{
		{"retained", "conflict", "applied", "applied", 11},
		{"receipt-only", "conflict", "applied", "applied", 0},
		{"state-only", "received", "conflict", "conflict", 11},
		{"neither", "received", "applied", "conflict", 12},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			submit, apply := approvalInbox(t, l, approvalWait{Invocation: "publish", Digest: "A", Generation: 1, Tick: 10})
			w := worker.New(l.temporal, l.queue, worker.Options{})
			w.RegisterWorkflow(inboxWait)
			w.RegisterActivityWithOptions(apply, activity.RegisterOptions{Name: "apply"})
			must(w.Start())
			defer w.Stop()
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: l.queue, TaskQueue: l.queue, WorkflowExecutionTimeout: time.Minute}, inboxWait)
			must(err)
			old := run.GetRunID()
			waitForTimer(t, l.ctx, l.temporal, l.queue, old, enum.EVENT_TYPE_WORKFLOW_TASK_COMPLETED)
			it := l.temporal.GetWorkflowHistory(l.ctx, l.queue, old, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var point int64
			for it.HasNext() {
				e, err := it.Next()
				must(err)
				if e.GetWorkflowTaskCompletedEventAttributes() != nil {
					point = e.EventId
				}
			}
			first := approvalCommand{"yes", "publish", "A", 1, 11}
			if old == "" || point == 0 || submit(first) != "received" {
				t.Fatal(old, point)
			}
			for _, key := range []string{first.ID, "finish"} {
				must(l.temporal.SignalWorkflow(l.ctx, l.queue, old, "wake", key))
			}
			var original string
			must(run.Get(l.ctx, &original))
			if original != "applied" || submit(first) != "applied" {
				t.Fatal(original)
			}
			if tc.mode == "neither" || tc.mode == "state-only" {
				l.exec("DELETE FROM inbox")
			}
			if tc.mode == "neither" || tc.mode == "receipt-only" {
				l.exec(`UPDATE waiting SET state=state-'Applied'`)
			}
			changed := first
			changed.Expires = 12
			receipt := submit(changed)
			// No new signals. Both the key and finish come from the old history.
			res, err := l.temporal.ResetWorkflowExecution(l.ctx, &workflowservice.ResetWorkflowExecutionRequest{
				Namespace: "default", WorkflowExecution: &common.WorkflowExecution{WorkflowId: l.queue, RunId: old}, WorkflowTaskFinishEventId: point, RequestId: l.queue + "-reset", Reason: "disposable inbox recovery trial",
			})
			must(err)
			if res.RunId == "" || res.RunId == old {
				t.Fatal(res)
			}
			var result string
			must(l.temporal.GetWorkflow(l.ctx, l.queue, res.RunId).Get(l.ctx, &result))
			var expiry, deliveries int
			must(l.DB.QueryRowContext(l.ctx, `SELECT coalesce((state#>>'{Applied,Expires}')::int,0), deliveries FROM waiting CROSS JOIN inbox`).Scan(&expiry, &deliveries))
			retry := submit(first)
			t.Logf("changed=%s result=%s expiry=%d original retry=%s deliveries=%d", receipt, result, expiry, retry, deliveries)
			count := 2
			if receipt == "received" {
				count = 1
			}
			if receipt != tc.changed || result != tc.result || expiry != tc.expiry || retry != tc.original || deliveries != count {
				t.Fatal("unexpected inbox recovery")
			}
		})
	}
}
