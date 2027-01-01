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
					verdict, err := generateReview(model)
					if err != nil {
						return err
					}
					out = p.checkVerdict(r, verdict)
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

			reviews := publishReviewTwice(l, tc.want == "approved")
			t.Logf("scheduled=%d calls=%d storedLaunches=1 result=%s reviews=%d", scheduled, len(model.Calls()), tc.want, reviews)
			if attempts.Load() != 2 || scheduled != 6 || len(model.Calls()) != tc.calls || reviews > 1 || (reviews == 1) != (tc.want == "approved") {
				t.Fatal(model.Calls(), reviews)
			}
		})
	}
}

func generateReview(model *simllm.Server) (string, error) {
	w := httptest.NewRecorder()
	model.ServeHTTP(w, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"sim","messages":[{"role":"user","content":"Judge R8.1"}]}`)))
	var reply struct{ Content []struct{ Text string } }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || len(reply.Content) != 1 {
		return "", errors.New("bad simulator response")
	}
	return reply.Content[0].Text, nil
}

// Release the aggregate before inference. Pause the first client after
// generation and schedule a second client before or after the save.
func TestReviewTurnOrder(t *testing.T) {
	for _, tc := range []struct {
		order, stored, late, action string
		calls, posts                int
	}{
		{"serial", "approved", "approved", "approved", 1, 1},
		{"AB", "approved", "approved", "approved", 2, 1},
		{"BA", "changes", "reserve", "reserve", 2, 0},
		{"AB-block", "approved", "approved", "wait", 2, 0},
		{"BA-block", "changes", "wait", "reserve", 2, 0},
	} {
		t.Run(tc.order, func(t *testing.T) {
			l := newLab(t)
			seedPublication(l, false)
			model, err := simllm.New([]simllm.Rule{{API: "messages", Contains: "R8.1", Replies: []simllm.Reply{{Text: "approved"}, {Text: "changes"}}}})
			if err != nil {
				t.Fatal(err)
			}
			read := func() string {
				t.Helper()
				var verdict string
				changePull(l, func(p *pullRecord) { verdict = p.current().Verdict })
				if verdict == "" {
					var err error
					verdict, err = generateReview(model)
					if err != nil {
						t.Fatal(err)
					}
				}
				return verdict
			}
			save := func(reply string) string {
				var result ir.Result
				changePull(l, func(p *pullRecord) { result = p.checkVerdict(p.current(), reply) })
				return result.Value.Data["action"].(string)
			}
			first := read()
			var second string
			if tc.order != "serial" {
				second = read()
				if strings.HasPrefix(tc.order, "BA") {
					first, second = second, first
				}
			}
			save(first)
			if tc.order == "serial" {
				second = read()
			}
			if strings.HasSuffix(tc.order, "-block") {
				changePull(l, func(p *pullRecord) { p.Open = []string{"F2"} })
			}
			late := save(second)
			changePull(l, func(p *pullRecord) {
				r := p.current()
				if r.Verdict != tc.stored || !slices.Equal(p.Launches, []int{8}) || p.action() != tc.action || p.checkVerdict(r, r.Verdict).Value.Data["action"] != tc.action {
					t.Error(p)
				}
			})
			posts := publishReviewTwice(l, tc.action == "approved")
			t.Logf("calls=%d stored=%s late=%s pull=%s reviews=%d", len(model.Calls()), tc.stored, late, tc.action, posts)
			if len(model.Calls()) != tc.calls || late != tc.late || posts != tc.posts {
				t.Fatal(tc)
			}
		})
	}
}

func publishReviewTwice(l *lab, eligible bool) int {
	t := l.t
	t.Helper()
	h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	pub := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}
	for range 2 {
		result, err := pub.invoke(nil, l.ctx, "", ir.Call{})
		if eligible {
			if err != nil || result.Value.Data["phase"] != "posted" {
				t.Fatal(result, err)
			}
		} else if err == nil || err.Error() != "no eligible approval" {
			t.Fatal(err)
		}
	}
	return len(h.Snapshot().Truth.Reviews[7])
}

// Scope one slot to this fixture's only request, R8.1. A takeover happens
// before either client saves. The caller can lose A before or after inference.
func TestReviewTurnTakeover(t *testing.T) {
	for _, tc := range []struct {
		loss, policy, stored string
		calls, posts         int
	}{
		{"before", "wait", "", 0, 0},
		{"after", "wait", "", 1, 0},
		{"late", "wait", "approved", 1, 1},
		{"before", "fence", "changes", 1, 0},
		{"after", "fence", "changes", 2, 0},
		{"late", "unchecked", "approved", 2, 1},
		{"late", "fence", "changes", 2, 0},
		{"return", "owner", "approved", 3, 1},
		{"return", "generation", "changes", 3, 0},
	} {
		t.Run(tc.loss+"/"+tc.policy, func(t *testing.T) {
			l := newLab(t)
			seedPublication(l, false)
			l.exec("CREATE TABLE turn_slot(request text PRIMARY KEY, owner text, generation int DEFAULT 1); INSERT INTO turn_slot VALUES('R8.1','A')")
			// Script each attempt separately so skipping A does not shift B's reply.
			calls := 0
			generate := func(text string) string {
				t.Helper()
				model, err := simllm.New([]simllm.Rule{{API: "messages", Contains: "R8.1", Replies: []simllm.Reply{{Text: text}}}})
				if err != nil {
					t.Fatal(err)
				}
				reply, err := generateReview(model)
				if err != nil || len(model.Calls()) != 1 {
					t.Fatal(model.Calls(), err)
				}
				calls += len(model.Calls())
				return reply
			}
			var a, b string
			if tc.loss != "before" {
				a = generate("approved")
			}
			claim := "INSERT INTO turn_slot VALUES('R8.1','B') ON CONFLICT DO NOTHING"
			if tc.policy != "wait" {
				claim = "UPDATE turn_slot SET owner='B',generation=2 WHERE request='R8.1' AND owner='A'"
			}
			result, err := l.DB.ExecContext(l.ctx, claim)
			if err != nil {
				t.Fatal(err)
			}
			n, err := result.RowsAffected()
			if err != nil || (n == 1) != (tc.policy != "wait") {
				t.Fatal(n, err)
			}
			if n == 1 {
				b = generate("changes")
			}
			var retry string
			if tc.loss == "return" {
				l.exec("UPDATE turn_slot SET owner='A',generation=3 WHERE request='R8.1' AND owner='B'")
				retry = generate("changes")
			}
			save := func(owner, reply string, attempt int) {
				t.Helper()
				err := mutatePullTx(l.ctx, l.DB, func(p *pullRecord, tx *sql.Tx) error {
					var current string
					var generation int
					if err := tx.QueryRowContext(l.ctx, "SELECT owner,generation FROM turn_slot WHERE request='R8.1' FOR UPDATE").Scan(&current, &generation); err != nil {
						return err
					}
					if tc.policy == "generation" && generation != attempt {
						return nil
					}
					if current == owner || tc.policy == "unchecked" {
						p.checkVerdict(p.current(), reply)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.loss == "late" || tc.loss == "return" {
				save("A", a, 1)
			}
			if n == 1 {
				save("B", b, 2)
			}
			if retry != "" {
				save("A", retry, 3)
			}
			changePull(l, func(p *pullRecord) {
				if p.current().Verdict != tc.stored || len(p.Launches) > 1 || (len(p.Launches) == 0) != (tc.stored == "") {
					t.Error(p)
				}
			})
			posts := 0
			// This fixture publisher can synthesize a missing verdict. Never invoke
			// it for an unresolved request.
			if tc.stored != "" {
				posts = publishReviewTwice(l, tc.stored == "approved")
			}
			t.Logf("calls=%d stored=%q reviews=%d", calls, tc.stored, posts)
			if calls != tc.calls || posts != tc.posts {
				t.Fatal(tc)
			}
		})
	}
}

// The original publication fixture includes a scripted reviewer. What if
// it runs while a separate provider reply is still waiting to be saved?
func TestReviewTurnBoundary(t *testing.T) {
	for _, order := range []string{"publisher-first", "save-first", "stored-only"} {
		t.Run(order, func(t *testing.T) {
			l := newLab(t)
			seedPublication(l, false)
			model, err := simllm.New([]simllm.Rule{{API: "messages", Contains: "R8.1", Replies: []simllm.Reply{{Text: "changes"}}}})
			if err != nil {
				t.Fatal(err)
			}
			reply, err := generateReview(model)
			if err != nil || reply != "changes" {
				t.Fatal(reply, err)
			}
			posts := 0
			if order == "publisher-first" {
				posts = publishReviewTwice(l, true)
			}
			changePull(l, func(p *pullRecord) {
				if order == "stored-only" && (p.current().Verdict != "" || p.action() != "wait") {
					t.Error(p)
				}
				p.checkVerdict(p.current(), reply)
			})
			if order != "publisher-first" {
				posts = publishReviewTwice(l, false)
			}
			var receipts int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM publication WHERE receipt>0").Scan(&receipts); err != nil {
				t.Fatal(err)
			}
			changePull(l, func(p *pullRecord) {
				t.Logf("provider=%s stored=%s launches=%v reviews=%d receipts=%d", reply, p.current().Verdict, p.Launches, posts, receipts)
				want, n := "changes", 0
				if order == "publisher-first" {
					want, n = "approved", 1
				}
				if len(model.Calls()) != 1 || !slices.Equal(p.Launches, []int{8}) || p.current().Verdict != want || posts != n || receipts != n {
					t.Error(p)
				}
			})
		})
	}
}
