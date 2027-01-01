package main

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/simllm"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
)

// Both workflows publish R8.1. Keep reads frozen through the activity retry
// so a successful POST can be invisible even to the client that sent it.
func TestReviewCombined(t *testing.T) {
	for _, judge := range []string{"separate", "locked"} {
		for _, post := range []string{"lookup", "reserve"} {
			t.Run(judge+"/"+post, func(t *testing.T) {
				l := newLab(t)
				model, err := simllm.New([]simllm.Rule{{API: "messages", Contains: "R8.1", Replies: []simllm.Reply{{Text: "approved"}}, RepeatLast: true}})
				if err != nil {
					t.Fatal(err)
				}
				h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
					{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"}, {Op: "fault", Method: "POST", Fault: "lost-ack"},
				}})
				if err != nil {
					t.Fatal(err)
				}
				srv := httptest.NewServer(h)
				defer srv.Close()
				reserved := post == "reserve"
				pub := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: reserved, barrier: make(chan struct{})}
				observer := reviewPublisher{db: l.DB, url: pub.url, reserve: true, retainIDs: true}
				var synced atomic.Bool
				ready := make(chan struct{})
				var generated atomic.Int32
				judgeOnce := func(ctx context.Context) error {
					if judge == "locked" {
						return mutatePullTx(ctx, l.DB, func(p *pullRecord, _ *sql.Tx) error {
							if p.current().Verdict != "" {
								return nil
							}
							reply, err := generateReview(model)
							if err != nil {
								return err
							}
							p.checkVerdict(p.current(), reply)
							return nil
						})
					}
					var exists bool
					err := mutatePull(ctx, l.DB, func(p *pullRecord) { exists = p.current().Verdict != "" })
					if err != nil || exists {
						return err
					}
					reply, err := generateReview(model)
					if err != nil {
						return err
					}
					if generated.Add(1) == 2 {
						close(ready)
					}
					select {
					case <-ready:
					case <-ctx.Done():
						return ctx.Err()
					}
					return mutatePull(ctx, l.DB, func(p *pullRecord) { p.checkVerdict(p.current(), reply) })
				}
				start := startPublication(l, func(store *runtime.Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
					if err := judgeOnce(ctx); err != nil {
						return ir.Result{}, err
					}
					if synced.Load() {
						return observer.invoke(store, ctx, id, c)
					}
					return pub.invoke(store, ctx, id, c)
				}, false)
				one, two := start(), start()
				phase, writes, calls := "posted", 3, 2
				if reserved {
					phase, writes = "unresolved", 1
				}
				if judge == "locked" {
					calls = 1
				}
				l.finish(one, phase)
				l.finish(two, phase)
				if reserved {
					var pending int
					if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM publication WHERE receipt=0").Scan(&pending); err != nil || pending != 1 {
						t.Fatal(pending, err)
					}
				}
				if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
					t.Fatal(err)
				}
				synced.Store(true)
				result := "conflict"
				if reserved {
					result = "posted"
				}
				l.finish(start(), result)
				var evidence int
				if err := l.DB.QueryRowContext(l.ctx, "SELECT cardinality(evidence) FROM publication").Scan(&evidence); err != nil || evidence != writes {
					t.Fatal(evidence, err)
				}
				snap := h.Snapshot()
				var held, gets, lost, committed int
				for _, c := range snap.Calls {
					if c.Held {
						held++
					}
					if c.Method == "GET" {
						gets++
					}
					if c.Fault == "lost-ack" && c.Status == 0 {
						lost++
					}
					if c.Committed {
						committed++
					}
				}
				var completed int
				if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM events WHERE phase='completed'").Scan(&completed); err != nil {
					t.Fatal(err)
				}
				changePull(l, func(p *pullRecord) {
					if p.current().Verdict != "approved" || !slices.Equal(p.Launches, []int{8}) {
						t.Error(p)
					}
				})
				t.Logf("calls=%d held=%d gets=%d lost=%d commits=%d reviews=%d completed=%d observed=%s ids=%d", len(model.Calls()), held, gets, lost, committed, len(snap.Truth.Reviews[7]), completed, result, evidence)
				if len(model.Calls()) != calls || held != 3 || gets != 4 || lost != 1 || committed != writes || len(snap.Truth.Reviews[7]) != writes || completed != 3 {
					t.Fatal(snap.Calls)
				}
			})
		}
	}
}
