package main

import (
	"context"
	"os"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

// Let the original activity outlive its heartbeat. The second delivery must
// join the graph normally, then reject the old worker's late success.
func TestTurnHeartbeatLoss(t *testing.T) {
	ctx, s, key := durabilityHost(t)
	fixtureRepo(t, ctx)
	raw, err := os.ReadFile("../../examples/factory.json")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.saveRaw(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	w := worker.New(s.temporal, key, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(s.BeginV2)
	w.RegisterActivity(s.Record)
	var launches, retries atomic.Int32
	release, unblock := context.WithCancel(ctx)
	returned := make(chan string, 2)
	invoke := func(task context.Context, id string, c ir.Call) (question.Result, error) {
		if !(id == key+"build" && c.Activity == "BuildPatch" || id == key+"vote" && c.Activity == "ReviewPatch" && c.ID == "claude") {
			return s.InvokeV2(task, id, c)
		}
		attempt := activity.GetInfo(task).Attempt
		if attempt == 2 {
			retries.Add(1)
		}
		stall := func() {
			launches.Add(1)
			<-release.Done()
		}
		result, err := review.Execute(task, s.DB, id, c, func(context.Context, review.Record) (review.Reply, error) {
			stall()
			return review.Reply{Verdict: "approve"}, nil
		}, func(context.Context, review.Record) (review.Evidence, error) {
			stall()
			return review.Evidence{Round: review.Round{Source: "late", Digest: "late", Patch: "late"}}, nil
		})
		if attempt == 1 {
			returned <- id
		}
		return result, err
	}
	w.RegisterActivityWithOptions(invoke, activity.RegisterOptions{Name: "InvokeV2"})
	if err := w.Start(); err != nil {
		unblock()
		t.Fatal(err)
	}
	defer w.Stop()
	defer unblock()
	s.temporal = crashClient{s.temporal, key, ""}
	ids := []string{key + "build", key + "vote"}
	for _, id := range ids {
		if err = s.startV2(ctx, id, rev, raw, ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}, "fixture"); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range ids {
		waitForPhase(t, ctx, s, id, "sleeping", 0)
	}
	unblock()
	for range ids {
		select {
		case <-returned:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if launches.Load() != 2 || retries.Load() != 2 {
		t.Fatal(launches.Load(), retries.Load())
	}
	for _, id := range ids {
		var state review.Record
		var body []byte
		err = s.DB.QueryRowContext(ctx, `SELECT r.state FROM reviews r JOIN questions q ON r.question_id=q.run_id WHERE r.run_id=$1`, id).Scan(&body)
		if err != nil {
			t.Fatal(err)
		}
		if err = ir.Decode(body, &state); err != nil {
			t.Fatal(err)
		}
		if state.Stage != "Asking" || state.Counted || state.Factory.Pending != "" {
			t.Fatal(state)
		}
		if id == key+"build" && len(state.Factory.Rounds) != 0 || id == key+"vote" && state.Votes["claude"].Verdict != "unavailable" {
			t.Fatal(state)
		}
		if err = s.temporal.CancelWorkflow(ctx, id, ""); err != nil {
			t.Fatal(err)
		}
		if err = s.temporal.GetWorkflow(ctx, id, "").Get(ctx, nil); !temporal.IsCanceledError(err) {
			t.Fatal(err)
		}
		t.Log(id, state.Stage, state.Note)
	}
}
