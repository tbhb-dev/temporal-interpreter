package runtime

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func TestSettledDiagnostics(t *testing.T) {
	raw, err := os.ReadFile("testdata/race/settled.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"both", "skip-lint", "skip-all", "infra", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			lint, docs := mode != "skip-lint" && mode != "skip-all", mode != "skip-all"
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
			env.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
			var calls atomic.Int32
			env.RegisterActivityWithOptions(func(ctx context.Context, id string, c ir.Call) (question.Result, error) {
				calls.Add(1)
				if c.ID == "lint" {
					switch mode {
					case "infra":
						return question.Result{}, errors.New("worker unavailable")
					case "invalid":
						return question.Result{Value: ir.Value{Tag: "Check", Data: map[string]any{}}}, nil
					}
				}
				return (&Store{}).InvokeV2(ctx, id, c)
			}, activity.RegisterOptions{Name: "InvokeV2"})
			env.ExecuteWorkflow(InterpretV2, RunV2{ID: mode, Definition: raw, Input: ir.Value{Tag: "Plan", Data: map[string]any{"lint": lint, "docs": docs}}})
			err := env.GetWorkflowError()
			if mode == "infra" || mode == "invalid" {
				reason := "worker unavailable"
				if mode == "invalid" {
					reason = "expected exact fields of Check"
				}
				if err == nil || !strings.Contains(err.Error(), reason) {
					t.Fatalf("wanted %s, got %v", reason, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got ir.Value
			if err := env.GetWorkflowResult(&got); err != nil {
				t.Fatal(err)
			}
			skipped := map[string]any{"tag": "Skipped", "data": map[string]any{}}
			want := map[string]any{"lint": skipped, "docs": skipped}
			var count int32
			if lint {
				want["lint"] = map[string]any{"tag": "Completed", "data": map[string]any{"finding": map[string]any{"tag": "Failed", "data": map[string]any{"reason": "unused import"}}}}
				count++
			}
			if docs {
				want["docs"] = map[string]any{"tag": "Completed", "data": map[string]any{"finding": map[string]any{"tag": "Passed", "data": map[string]any{}}}}
				count++
			}
			if got.Tag != "Report" || !reflect.DeepEqual(got.Data, want) || calls.Load() != count {
				t.Fatal(got, calls.Load())
			}
		})
	}
}
