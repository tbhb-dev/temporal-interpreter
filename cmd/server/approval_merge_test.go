package main

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
)

func TestApprovalMerge(t *testing.T) {
	for _, tc := range []struct {
		mode, phase string
		puts        int
		merged      bool
	}{
		{"input", "sent", 1, true},
		{"recheck", "blocked", 0, false},
		{"frozen", "sent", 1, true},
		{"lost", "blocked", 1, true},
		{"observe-lost", "observed", 1, true},
		{"observe-peer", "observed", 0, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			l := newLab(t)
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
				{Op: "open", Number: 7, SHA: campaignHead},
				{Op: "review", Number: 7, ID: 1, Actor: "fixture", Text: "R8", State: "approved"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			types := ir.Types{"Key": {Record: ir.Fields{"id": "string"}}, "State": {Record: ir.Fields{"phase": "Phase", "review": "int"}}, "Phase": {Enum: []string{"approved", "blocked", "sent", "observed"}}}
			result := func(phase string) (ir.Result, error) {
				return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": phase, "review": 1}}}, nil
			}
			var reads, attempts, puts atomic.Int32
			active := func() bool {
				r := h.Snapshot().Visible.Reviews[7][0]
				return r.ID == 1 && r.Commit == campaignHead && r.Body == "R8" && r.User["login"] == "fixture" && r.State == "APPROVED"
			}
			l.register("ReadApproval", types, "Key", ir.RecordEffect, func(_ *runtime.Store, _ context.Context, _ string, _ ir.Call) (ir.Result, error) {
				reads.Add(1)
				if active() {
					return result("approved")
				}
				return result("blocked")
			})
			send := func() error {
				puts.Add(1)
				if status := mergeFixture(h, campaignHead); status != 200 {
					return fmt.Errorf("merge status %d", status)
				}
				return nil
			}
			l.register("MergeApproved", types, "State", ir.ExternalEffect, func(_ *runtime.Store, ctx context.Context, _ string, c ir.Call) (ir.Result, error) {
				attempts.Add(1)
				if c.Input.Data["phase"] != "approved" || fmt.Sprint(c.Input.Data["review"]) != "1" {
					return ir.Result{}, fmt.Errorf("input %v", c.Input)
				}
				if activity.GetInfo(ctx).Attempt == 1 {
					switch tc.mode {
					case "lost", "observe-lost":
						if err := send(); err != nil {
							return ir.Result{}, err
						}
					case "observe-peer":
						if err := h.Apply(simhub.Step{Op: "merge", Number: 7, SHA: campaignHead}); err != nil {
							return ir.Result{}, err
						}
					case "frozen":
						if err := h.Apply(simhub.Step{Op: "hold"}); err != nil {
							return ir.Result{}, err
						}
					}
					if err := h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}); err != nil {
						return ir.Result{}, err
					}
					return ir.Result{}, errors.New("fixture interrupted")
				}
				if (tc.mode == "observe-lost" || tc.mode == "observe-peer") && h.Snapshot().Visible.Pulls[7].Merged {
					return result("observed")
				}
				if tc.mode != "input" && !active() {
					return result("blocked")
				}
				if err := send(); err != nil {
					return ir.Result{}, err
				}
				return result("sent")
			})
			r := l.graph("approval-merge", l.queue)
			l.start()
			l.finish(l.wake(r), tc.phase)
			if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
				t.Fatal(err)
			}
			merged := h.Snapshot().Truth.Pulls[7].Merged
			t.Logf("reads=%d attempts=%d phase=%s puts=%d merged=%t", reads.Load(), attempts.Load(), tc.phase, puts.Load(), merged)
			if reads.Load() != 1 || attempts.Load() != 2 || int(puts.Load()) != tc.puts || merged != tc.merged || active() {
				t.Fatal(h.Snapshot().Truth)
			}
		})
	}
}
