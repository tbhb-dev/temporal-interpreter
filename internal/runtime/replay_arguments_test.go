package runtime

import (
	"encoding/json"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"go.temporal.io/sdk/workflow"
)

type replayCall struct{ run, token, kind, activity, code, input string }

func replayArguments(run string, c ir.Call) replayCall {
	b, err := json.Marshal(c.Input)
	if err != nil {
		panic(err)
	}
	return replayCall{run, c.Token, c.Kind, c.Activity, c.Code, string(b)}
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
