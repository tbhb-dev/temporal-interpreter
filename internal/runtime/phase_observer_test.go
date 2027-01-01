package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// Return the committed ID only after validation. A notification reply
// can be lost after its consumer has already applied the observation.
func phaseVisit(ctx workflow.Context, policy string) (string, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}})
	invoke := func(op string, id int) (int, error) {
		var result int
		err := workflow.ExecuteActivity(ctx, "Phase", op, id).Get(ctx, &result)
		return result, err
	}
	var id int
	for range 3 {
		if id == 0 {
			var err error
			id, err = invoke("write", 0)
			if err != nil {
				return "", err
			}
			if id <= 0 {
				if policy == "whole" {
					continue
				}
				id, err = invoke("receipt", 0)
				if err != nil {
					return "", err
				}
				if id <= 0 {
					return "unknown", nil
				}
			}
			if _, err = invoke("settle", id); err != nil {
				return "", err
			}
		}
		if _, err := invoke("notify", id); err == nil {
			return fmt.Sprint("settled ", id), nil
		}
		if policy == "whole" {
			id = 0
		}
	}
	return "observer pending", nil
}

func TestPhaseObserver(t *testing.T) {
	for _, tc := range []struct {
		policy             string
		writes, deliveries int
		settled, observed  []int
		result             string
	}{
		{"whole", 3, 2, []int{2, 3}, []int{2, 3}, "settled 3"},
		{"independent", 1, 2, []int{1}, []int{1, 1}, "settled 1"},
		{"dedup", 1, 2, []int{1}, []int{1}, "settled 1"},
		{"missing", 1, 0, nil, nil, "unknown"},
		{"offline", 1, 3, []int{1}, nil, "observer pending"},
	} {
		t.Run(tc.policy, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			var settled, observed []int
			writes, deliveries := 0, 0
			env.RegisterActivityWithOptions(func(_ context.Context, op string, id int) (int, error) {
				switch op {
				case "write":
					writes++
					// The first committed write returns an invalid ID.
					if writes == 1 {
						return 0, nil
					}
					return writes, nil
				case "receipt":
					if tc.policy == "missing" {
						return 0, nil
					}
					return writes, nil
				case "settle":
					settled = append(settled, id)
				case "notify":
					deliveries++
					if tc.policy == "offline" {
						return 0, errors.New("offline")
					}
					if tc.policy != "dedup" || !slices.Contains(observed, id) {
						observed = append(observed, id)
					}
					if deliveries == 1 {
						return 0, errors.New("reply lost")
					}
				default:
					return 0, errors.New("unexpected phase")
				}
				return id, nil
			}, activity.RegisterOptions{Name: "Phase"})
			env.ExecuteWorkflow(phaseVisit, tc.policy)
			var got string
			if err := env.GetWorkflowResult(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.result || writes != tc.writes || !slices.Equal(settled, tc.settled) || deliveries != tc.deliveries || !slices.Equal(observed, tc.observed) {
				t.Fatal(got, writes, settled, deliveries, observed)
			}
			t.Logf("writes=%d settled=%v deliveries=%d applied=%v result=%s", writes, settled, deliveries, observed, got)
		})
	}
}
