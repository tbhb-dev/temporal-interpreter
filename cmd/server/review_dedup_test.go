package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
)

// Each run asks for the current claimed request on one isolated pull.
// The subject stays fixed throughout dispatch. Only the test can open a successor.
type reviewPublisher struct {
	db                      *sql.DB
	url                     string
	reserve, stopBeforeSend bool
	keyedRetry              bool
	retainIDs               bool
	barrier                 chan struct{}
	readers                 atomic.Int32
	before                  func(string) // optional scheduler for stale-read interleavings
}

func (p *reviewPublisher) invoke(_ *runtime.Store, ctx context.Context, _ string, _ ir.Call) (ir.Result, error) {
	var key string
	err := mutatePull(ctx, p.db, func(a *pullRecord) {
		r := a.current()
		if a.checkVerdict(r, "approved").Value.Data["action"] == "approved" {
			key = fmt.Sprintf("demo/orbit/7/%s/item%d/plan%d/R%d.%d/fixture/%s", r.Subject.Head, r.Subject.Item, r.Subject.Plan, r.ID, r.Revision, r.Verdict)
		}
	})
	if err != nil {
		return ir.Result{}, err
	}
	if key == "" {
		return ir.Result{}, fmt.Errorf("no eligible approval")
	}
	return p.publish(ctx, key)
}

func (p *reviewPublisher) publish(ctx context.Context, key string) (ir.Result, error) {
	request := func(method, body string, dst any) error {
		req, err := http.NewRequestWithContext(ctx, method, p.url, strings.NewReader(body))
		if err != nil {
			return err
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode/100 != 2 {
			return fmt.Errorf("%s: %d", method, res.StatusCode)
		}
		return json.NewDecoder(res.Body).Decode(dst)
	}
	result := func(id int64) ir.Result {
		phase := "posted"
		if id == 0 {
			phase = "unresolved"
		}
		return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": phase, "review": id}}}
	}
	var reviews []simhub.Review
	if err := request("GET", "", &reviews); err != nil {
		return ir.Result{}, err
	}
	if p.barrier != nil {
		if p.readers.Add(1) == 2 {
			close(p.barrier)
		}
		select {
		case <-p.barrier:
		case <-ctx.Done():
			return ir.Result{}, ctx.Err()
		}
	}
	var id int64
	var matches []int64
	for _, r := range reviews {
		if r.User["login"] == "fixture" && r.Commit == campaignHead && r.State == "APPROVED" && r.Body == key {
			if !p.retainIDs {
				id = r.ID
				break
			}
			matches = append(matches, r.ID)
		}
	}
	if len(matches) > 0 {
		return p.mergeReceipts(ctx, key, matches)
	}
	if id == 0 {
		if p.reserve {
			if p.before != nil {
				p.before("reserve")
			}
			// Autocommit before dispatch. A conflicting writer cannot infer absence.
			row, err := p.db.ExecContext(ctx, `INSERT INTO publication(intent) VALUES($1)
 ON CONFLICT(intent) DO UPDATE SET consumed=NOT $2
 WHERE publication.receipt=0 AND ($2 OR (publication.decision='retry' AND NOT publication.consumed))`, key, p.keyedRetry)
			if err != nil {
				return ir.Result{}, err
			}
			n, err := row.RowsAffected()
			if err != nil {
				return ir.Result{}, err
			}
			if n == 0 {
				if p.retainIDs {
					return p.mergeReceipts(ctx, key, []int64{})
				}
				err = p.db.QueryRowContext(ctx, "SELECT receipt FROM publication WHERE intent=$1", key).Scan(&id)
				return result(id), err
			}
			if p.stopBeforeSend {
				return ir.Result{}, fmt.Errorf("interrupted after reservation")
			}
		}
		if p.before != nil {
			p.before("post")
		}
		var posted simhub.Review
		body := fmt.Sprintf(`{"event":"APPROVE","commit_id":%q,"body":%q}`, campaignHead, key)
		if err := request("POST", body, &posted); err != nil {
			return ir.Result{}, err
		}
		id = posted.ID
		if p.retainIDs {
			return p.mergeReceipts(ctx, key, []int64{id})
		}
	}
	if p.reserve {
		_, err := p.db.ExecContext(ctx, `INSERT INTO publication(intent,receipt) VALUES($1,$2)
   ON CONFLICT(intent) DO UPDATE SET receipt=excluded.receipt`, key, id)
		return result(id), err
	}
	return result(id), nil
}

func TestReviewDedup(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		reserved                   bool
		trace                      string
		writes, launches, verdicts int
	}{
		{"current", false, "GET lost GET", 1, 1, 1},
		{"stale", false, "held lost held POST GET", 2, 1, 1},
		{"stale-reserved", true, "held lost held GET", 1, 1, 1},
		{"writers", false, "GET GET POST POST GET", 2, 1, 1},
		{"writers-reserved", true, "GET GET POST GET", 1, 1, 1},
		{"before-send", true, "GET GET GET", 0, 1, 1},
		{"stored", true, "GET POST", 1, 0, 1},
		{"lost-index", true, "held POST held POST GET", 2, 0, 1},
		{"published", true, "held POST held GET", 1, 0, 1},
		{"successor", true, "GET POST GET POST", 2, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			hub, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, Branch: "feature", SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			apply := func(step simhub.Step) {
				if err := hub.Apply(step); err != nil {
					t.Fatal(err)
				}
			}
			srv := httptest.NewServer(hub)
			t.Cleanup(srv.Close)
			writers := strings.HasPrefix(tc.name, "writers")
			stale := strings.HasPrefix(tc.name, "stale")
			published := tc.name == "published" || tc.name == "lost-index"
			pub := &reviewPublisher{db: l.DB, url: srv.URL + "/repos/demo/orbit/pulls/7/reviews", reserve: tc.reserved, stopBeforeSend: tc.name == "before-send"}
			if writers {
				pub.barrier = make(chan struct{})
			}
			if stale || published {
				apply(simhub.Step{Op: "hold"})
			}
			if stale || tc.name == "current" {
				apply(simhub.Step{Op: "fault", Method: "POST", Fault: "lost-ack"})
			}
			start := startPublisher(l, pub, tc.name == "stored" || published || tc.name == "successor")
			var phases []string
			finish := func(run client.WorkflowRun) {
				var v ir.Value
				if err := run.Get(l.ctx, &v); err != nil {
					t.Fatal(err)
				}
				phase := fmt.Sprint(v.Data["phase"])
				if phase != "posted" && phase != "unresolved" || (phase == "unresolved") != (fmt.Sprint(v.Data["review"]) == "0") {
					t.Fatal(v)
				}
				phases = append(phases, phase)
			}
			first := start()
			if writers {
				finish(start())
			}
			finish(first)
			if tc.reserved && (stale || pub.stopBeforeSend) {
				var pending int
				if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM publication WHERE receipt=0").Scan(&pending); err != nil || pending != 1 {
					t.Fatalf("pending=%d err=%v", pending, err)
				}
			}
			if stale || writers || pub.stopBeforeSend {
				if stale {
					apply(simhub.Step{Op: "sync"})
				}
				finish(start())
			}
			if published {
				if tc.name == "lost-index" {
					l.exec("DELETE FROM publication")
				}
				finish(start())
				apply(simhub.Step{Op: "sync"})
				// Discard the local publication index to exercise destination discovery.
				l.exec("DELETE FROM publication")
				finish(start())
			}
			if tc.name == "successor" {
				changePull(l, func(a *pullRecord) { a.requireReview("answered"); a.current().Claimed = true })
				finish(start())
			}
			snap := hub.Snapshot()
			var trace []string
			writes := 0
			for _, c := range snap.Calls {
				step := c.Method
				if c.Held {
					step = "held"
				}
				if c.Fault == "lost-ack" && c.Status == 0 {
					step = "lost"
				}
				if c.Committed {
					writes++
				}
				trace = append(trace, step)
			}
			var done, receipts int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM events WHERE phase='completed'").Scan(&done); err != nil {
				t.Fatal(err)
			}
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM publication WHERE receipt>0").Scan(&receipts); err != nil {
				t.Fatal(err)
			}
			var launches, verdicts int
			changePull(l, func(a *pullRecord) {
				launches = len(a.Launches)
				for _, r := range a.Requests {
					if r.Verdict == "approved" {
						verdicts++
					}
				}
			})
			reviews := snap.Truth.Reviews[7]
			t.Logf("trace=%v outcomes=%v launches=%d verdicts=%d writes=%d reviews=%d receipts=%d completed=%d", trace, phases, launches, verdicts, writes, len(reviews), receipts, done)
			wantReceipts := 0
			if tc.reserved {
				wantReceipts = tc.verdicts
			}
			if pub.stopBeforeSend {
				wantReceipts = 0
			}
			if strings.Join(trace, " ") != tc.trace || writes != tc.writes || len(reviews) != writes || launches != tc.launches || verdicts != tc.verdicts || done != len(phases) || receipts != wantReceipts {
				t.Fatal("unexpected evidence")
			}
			for i, review := range reviews {
				request := 8
				if tc.name == "successor" {
					request += i
				}
				if review.Body != fmt.Sprintf("demo/orbit/7/%s/item8/plan1/R%d.1/fixture/approved", campaignHead, request) || review.Commit != campaignHead || review.State != "APPROVED" {
					t.Fatal(review)
				}
			}
			switch {
			case pub.stopBeforeSend:
				if !slices.Equal(phases, []string{"unresolved", "unresolved"}) {
					t.Fatal(phases)
				}
			case stale && tc.reserved:
				if !slices.Equal(phases, []string{"unresolved", "posted"}) {
					t.Fatal(phases)
				}
			case writers && tc.reserved:
				if !slices.Contains(phases[:2], "posted") || phases[2] != "posted" {
					t.Fatal(phases)
				}
			default:
				if slices.Contains(phases, "unresolved") {
					t.Fatal(phases)
				}
			}
		})
	}
}

func startPublisher(l *lab, pub *reviewPublisher, stored bool) func() client.WorkflowRun {
	return startPublication(l, pub.invoke, stored)
}

func seedPublication(l *lab, stored bool) {
	t := l.t
	s := subject{campaignHead, 8, 1}
	r := reviewRequest{ID: 8, Revision: 1, Subject: s, Claimed: true, Causes: []string{"initial"}}
	if stored {
		r.Verdict = "approved"
	}
	raw, err := json.Marshal(pullRecord{Subject: s, Ready: true, Requests: []reviewRequest{r}})
	if err != nil {
		t.Fatal(err)
	}
	l.exec("CREATE TABLE subject_fixture(state jsonb)")
	l.exec("INSERT INTO subject_fixture VALUES($1)", raw)
	l.exec("CREATE TABLE publication(intent text PRIMARY KEY, receipt bigint NOT NULL DEFAULT 0, decision text, consumed boolean NOT NULL DEFAULT false, evidence bigint[] NOT NULL DEFAULT '{}')")
}

func startPublication(l *lab, op runtime.Operation, stored bool) func() client.WorkflowRun {
	seedPublication(l, stored)
	registerPublisher(l, op)
	starts := publicationRuns(l)
	l.start()
	return starts
}

func registerPublisher(l *lab, op runtime.Operation) {
	types := ir.Types{"Key": {Record: ir.Fields{"id": "string"}}, "State": {Record: ir.Fields{"phase": "string", "review": "int"}}}
	l.register("PostReview", types, "Key", ir.ExternalEffect, op)
}

func publicationRuns(l *lab) func() client.WorkflowRun {
	graph, rev, _ := l.prepareGraph("post-review", l.queue)
	runs := 0
	return func() client.WorkflowRun {
		runs++
		graph.ID = fmt.Sprintf("%s-%d", l.queue, runs)
		graph.Input = ir.Value{Tag: "Key", Data: map[string]any{"id": graph.ID}}
		data, err := json.Marshal(graph.Input)
		if err != nil {
			l.t.Fatal(err)
		}
		l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", graph.ID, rev, data)
		return l.wake(graph)
	}
}
