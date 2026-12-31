package runtime

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func TestRegisteredVersions(t *testing.T) {
	if !reflect.DeepEqual(builtins.contracts, review.Registry()) {
		t.Fatal("worker and verifier catalogs differ")
	}
	var ops Operations
	c := ir.Contract{Types: ir.Types{"Reply": {Record: ir.Fields{"name": "string"}}}, Input: "Reply", Output: "Reply", Effect: ir.RecordEffect, InfraAttempts: 2, TimeoutSeconds: 20}
	for version := 1; version <= 2; version++ {
		c.Version = version
		c.HeartbeatSeconds = version
		if err := ops.Register("Echo", c, func(_ *Store, ctx context.Context, _ string, call ir.Call) (ir.Result, error) {
			opts := activity.GetInfo(ctx)
			if int(opts.HeartbeatTimeout.Seconds()) != version || opts.StartToCloseTimeout.Seconds() != 20 {
				return ir.Result{}, fmt.Errorf("incorrect delivery options")
			}
			return ir.Result{Value: raceReply(fmt.Sprint(version))}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ops.Register("Echo", c, ops.handlers["Echo"]); err == nil {
		t.Fatal("replaced version")
	}
	for key, want := range map[string]string{"Echo": "1", "Echo@2": "2", "Echo@3": "", "Echo@1": ""} {
		raw := []byte(fmt.Sprintf(`{"version":2,"name":"test","input":"Reply","types":{"Reply":{"record":{"name":"string"}}},"budget":2,"entry":{"to":"echo"},"nodes":[{"id":"echo","kind":"activity","activity":%q,"input":"Reply","routes":[{"to":"done"}]},{"id":"done","kind":"end","input":"Reply"}]}`, key))
		if want == "" {
			if _, err := ops.Compile(raw); err == nil {
				t.Fatal("unknown version compiled", key)
			}
			if _, err := ops.Invoke(nil, t.Context(), "", ir.Call{Activity: key}); err == nil {
				t.Fatal("unknown version dispatched", key)
			}
			continue
		}
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
		env.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
		env.RegisterActivityWithOptions(func(ctx context.Context, id string, c ir.Call) (ir.Result, error) { return ops.Invoke(nil, ctx, id, c) }, activity.RegisterOptions{Name: "InvokeV2"})
		env.ExecuteWorkflow(ops.InterpretV2, RunV2{ID: key, Definition: raw, Input: raceReply("")})
		var got ir.Value
		if err := env.GetWorkflowResult(&got); err != nil || got.Data["name"] != want {
			t.Fatal(key, got, err)
		}
	}
}

func TestOperationRegistration(t *testing.T) {
	var ops Operations
	valid := ir.Contract{Version: 1, Types: ir.Types{"Reply": {Record: ir.Fields{"name": "string"}}}, Input: "Reply", Output: "Reply", Effect: ir.RecordEffect, InfraAttempts: 2, TimeoutSeconds: 20}
	if err := ops.Register("Bad", valid, nil); err == nil {
		t.Fatal("missing handler")
	}
	for _, change := range []func(*ir.Contract){
		func(c *ir.Contract) { c.InfraAttempts = 0 }, func(c *ir.Contract) { c.HeartbeatSeconds = c.TimeoutSeconds },
		func(c *ir.Contract) { c.Effect = "" }, func(c *ir.Contract) { c.Version = 0 }, func(c *ir.Contract) { c.Output = "Unknown" },
	} {
		c := valid
		change(&c)
		if err := ops.Register("Bad", c, builtins.handlers["Judge"]); err == nil {
			t.Fatal(c)
		}
	}
}
