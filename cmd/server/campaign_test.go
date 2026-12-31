package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tbhb-dev/faultlab"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
)

// Instrument the actual activity handler, outside workflow replay. The
// observer survives worker loss and never copies activity payloads.
type activityHooks struct {
	interceptor.WorkerInterceptorBase
	hit func(context.Context, faultlab.Point, int) error
}
type observedActivity struct {
	interceptor.ActivityInboundInterceptorBase
	hooks *activityHooks
}

func (h *activityHooks) InterceptActivity(_ context.Context, next interceptor.ActivityInboundInterceptor) interceptor.ActivityInboundInterceptor {
	a := &observedActivity{hooks: h}
	a.Next = next
	return a
}
func (a *observedActivity) ExecuteActivity(ctx context.Context, in *interceptor.ExecuteActivityInput) (any, error) {
	info := activity.GetInfo(ctx)
	step := info.ActivityType.Name
	for _, arg := range in.Args {
		switch v := arg.(type) {
		case runtime.Event:
			step = fmt.Sprintf("Record/%d/%s", v.Call.Step, v.Phase)
		case ir.Call:
			step = fmt.Sprintf("InvokeV2/%d/%s", v.Step, v.Activity)
		}
	}
	hit := func(edge string) error {
		return a.hooks.hit(ctx, faultlab.Point{Step: step, Edge: edge}, int(info.Attempt))
	}
	if err := hit("before"); err != nil {
		return nil, err
	}
	result, err := a.Next.ExecuteActivity(ctx, in)
	if err == nil {
		err = hit("after")
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Only this disposable child may exit at a crash point. Its supervisor
// supplies a loopback simulator and records the hit before replying.
func TestCampaignWorker(t *testing.T) {
	key := crashSchema(t)
	if key == "" {
		t.Skip("campaign subprocess")
	}
	base := os.Getenv("DURABILITY_START_FAULT")
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(base) {
		t.Fatal("expected local campaign supervisor")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	l := &lab{server: connectDurability(t, ctx, key), ctx: ctx, t: t, queue: key}
	registerPost(l, base, false)
	l.start(&activityHooks{hit: func(ctx context.Context, p faultlab.Point, attempt int) error {
		data, err := json.Marshal(faultlab.Event{Point: p, Attempt: attempt})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", base+"/hit", bytes.NewReader(data))
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNoContent:
			return nil
		case http.StatusConflict:
			os.Exit(71)
		case http.StatusServiceUnavailable:
			return faultlab.ErrLostReply
		}
		return fmt.Errorf("supervisor returned %d", resp.StatusCode)
	}})
	<-ctx.Done()
	t.Fatal("injection not reached")
}

const campaignHead = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// A single writer, one intended comment and current reads. Reconciliation
// by actor and commit is deliberately limited to this empty fixture PR.
func registerPost(l *lab, base string, blind bool) {
	types := ir.Types{"Key": {Record: ir.Fields{"id": "string"}}, "State": {Record: ir.Fields{"phase": "string", "review": "int"}}}
	l.register("PostReview", types, "Key", ir.ExternalEffect, func(_ *runtime.Store, ctx context.Context, _ string, _ ir.Call) (ir.Result, error) {
		path := base + "/repos/demo/orbit/pulls/7/reviews"
		request := func(method string, dst any) error {
			body := ""
			if method == "POST" {
				body = `{"event":"COMMENT","commit_id":"` + campaignHead + `"}`
			}
			req, err := http.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
			if err != nil {
				return err
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode/100 != 2 {
				return fmt.Errorf("review %s: %d", method, resp.StatusCode)
			}
			return json.NewDecoder(resp.Body).Decode(dst)
		}
		var posted simhub.Review
		if !blind {
			var reviews []simhub.Review
			if err := request("GET", &reviews); err != nil {
				return ir.Result{}, err
			}
			for _, r := range reviews {
				if r.User["login"] == "fixture" && r.Commit == campaignHead && r.State == "COMMENTED" {
					posted = r
					break
				}
			}
		}
		if posted.ID == 0 {
			if err := request("POST", &posted); err != nil {
				return ir.Result{}, err
			}
		}
		return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": "posted", "review": posted.ID}}}, nil
	})
}

func runPublication(t *testing.T, s faultlab.Schedule, blind bool) faultlab.Report {
	t.Helper()
	trial, err := faultlab.New(s)
	if err != nil {
		t.Fatal(err)
	}
	hub, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, Branch: "feature", SHA: campaignHead}}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/repos/", hub)
	mux.HandleFunc("POST /hit", func(w http.ResponseWriter, r *http.Request) {
		var e faultlab.Event
		if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
			w.WriteHeader(400)
			return
		}
		switch trial.Hit(r.Context(), e.Point, e.Attempt) {
		case nil:
			w.WriteHeader(http.StatusNoContent)
		case faultlab.ErrCrash:
			w.WriteHeader(http.StatusConflict)
		case faultlab.ErrLostReply:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(500)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	l := newLab(t)
	registerPost(l, srv.URL, blind)
	graph := l.graph("post-review", l.queue)
	run := l.wake(graph)
	crashes := 0
	for _, f := range s.Faults {
		if f.Kind == faultlab.Crash {
			if crashes != 0 || blind {
				t.Fatal("one worker crash per guarded trial")
			}
			crashProcess(t, l.ctx, l.queue, srv.URL, "TestCampaignWorker")
			crashes++
		}
	}
	l.start(&activityHooks{hit: trial.Hit})
	var result ir.Value
	err = run.Get(l.ctx, &result)
	var failures []string
	if err != nil || result.Data["phase"] != "posted" {
		failures = append(failures, "completion")
		t.Log("workflow result", result, err)
	}
	snap := hub.Snapshot()
	writes := 0
	for _, c := range snap.Calls {
		if c.Committed {
			writes++
		}
	}
	if writes != 1 || len(snap.Truth.Reviews[7]) != 1 {
		failures = append(failures, "one-review")
	}
	if writes == 1 && fmt.Sprint(result.Data["review"]) != "1" {
		failures = append(failures, "receipt")
	}
	_, scheduled, events := wakeCost(l, run)
	var done int
	if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM events WHERE run_id=$1 AND phase='completed'", graph.ID).Scan(&done); err != nil {
		t.Fatal(err)
	}
	if done != 1 {
		failures = append(failures, "one-completion")
	}
	report := trial.Report(map[string]int{"writes": writes, "calls": len(snap.Calls), "completions": done, "scheduled": scheduled, "history": events, "worker_exits": crashes}, failures...)
	// A claimed injection is insufficient evidence of actual redelivery.
	for _, f := range s.Faults {
		if f.Kind != faultlab.Delay && !slices.ContainsFunc(report.Trace, func(e faultlab.Event) bool {
			return e.Step == f.Step && e.Edge == "after" && e.Attempt > 1
		}) {
			report.Failures = append(report.Failures, "missing-retry")
		}
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("FAULTLAB %s", data)
	return report
}

func TestActivityCampaign(t *testing.T) {
	if path := os.Getenv("FAULTLAB_REPLAY"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var s faultlab.Schedule
		if err = json.Unmarshal(raw, &s); err != nil || len(s.Faults) == 0 {
			t.Fatal("expected a nonempty schedule", err)
		}
		if r := runPublication(t, s, false); !r.Passed() {
			t.Fatal(r)
		}
		return
	}
	base := runPublication(t, faultlab.Schedule{}, false)
	if !base.Passed() || len(base.Trace) != 2*base.Counts["scheduled"] {
		t.Fatal("incomplete discovery", base)
	}
	plans, err := faultlab.Singles(base, 17, faultlab.Crash, faultlab.LostReply, faultlab.Delay)
	if err != nil {
		t.Fatal(err)
	}
	// Bound local worker processes even when go test uses all host cores.
	slots := make(chan struct{}, 3)
	for _, s := range plans {
		f := s.Faults[0]
		t.Run(string(f.Kind)+"/"+f.Step+"/"+f.Edge, func(t *testing.T) {
			t.Parallel()
			slots <- struct{}{}
			t.Cleanup(func() { <-slots })
			r := runPublication(t, s, false)
			if !r.Passed() {
				t.Fatal(r)
			}
		})
	}
}

// A deliberately blind retry is a negative control. Each replay owns a
// clean schema, workflow, queue and simulator including during shrinking.
func TestShrinkPublication(t *testing.T) {
	plan := faultlab.Schedule{Seed: 17, Faults: []faultlab.Fault{
		{Point: faultlab.Point{Step: "BeginV2", Edge: "before"}, Kind: faultlab.Delay, Millis: 20},
		{Point: faultlab.Point{Step: "InvokeV2/1/PostReview", Edge: "after"}, Kind: faultlab.LostReply},
		{Point: faultlab.Point{Step: "Record/2/completed", Edge: "before"}, Kind: faultlab.Delay, Millis: 20},
	}}
	replay := func(s faultlab.Schedule) faultlab.Report { return runPublication(t, s, true) }
	small, err := faultlab.Shrink(replay(plan), "one-review", replay)
	if err != nil || !slices.Equal(small.Schedule.Faults, plan.Faults[1:2]) || small.Counts["writes"] != 2 || small.Counts["completions"] != 1 {
		t.Fatal("did not isolate a duplicate write", small, err)
	}
	if guarded := runPublication(t, small.Schedule, false); !guarded.Passed() {
		t.Fatal(guarded)
	}
}
