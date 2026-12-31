package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// The second pass crosses an approval and a real pinned child. Deliver a
// business command while that child is running and duplicate its wake.
func TestQuestionRollover(t *testing.T) {
	ctx, s, id := durabilityHost(t)
	r := openQuestion(t, ctx, s, id)
	r.PassLimit = 2
	var g ir.Graph
	if err := ir.Decode(r.Definition, &g); err != nil {
		t.Fatal(err)
	}
	child := ir.Graph{Version: 2, Name: "Echo", Input: "Snapshot", Budget: 1, Types: g.Types, Entry: ir.Route{To: "done"}, Nodes: []ir.Node{{ID: "done", Kind: "end", Input: "Snapshot"}}}
	raw, err := json.Marshal(child)
	if err != nil {
		t.Fatal(err)
	}
	ref, _, err := ir.Revision(raw)
	if err != nil {
		t.Fatal(err)
	}
	g.Library = map[string]json.RawMessage{ref: raw}
	routes := g.Nodes[0].Routes
	routes[len(routes)-1].To = "gate"
	g.Nodes = append(g.Nodes, ir.Node{ID: "gate", Kind: "approval", Input: "Snapshot", Routes: []ir.Route{{To: "echo"}}}, ir.Node{ID: "echo", Kind: "call", Input: "Snapshot", Returns: "Snapshot", Revision: ref, Routes: []ir.Route{{To: "sleep"}}})
	r.Definition, err = json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ir.Compile(r.Definition, review.Registry()); err != nil {
		t.Fatal(err)
	}
	revision, err := s.saveRaw(ctx, r.Definition)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.ExecContext(ctx, "UPDATE runs SET revision=$2 WHERE id=$1", id, revision); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}, 1), make(chan struct{})
	start := func() worker.Worker {
		w := worker.New(s.temporal, id, worker.Options{})
		w.RegisterWorkflow(runtime.InterpretV2)
		w.RegisterWorkflow(runtime.Partition)
		w.RegisterActivity(s.BeginV2)
		w.RegisterActivity(s.Record)
		w.RegisterActivity(s.RecordPartition)
		w.RegisterActivity(s.InvokeV2)
		w.RegisterActivityWithOptions(func(ctx context.Context, child ir.Child, input ir.Value) (hierarchy.Attempt, error) {
			select {
			case entered <- struct{}{}:
			case <-ctx.Done():
				return hierarchy.Attempt{}, ctx.Err()
			}
			select {
			case <-release:
				return hierarchy.Eval(ctx, child, input)
			case <-ctx.Done():
				return hierarchy.Attempt{}, ctx.Err()
			}
		}, activity.RegisterOptions{Name: "Eval"})
		if err := w.Start(); err != nil {
			t.Fatal(err)
		}
		return w
	}
	first := start()
	run, err := s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: 90 * time.Second}, runtime.InterpretV2, r)
	if err != nil {
		first.Stop()
		t.Fatal(err)
	}
	old := run.GetRunID()
	sleep := waitForPhase(t, ctx, s, id, "sleeping", 0)
	first.Stop()
	signal := func(name string, value any) {
		if err := s.temporal.SignalWorkflow(ctx, id, "", name, value); err != nil {
			t.Fatal(err)
		}
	}
	signal("wake", true)
	second := start()
	defer second.Stop()
	gate := waitForPhase(t, ctx, s, id, "waiting", sleep)
	// Stale decisions never authorize this visit.
	signal("decision", runtime.Decision{Step: gate - 1, Approved: false})
	signal("decision", runtime.Decision{Step: gate, Approved: true})
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for i := 0; i < 2; i++ {
		fresh, err := question.Submit(ctx, s.DB, id, question.Event{ID: "stop-1", Kind: "withdraw"})
		if err != nil || fresh != (i == 0) {
			t.Fatal(fresh, err)
		}
		signal("wake", true)
	}
	close(release)
	var final ir.Value
	if err = run.Get(ctx, &final); err != nil {
		t.Fatal(err)
	}
	if final.Data["stage"] != "Withdrawn" {
		t.Fatal(final)
	}
	var runs, steps, last, deadlines, childCount, started int
	err = s.DB.QueryRowContext(ctx, `SELECT count(distinct payload->>'temporalRun'),count(distinct step),max(step),
 count(distinct payload#>>'{call,input,data,due}') FILTER (WHERE payload#>>'{call,id}' in ('sleep','withdraw')),
 (SELECT count(*) FROM partitions WHERE run_id=$1 AND record->>'status'='completed'),
 (SELECT count(*) FROM partitions WHERE run_id=$1)
 FROM events WHERE run_id=$1`, id).Scan(&runs, &steps, &last, &deadlines, &childCount, &started)
	if err != nil {
		t.Fatal(err)
	}
	if runs != 2 || steps != last || deadlines != 1 || childCount != 1 || started != 1 || old == run.GetRunID() {
		t.Fatalf("runs=%d steps=%d last=%d deadlines=%d child=%d/%d first=%s final=%s", runs, steps, last, deadlines, childCount, started, old, run.GetRunID())
	}
	t.Logf("chain %s -> %s, %d steps, one deadline, one closed child", old, run.GetRunID(), steps)
}
