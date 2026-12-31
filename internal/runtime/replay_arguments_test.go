package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

type replayLimits struct {
	timeout, heartbeat time.Duration
	attempts           int32
}
type replayCall struct {
	run, token, kind, activity, code, input string
	limits                                  replayLimits
}

func replayArguments(run string, c ir.Call, limits replayLimits) replayCall {
	b, err := json.Marshal(c.Input)
	if err != nil {
		panic(err)
	}
	return replayCall{run, c.Token, c.Kind, c.Activity, c.Code, string(b), limits}
}

func TestReplayArgumentDrift(t *testing.T) {
	for _, mode := range []string{"target", "subject"} {
		t.Run(mode, func(t *testing.T) {
			h := history(t, "review")
			got, err := replay(t, h, func(ctx workflow.Context, r RunV2) (ir.Value, error) {
				if mode == "target" {
					r.ID = "other-run"
				} else {
					r.Input.Data["subject"] = "Other subject"
				}
				return InterpretV2(ctx, r)
			})
			if err != nil {
				t.Fatal(err)
			}
			// Both mutations preserve the recorded routes and final value.
			// Only the two ReadReview calls receive the subject itself.
			if mode == "target" {
				checkReplay(t, h, got, 0, 1, 2, 3)
			} else {
				checkReplay(t, h, got, 0, 3)
			}
		})
	}
}

// Replace v1 limits under the same operation key in a separate registry.
// Replay consumes past results. A fresh execution uses the candidate limits.
func TestReplayDeliveryDrift(t *testing.T) {
	for _, mode := range []string{"control", "attempts", "timeout", "heartbeat"} {
		t.Run(mode, func(t *testing.T) {
			contracts := review.Contracts()
			c := contracts["ReadReview"]
			switch mode {
			case "attempts":
				c.InfraAttempts = 1
			case "timeout":
				c.TimeoutSeconds = 12
			case "heartbeat":
				c.HeartbeatSeconds = 2
			}
			contracts["ReadReview"] = c
			var ops Operations
			for name, contract := range contracts {
				if err := ops.Register(name, contract, builtins.handlers[name]); err != nil {
					t.Fatal(err)
				}
			}
			h := history(t, "review")
			trace, err := replay(t, h, ops.InterpretV2)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "control" {
				checkReplay(t, h, trace)
			} else {
				checkReplay(t, h, trace, 0, 3)
			}
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			var attempts atomic.Int32
			env.RegisterActivityWithOptions(func(ctx context.Context) error {
				if attempts.Add(1) == 1 {
					return errors.New("transient read")
				}
				return nil
			}, activity.RegisterOptions{Name: "probe"})
			env.ExecuteWorkflow(func(ctx workflow.Context) error {
				ctx = activityContext(ctx, ir.Call{Contract: c})
				return workflow.ExecuteActivity(ctx, "probe").Get(ctx, nil)
			})
			err = env.GetWorkflowError()
			t.Log("attempts", attempts.Load(), "completed", err == nil)
			if mode == "attempts" {
				if attempts.Load() != 1 || err == nil {
					t.Fatal(attempts.Load(), err)
				}
			} else if attempts.Load() != 2 || err != nil {
				t.Fatal(attempts.Load(), err)
			}
		})
	}
}
