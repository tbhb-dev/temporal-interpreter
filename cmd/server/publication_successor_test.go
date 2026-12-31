package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
)

// Advance to a claimed same-head successor between deliveries of a
// single PostReview Activity. No successor workflow exists at that point.
func TestPublicationSuccessor(t *testing.T) {
	for _, tc := range []struct {
		name         string
		bound, stale bool
	}{
		{"current", false, false},
		{"current-held", false, true},
		{"bound", true, false},
		{"bound-held", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			hub, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, Branch: "feature", SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.stale {
				if err := hub.Apply(simhub.Step{Op: "hold"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := hub.Apply(simhub.Step{Op: "fault", Method: "POST", Fault: "lost-ack"}); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(hub)
			defer srv.Close()
			p := &reviewPublisher{db: l.DB, url: srv.URL + "/repos/demo/orbit/pulls/7/reviews", reserve: true}
			intent := func(n int) string {
				return fmt.Sprintf("demo/orbit/7/%s/item8/plan1/R%d.1/fixture/approved", campaignHead, n)
			}
			l.exec("CREATE TABLE deliveries_fixture(run text, token text, attempt int)")
			start := startPublication(l, func(s *runtime.Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				attempt := activity.GetInfo(ctx).Attempt
				if _, err := l.DB.ExecContext(ctx, "INSERT INTO deliveries_fixture VALUES($1,$2,$3)", id, c.Token, attempt); err != nil {
					return ir.Result{}, err
				}
				if attempt == 2 && tc.bound {
					// Fixture binding for the original invocation. Its reservation
					// survives and there is no operator retry grant.
					return p.publish(ctx, intent(8))
				}
				result, err := p.invoke(s, ctx, id, c)
				if err != nil && attempt == 1 {
					if change := mutatePull(ctx, l.DB, func(a *pullRecord) { a.requireReview("answered"); a.current().Claimed = true }); change != nil {
						return ir.Result{}, change
					}
				}
				return result, err
			}, true)
			var out ir.Value
			if err := start().Get(l.ctx, &out); err != nil {
				t.Fatal(err)
			}
			var runs, tokens int
			var attempts string
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(DISTINCT run),count(DISTINCT token),string_agg(attempt::text,',' ORDER BY attempt) FROM deliveries_fixture").Scan(&runs, &tokens, &attempts); err != nil || runs != 1 || tokens != 1 || attempts != "1,2" {
				t.Fatal(runs, tokens, attempts, err)
			}
			snap := hub.Snapshot()
			reviews := snap.Truth.Reviews[7]
			var launched int
			changePull(l, func(a *pullRecord) {
				if a.current().ID != 9 || !a.current().Claimed {
					t.Error("missing successor")
				}
				launched = len(a.Launches)
			})
			var original int64
			if err := l.DB.QueryRowContext(l.ctx, "SELECT receipt FROM publication WHERE intent=$1", intent(8)).Scan(&original); err != nil {
				t.Fatal(err)
			}
			t.Logf("attempts=2 calls=%d reviews=%d launches=%d original=%d result=%v", len(snap.Calls), len(reviews), launched, original, out.Data)
			want, phase := 2, "posted"
			if tc.bound {
				want = 1
			}
			if len(snap.Calls) != 2+want || snap.Calls[1].Fault != "lost-ack" || !snap.Calls[1].Committed || len(reviews) != want || launched != want-1 || reviews[0].Body != intent(8) || reviews[want-1].Body != intent(7+want) {
				t.Fatal("wrong review owner")
			}
			expected := reviews[want-1].ID
			if tc.bound && tc.stale {
				phase = "unresolved"
				expected = 0
			}
			if out.Data["phase"] != phase || out.Data["review"] != float64(expected) || tc.bound && original != expected || !tc.bound && original != 0 {
				t.Fatal("receipt drift")
			}
			if tc.stale {
				if err := hub.Apply(simhub.Step{Op: "sync"}); err != nil {
					t.Fatal(err)
				}
			}
			// A current reconciliation of R8 and a separate R9 dispatch
			// should end with one review and receipt for each request.
			if _, err := p.publish(l.ctx, intent(8)); err != nil {
				t.Fatal(err)
			}
			if err := start().Get(l.ctx, nil); err != nil {
				t.Fatal(err)
			}
			changePull(l, func(a *pullRecord) {
				if len(a.Launches) != 1 || a.Launches[0] != 9 {
					t.Error(a.Launches)
				}
			})
			final := hub.Snapshot().Truth.Reviews[7]
			if len(final) != 2 {
				t.Fatal(final)
			}
			for i, r := range final {
				var receipt int64
				if err := l.DB.QueryRowContext(l.ctx, "SELECT receipt FROM publication WHERE intent=$1", intent(8+i)).Scan(&receipt); err != nil || r.Body != intent(8+i) || receipt != r.ID {
					t.Fatal(receipt, r, err)
				}
			}
		})
	}
}
