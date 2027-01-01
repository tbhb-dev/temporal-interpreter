package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/simllm"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
)

// The simulator's call log survives rollback of the Pull transaction.
// Give the second generation a different answer to expose which one won.
func TestReviewTurnLoss(t *testing.T) {
	for _, tc := range []struct {
		edge, first, second, want string
		calls                     int
	}{
		{"before", "approved", "approved", "approved", 2},
		{"after", "approved", "approved", "approved", 1},
		{"before", "changes", "approved", "approved", 2},
		{"after", "changes", "approved", "reserve", 1},
		{"before", "approved", "changes", "reserve", 2},
		{"after", "approved", "changes", "approved", 1},
	} {
		t.Run(tc.edge+"/"+tc.first+"/"+tc.second, func(t *testing.T) {
			l := newLab(t)
			seedPublication(l, false)
			model, err := simllm.New([]simllm.Rule{{API: "messages", Contains: "R8.1", Replies: []simllm.Reply{{Text: tc.first}, {Text: tc.second}}}})
			if err != nil {
				t.Fatal(err)
			}
			var attempts atomic.Int32
			l.register("CheckVerdict", pullTypes, "Key", ir.ExternalEffect, func(_ *runtime.Store, ctx context.Context, _ string, _ ir.Call) (out ir.Result, err error) {
				attempts.Add(1)
				first := activity.GetInfo(ctx).Attempt == 1
				lost := errors.New("fixture lost turn")
				err = mutatePullTx(ctx, l.DB, func(p *pullRecord, _ *sql.Tx) error {
					r := p.current()
					if r.Verdict != "" {
						out = p.checkVerdict(r, r.Verdict)
						return nil
					}
					w := httptest.NewRecorder()
					model.ServeHTTP(w, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"sim","messages":[{"role":"user","content":"Judge R8.1"}]}`)))
					var reply struct{ Content []struct{ Text string } }
					if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || len(reply.Content) != 1 {
						return errors.New("bad simulator response")
					}
					out = p.checkVerdict(r, reply.Content[0].Text)
					if first && tc.edge == "before" {
						return lost
					}
					return nil
				})
				if err == nil && first && tc.edge == "after" {
					err = lost
				}
				return
			})
			graph := l.graph("reviewer", reviewKey(l.queue, 8))
			l.start()
			run := l.wake(graph)
			l.finish(run, tc.want)
			_, scheduled, _ := wakeCost(l, run)
			changePull(l, func(p *pullRecord) {
				if !slices.Equal(p.Launches, []int{8}) || p.action() != tc.want {
					t.Error(p)
				}
			})

			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(h)
			t.Cleanup(srv.Close)
			pub := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}
			for range 2 {
				result, err := pub.invoke(nil, l.ctx, "", ir.Call{})
				if tc.want == "approved" {
					if err != nil || result.Value.Data["phase"] != "posted" {
						t.Fatal(result, err)
					}
				} else if err == nil || err.Error() != "no eligible approval" {
					t.Fatal(err)
				}
			}
			reviews := len(h.Snapshot().Truth.Reviews[7])
			t.Logf("scheduled=%d calls=%d storedLaunches=1 result=%s reviews=%d", scheduled, len(model.Calls()), tc.want, reviews)
			if attempts.Load() != 2 || scheduled != 6 || len(model.Calls()) != tc.calls || reviews > 1 || (reviews == 1) != (tc.want == "approved") {
				t.Fatal(model.Calls(), reviews)
			}
		})
	}
}
