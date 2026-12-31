package runtime

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func TestHierarchicalExecution(t *testing.T) {
	for _, tc := range []struct {
		name     string
		first    int
		total    int
		complete bool
		status   string
	}{
		{"normal", 1, 153, true, "completed"},
		{"recovery", -1, 151, true, "recovered"},
		{"partial", -5, 150, false, "partial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.RegisterWorkflow(Partition)
			env.RegisterActivity(hierarchy.Eval)
			env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
			env.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
			var mu sync.Mutex
			closed := map[string]hierarchy.Record{}
			env.RegisterActivityWithOptions(func(_ context.Context, _ string, r hierarchy.Record) error {
				mu.Lock()
				defer mu.Unlock()
				closed[r.Workflow] = r
				return nil
			}, activity.RegisterOptions{Name: "RecordPartition"})
			r := RunV2{ID: "scores"}
			loadExample(t, "tree", &r.Definition)
			loadExample(t, "tree-input", &r.Input)
			r.Input.Data["items"].([]any)[0].(map[string]any)["score"] = tc.first
			env.ExecuteWorkflow(InterpretV2, r)
			if err := env.GetWorkflowError(); err != nil {
				t.Fatal(err)
			}
			var v ir.Value
			if err := env.GetWorkflowResult(&v); err != nil {
				t.Fatal(err)
			}
			if v.Tag != "Scorecard" || v.Data["total"] != float64(tc.total) || v.Data["complete"] != tc.complete {
				t.Fatal(v)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(closed) != 16 || closed["scores/step-1/0"].Status != tc.status || closed["scores/step-2/0"].Role != "call" {
				t.Fatalf("children %d, root %+v", len(closed), closed["scores/step-1/0"])
			}
			for id, r := range closed {
				count := 1
				if tc.first < 0 && id == "scores/step-1/0.0.0.0" {
					count = 2
				}
				if len(r.Attempts) != count {
					t.Fatalf("%s: %d attempts", id, len(r.Attempts))
				}
			}
		})
	}
}

func TestCancelPartition(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(Partition)
	var r RunV2
	loadExample(t, "tree", &r.Definition)
	loadExample(t, "tree-input", &r.Input)
	p, err := ir.Compile(r.Definition, ir.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	state, _ := p.Start(r.Input, "test", 0)
	c, _ := p.Current(state)
	job, err := hierarchy.Plan(p, c, "cancel")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	states := map[string]string{}
	env.RegisterActivityWithOptions(func(_ context.Context, _ string, r hierarchy.Record) error {
		mu.Lock()
		defer mu.Unlock()
		states[r.Path] = r.Status
		return nil
	}, activity.RegisterOptions{Name: "RecordPartition"})
	env.RegisterActivityWithOptions(func(ctx context.Context, _ ir.Child, _ ir.Value) (hierarchy.Attempt, error) {
		select {
		case <-ctx.Done():
			return hierarchy.Attempt{}, ctx.Err()
		case <-time.After(2 * time.Second):
			return hierarchy.Attempt{}, context.DeadlineExceeded
		}
	}, activity.RegisterOptions{Name: "Eval"})
	env.RegisterDelayedCallback(env.CancelWorkflow, 300*time.Millisecond)
	env.ExecuteWorkflow(Partition, job)
	if env.GetWorkflowError() == nil {
		t.Fatal("canceled tree returned success")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(states) < 3 || states["0"] != "canceled" {
		t.Fatalf("canceled records %v", states)
	}
	for path, status := range states {
		if status != "canceled" {
			t.Fatalf("orphan %s: %s; %v", path, status, states)
		}
	}
}

func TestPinnedTreeChild(t *testing.T) {
	var g ir.Graph
	loadExample(t, "tree", &g)
	id := g.Nodes[1].Revision
	var child ir.Graph
	if err := json.Unmarshal(g.Library[id], &child); err != nil {
		t.Fatal(err)
	}
	child.Name = "Second scorecard"
	raw, _ := json.Marshal(child)
	g.Library[id] = raw
	parent, _ := json.Marshal(g)
	if _, err := ir.Compile(parent, ir.Registry{}); err == nil {
		t.Fatal("accepted changed content at pinned revision")
	}
	delete(g.Library, id)
	id, _, _ = ir.Revision(raw)
	g.Nodes[1].Revision = id
	g.Library[id] = raw
	parent, _ = json.Marshal(g)
	if _, err := ir.Compile(parent, ir.Registry{}); err != nil {
		t.Fatal(err)
	}
	g.Types["Scorecard"].Record["total"] = "string"
	parent, _ = json.Marshal(g)
	if _, err := ir.Compile(parent, ir.Registry{}); err == nil {
		t.Fatal("accepted incompatible return")
	}
}
