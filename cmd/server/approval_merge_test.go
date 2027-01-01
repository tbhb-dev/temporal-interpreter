package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
			types := approvalMergeTypes()
			var reads, attempts, puts atomic.Int32
			active := func() bool {
				r := h.Snapshot().Visible.Reviews[7][0]
				return r.ID == 1 && r.Commit == campaignHead && r.Body == "R8" && r.User["login"] == "fixture" && r.State == "APPROVED"
			}
			l.register("ReadApproval", types, "Key", ir.RecordEffect, func(_ *runtime.Store, _ context.Context, _ string, _ ir.Call) (ir.Result, error) {
				reads.Add(1)
				if active() {
					return mergeResult("approved")
				}
				return mergeResult("blocked")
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
					return mergeResult("observed")
				}
				if tc.mode != "input" && !active() {
					return mergeResult("blocked")
				}
				if err := send(); err != nil {
					return ir.Result{}, err
				}
				return mergeResult("sent")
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

func approvalMergeTypes() ir.Types {
	return ir.Types{"Key": {Record: ir.Fields{"id": "string"}}, "State": {Record: ir.Fields{"phase": "Phase", "review": "int"}}, "Phase": {Enum: []string{"approved", "blocked", "sent", "observed"}}}
}
func mergeResult(phase string) (ir.Result, error) {
	return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": phase, "review": 1}}}, nil
}

// A gateway can keep the accepted body even after the caller disconnects.
func TestQueuedMerge(t *testing.T) {
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"head", 200}, {"push", 409}, {"active", 403}, {"replacement", 200}, {"exact", 403},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
				{Op: "open", Number: 7, SHA: campaignHead},
				{Op: "review", Number: 7, ID: 1, Actor: "fixture", Text: "R8", State: "approved"},
			}})
			must(err)
			const path = fixturePull + "/merge"
			queued := make(chan []byte, 1)
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || r.URL.Path != path || r.Method != "PUT" {
					http.Error(w, "invalid request", 400)
					return
				}
				if err := h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}); err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				select {
				case <-r.Context().Done():
					queued <- body
				case <-l.ctx.Done():
				}
			}))
			defer gateway.Close()
			types := approvalMergeTypes()
			l.register("ReadApproval", types, "Key", ir.RecordEffect, func(_ *runtime.Store, _ context.Context, _ string, _ ir.Call) (ir.Result, error) {
				if h.Snapshot().Visible.Reviews[7][0].State != "APPROVED" {
					return mergeResult("blocked")
				}
				return mergeResult("approved")
			})
			contract := ir.Contract{Version: 1, Effect: ir.ExternalEffect, Types: types, Input: "State", Output: "State", InfraAttempts: 2, TimeoutSeconds: 1}
			must(l.ops.Register("MergeApproved", contract, func(_ *runtime.Store, ctx context.Context, _ string, c ir.Call) (ir.Result, error) {
				if activity.GetInfo(ctx).Attempt == 2 && h.Snapshot().Visible.Reviews[7][0].State == "DISMISSED" {
					return mergeResult("blocked")
				}
				req, err := http.NewRequestWithContext(ctx, "PUT", gateway.URL+path, strings.NewReader(fmt.Sprintf(`{"sha":%q}`, campaignHead)))
				if err != nil {
					return ir.Result{}, err
				}
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					return ir.Result{}, err
				}
				res.Body.Close()
				return ir.Result{}, fmt.Errorf("unexpected gateway status %d", res.StatusCode)
			}))
			r := l.graph("approval-merge", l.queue)
			l.start()
			l.finish(l.wake(r), "blocked")
			if h.Snapshot().Truth.Pulls[7].Merged {
				t.Fatal("premature merge")
			}
			var body []byte
			select {
			case body = <-queued:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			if tc.mode == "push" {
				must(h.Apply(simhub.Step{Op: "push", Number: 7, SHA: strings.Repeat("b", 40)}))
			}
			if tc.mode == "replacement" || tc.mode == "exact" {
				must(h.Apply(simhub.Step{Op: "review", Number: 7, ID: 2, Actor: "fixture", Text: "R9", State: "approved"}))
			}
			// No changes interleave this fixture check and the destination PUT.
			allow := tc.mode == "head" || tc.mode == "push"
			for _, v := range h.Snapshot().Truth.Reviews[7] {
				if v.State == "APPROVED" && (tc.mode != "exact" || v.ID == 1) {
					allow = true
				}
			}
			code := 403
			if allow {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("PUT", path, bytes.NewReader(body)))
				code = w.Code
			}
			merged := h.Snapshot().Truth.Pulls[7].Merged
			t.Logf("workflow=blocked before=false destination=%d merged=%t", code, merged)
			if code != tc.code || merged != (code == 200) {
				t.Fatal(code, merged)
			}
		})
	}
}
