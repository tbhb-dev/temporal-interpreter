package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
)

// Keep the existing Scoped wire shape and all types. The reduced definition
// deliberately closes only Batch.normalize, not an arbitrary subgraph.
func TestScopedPayload(t *testing.T) {
	var g ir.Graph
	loadExample(t, "batch", &g)
	normalize := g.Nodes[0]
	normalize.Routes = []ir.Route{{To: "done"}}
	reduced := ir.Graph{Version: 2, Name: g.Name, Input: g.Input, Types: g.Types, Entry: g.Entry, Budget: 2, Nodes: []ir.Node{normalize, {ID: "done", Kind: "end", Input: normalize.Returns}}}
	var ops Operations
	err := ops.Register("CheckBatch", ir.Contract{Version: 1, Types: g.Types, Input: "Batch", Output: "Batch", Effect: ir.RecordEffect, InfraAttempts: 1, TimeoutSeconds: 15},
		func(_ *Store, _ context.Context, _ string, c ir.Call) (ir.Result, error) {
			return ir.Result{Value: c.Input}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	// The full example has a graph interrupt, which the compiler
	// disallows alongside registered activities. Isolate the preflight.
	custom := reduced
	custom.Budget++
	custom.Entry = ir.Route{To: "preflight"}
	custom.Nodes = append(custom.Nodes, ir.Node{ID: "preflight", Kind: "activity", Activity: "CheckBatch", Input: "Batch", Routes: []ir.Route{g.Entry}})
	var suite testsuite.WorkflowTestSuite
	var fullBytes int
	for _, tc := range []struct {
		name    string
		graph   ir.Graph
		worker  Operations
		missing bool
	}{
		{"full", g, builtins, false},
		{"matched", custom, ops, false},
		{"missing", custom, builtins, true},
		{"reduced", reduced, builtins, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def, err := json.Marshal(tc.graph)
			if err != nil {
				t.Fatal(err)
			}
			// The submitting host knows the full catalog in every schedule.
			if _, err := ops.Compile(def); err != nil {
				t.Fatal(err)
			}
			r := RunV2{ID: "full", Definition: def, PassLimit: 1}
			bytes := 0
			for i := range 64 {
				r.Input = ir.Value{Tag: "Job", Data: map[string]any{"score": i}}
				ps, err := converter.GetDefaultDataConverter().ToPayloads(r, normalize.ID)
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range ps.Payloads {
					bytes += len(p.Data)
				}
				if tc.missing && i > 0 {
					continue
				}
				env := suite.NewTestWorkflowEnvironment()
				env.RegisterActivityWithOptions((&Store{}).InvokeV2, activity.RegisterOptions{Name: "InvokeV2"})
				env.ExecuteWorkflow(tc.worker.Scoped, r, normalize.ID)
				err = env.GetWorkflowError()
				if tc.missing {
					if err == nil || !strings.Contains(err.Error(), "CheckBatch") {
						t.Fatal(err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				var result ir.Result
				if err := env.GetWorkflowResult(&result); err != nil || result.Value.Tag != "Job" || result.Value.Data["score"] != float64(i*2) {
					t.Fatal(result, err)
				}
			}
			if tc.name == "full" {
				fullBytes = bytes
			}
			if tc.name == "reduced" && bytes >= fullBytes {
				t.Fatal(bytes, fullBytes)
			}
			t.Logf("definition=%d total=%d missing=%t", len(def), bytes, tc.missing)
		})
	}
}
