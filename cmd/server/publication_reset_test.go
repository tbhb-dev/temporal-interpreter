package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	common "go.temporal.io/api/common/v1"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
)

// Reset only the completed, uniquely named fixture execution. Discover
// reset points from its own Activity schedules rather than fixed event IDs.
func TestPublicationReset(t *testing.T) {
	for _, tc := range []struct {
		mode, activity      string
		gets, reviews, rows int
		returned, archive   string
	}{
		{"begin", "BeginV2", 2, 2, 2, "2", "1"},
		{"publish", "InvokeV2", 2, 2, 1, "2", "2"},
		{"record", "Record", 1, 1, 1, "1", "1"},
		{"fresh", "InvokeV2", 2, 1, 1, "1", "1"},
		{"reserved", "InvokeV2", 2, 1, 1, "1", "1"},
	} {
		mode := tc.mode
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
				{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"},
			}})
			must(err)
			srv := httptest.NewServer(h)
			defer srv.Close()
			pub := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: mode == "reserved"}
			run := startPublisher(l, pub, true)()
			var original ir.Value
			must(run.Get(l.ctx, &original))
			if fmt.Sprint(original.Data["review"]) != "1" {
				t.Fatal(original)
			}
			if mode == "fresh" {
				must(h.Apply(simhub.Step{Op: "sync"}))
			}
			resetID, point := resetPublication(t, l, run, tc.activity)
			var result ir.Value
			must(l.temporal.GetWorkflow(l.ctx, run.GetID(), resetID).Get(l.ctx, &result))
			var rows int
			var dbRun, dbReview, key string
			must(l.DB.QueryRowContext(l.ctx, `SELECT count(*) OVER (),payload->>'temporalRun',
 payload#>>'{output,data,review}',payload->>'object' FROM events
 WHERE run_id=$1 AND phase='completed' ORDER BY step LIMIT 1`, run.GetID()).Scan(&rows, &dbRun, &dbReview, &key))
			obj, err := l.Objects.GetObject(l.ctx, "workflow-io", key, minio.GetObjectOptions{})
			must(err)
			defer obj.Close()
			var stored runtime.Event
			must(json.NewDecoder(obj).Decode(&stored))
			if stored.Output == nil {
				t.Fatal(stored)
			}
			archive := fmt.Sprint(stored.Output.Data["review"])
			got := fmt.Sprint(result.Data["review"])
			snap := h.Snapshot()
			gets := 0
			for _, call := range snap.Calls {
				if call.Method == "GET" {
					gets++
				}
			}
			total := len(snap.Truth.Reviews[7])
			t.Logf("point=%d GETs=%d reviews=%d returned=%s completed=%d firstSQL=%s firstObject=%s replaced=%t", point, gets, total, got, rows, dbReview, archive, stored.TemporalRun == resetID)
			objectRun := resetID
			if mode == "begin" {
				objectRun = run.GetRunID()
				var second string
				must(l.DB.QueryRowContext(l.ctx, `SELECT payload#>>'{output,data,review}' FROM events
 WHERE run_id=$1 AND phase='completed' AND payload->>'temporalRun'=$2`, run.GetID(), resetID).Scan(&second))
				if second != got {
					t.Fatal(second, got)
				}
			}
			if gets != tc.gets || total != tc.reviews || got != tc.returned || rows != tc.rows || dbRun != run.GetRunID() || dbReview != "1" || stored.TemporalRun != objectRun || archive != tc.archive {
				t.Fatal("unexpected reset evidence", result, stored)
			}
		})
	}
}

func resetPublication(t *testing.T, l *lab, run client.WorkflowRun, target string) (string, int64) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	history := l.temporal.GetWorkflowHistory(l.ctx, run.GetID(), run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
	var point int64
	var invoked bool
	for history.HasNext() {
		event, err := history.Next()
		must(err)
		a := event.GetActivityTaskScheduledEventAttributes()
		if a == nil {
			continue
		}
		name := a.ActivityType.Name
		if name == "InvokeV2" {
			invoked = true
		}
		if name == target && (name != "Record" || invoked) {
			point = a.WorkflowTaskCompletedEventId
			break
		}
	}
	if point == 0 || run.GetRunID() == "" || run.GetID() != l.queue+"-1" {
		t.Fatal("missing fixture reset point")
	}
	reset, err := l.temporal.ResetWorkflowExecution(l.ctx, &workflowservice.ResetWorkflowExecutionRequest{
		Namespace: "default", WorkflowExecution: &common.WorkflowExecution{WorkflowId: run.GetID(), RunId: run.GetRunID()},
		WorkflowTaskFinishEventId: point, RequestId: l.queue + "-reset", Reason: "disposable publication experiment",
	})
	must(err)
	if reset.RunId == "" || reset.RunId == run.GetRunID() {
		t.Fatal(reset)
	}

	return reset.RunId, point
}

// Force an Activity retry and then a reset. All GETs are frozen empty.
func TestResetToken(t *testing.T) {
	for _, tc := range []struct {
		key              string
		request, reviews int
	}{
		{"token", 8, 2}, {"step", 8, 1}, {"request", 8, 1},
		{"token", 9, 2}, {"step", 9, 1}, {"request", 9, 2},
	} {
		t.Run(fmt.Sprintf("%s/R%d", tc.key, tc.request), func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
				{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"},
			}})
			must(err)
			srv := httptest.NewServer(h)
			defer srv.Close()
			pub := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true}
			var request atomic.Int32
			request.Store(8)
			l.exec("CREATE TABLE attempts(n serial, token text, step int, attempt int, request int)")
			start := startPublication(l, func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				attempt := activity.GetInfo(ctx).Attempt
				n := request.Load()
				var seq int
				if err := l.DB.QueryRowContext(ctx, "INSERT INTO attempts(token,step,attempt,request) VALUES($1,$2,$3,$4) RETURNING n", c.Token, c.Step, attempt, n).Scan(&seq); err != nil {
					return ir.Result{}, err
				}
				key := c.Token
				switch tc.key {
				case "step":
					key = fmt.Sprintf("%s/%d", id, c.Step)
				case "request":
					key = fmt.Sprintf("R%d", n)
				}
				r, err := pub.publish(ctx, key)
				if err == nil && seq == 1 {
					return ir.Result{}, errors.New("interrupt after storing receipt")
				}
				return r, err
			}, true)
			run := start()
			var out ir.Value
			must(run.Get(l.ctx, &out))
			if fmt.Sprint(out.Data["review"]) != "1" {
				t.Fatal(out)
			}
			request.Store(int32(tc.request))
			reset, _ := resetPublication(t, l, run, "InvokeV2")
			var next ir.Value
			must(l.temporal.GetWorkflow(l.ctx, run.GetID(), reset).Get(l.ctx, &next))
			var steps, tokens, originalTokens int
			var attempts, requests string
			must(l.DB.QueryRowContext(l.ctx, `SELECT count(DISTINCT step),count(DISTINCT token), count(DISTINCT token) FILTER (WHERE n<3),
 string_agg(attempt::text,',' ORDER BY n),string_agg(request::text,',' ORDER BY n) FROM attempts`).Scan(&steps, &tokens, &originalTokens, &attempts, &requests))
			count := len(h.Snapshot().Truth.Reviews[7])
			t.Logf("steps=%d tokens=%d attempts=%s requests=%s reviews=%d result=%v", steps, tokens, attempts, requests, count, next.Data["review"])
			if steps != 1 || originalTokens != 1 || tokens != 2 || attempts != "1,2,1" || requests != fmt.Sprintf("8,8,%d", tc.request) || count != tc.reviews || fmt.Sprint(next.Data["review"]) != fmt.Sprint(tc.reviews) {
				t.Fatal(next)
			}
		})
	}
}
