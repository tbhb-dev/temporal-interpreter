package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// Both tabs saw base zero. Hold settlement until the second POST conflicts.
func TestAnswerConflict(t *testing.T) {
	for _, mode := range []string{"applied", "rejected", "rewrite", "withdrawn"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			id := l.queue
			openQuestion(t, l.ctx, l.server, id)
			signals := map[string]int{}
			l.temporal = offlineQuestions{l.temporal, signals}
			api := l.api()
			apply := func(name string, seq int) {
				t.Helper()
				result, err := question.Execute(l.ctx, l.DB, id, ir.Call{Activity: name, Token: fmt.Sprint(seq), Input: ir.Value{Data: map[string]any{"seq": seq}}})
				if err != nil || result.Superseded {
					t.Fatal(name, err, result)
				}
			}
			post := func(e question.Event, status int, fresh bool) string {
				t.Helper()
				raw, err := json.Marshal(e)
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/question", bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
				res := httptest.NewRecorder()
				api.ServeHTTP(res, req)
				if res.Code != status || status == 200 && res.Body.String() != fmt.Sprintf("{\"accepted\":%t}\n", fresh) {
					t.Fatal(e, res.Code, res.Body.String())
				}
				return res.Body.String()
			}
			apply("FindAnswers", 0)
			apply("SendQuestion", 1)
			a := question.Event{Kind: "answer", ID: "a", Author: "operator", Source: "local", Version: 1, Present: mode == "applied", Text: "changes"}
			b := a
			b.ID, b.Present, b.Text = "b", true, "approve"
			post(a, 200, true)
			conflict := post(b, 409, false)
			if mode == "withdrawn" {
				post(question.Event{Kind: "edit", ID: "edit"}, 200, true)
				apply("Withdraw", 4)
			} else {
				apply("AcceptAnswer", 3)
			}
			post(a, 200, false)
			a.Text = "corrected"
			post(a, 409, false)
			want, version, count := "changes", 1, 1
			switch mode {
			case "applied":
				if post(b, 409, false) != conflict {
					t.Fatal("pending and stale conflicts differ")
				}
			case "withdrawn":
				post(b, 409, false)
				want, version, count = "", 0, 2
			default:
				if mode == "rewrite" {
					b.Text = "abstain"
				}
				post(b, 200, true)
				apply("AcceptAnswer", 5)
				post(b, 200, false)
				want, count = b.Text, 2
			}
			var answer string
			var v, deliveries int
			var pending bool
			err := l.DB.QueryRowContext(l.ctx, `SELECT state->>'answer',(state->>'answerVersion')::int,(state->>'pending')::boolean,
   (SELECT count(*) FROM question_deliveries WHERE run_id=$1) FROM questions WHERE run_id=$1`, id).Scan(&answer, &v, &pending, &deliveries)
			t.Logf("answer=%q version=%d deliveries=%d signals=%d", answer, v, deliveries, signals[id])
			if err != nil || answer != want || v != version || pending || deliveries != count || signals[id] != count {
				t.Fatal(err, pending)
			}
		})
	}
}

// Queue two submissions behind the uncommitted decision on A. Observe the
// wait chain before releasing it so neither client can see a settled A first.
func TestAnswerWaiters(t *testing.T) {
	for _, mode := range []string{"applied", "distinct", "duplicate", "collision"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			id := l.queue
			openQuestion(t, l.ctx, l.server, id)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			apply := func(name string, seq int) error {
				r, err := question.Execute(l.ctx, l.DB, id, ir.Call{Activity: name, Token: fmt.Sprint(seq), Input: ir.Value{Data: map[string]any{"seq": seq}}})
				if r.Superseded {
					return fmt.Errorf("superseded %s", name)
				}
				return err
			}
			must(apply("FindAnswers", 0))
			must(apply("SendQuestion", 1))
			a := question.Event{Kind: "answer", ID: "a", Author: "operator", Source: "local", Version: 1, Present: mode == "applied", Text: "hold"}
			ok, err := question.Submit(l.ctx, l.DB, id, a)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			barrier, err := l.DB.BeginTx(l.ctx, nil)
			must(err)
			defer barrier.Rollback()
			_, err = barrier.ExecContext(l.ctx, "LOCK TABLE question_effects IN SHARE MODE")
			must(err)
			var pid int
			must(barrier.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
			next := func() {
				t.Helper()
				// New backends can join after the barrier transaction starts.
				// Follow live lock waits instead of a cached activity snapshot.
				ctx, cancel := context.WithTimeout(l.ctx, 6*time.Second)
				defer cancel()
				for {
					var blocked int
					must(barrier.QueryRowContext(ctx, `SELECT coalesce(max(pid),0) FROM pg_locks
 WHERE NOT granted AND $1=ANY(pg_blocking_pids(pid))`, pid).Scan(&blocked))
					if blocked != 0 {
						pid = blocked
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			settled := make(chan error, 1)
			go func() { settled <- apply("AcceptAnswer", 3) }()
			next()
			type result struct {
				fresh bool
				err   error
			}
			submit := func(e question.Event) <-chan result {
				done := make(chan result, 1)
				go func() {
					fresh, err := question.Submit(l.ctx, l.DB, id, e)
					done <- result{fresh, err}
				}()
				next()
				return done
			}
			b := a
			b.ID, b.Text, b.Present = "b", "approve", true
			c := b
			if mode != "duplicate" {
				c.Text = "changes"
			}
			if mode == "distinct" || mode == "applied" {
				c.ID = "c"
			}
			first := submit(b)
			second := submit(c)
			must(barrier.Commit())
			must(<-settled)
			x, y := <-first, <-second
			const stale = "question not sent, empty answer or stale answer version"
			wantErr := map[string]string{"applied": stale, "distinct": stale, "duplicate": "<nil>", "collision": "delivery ID already used with different data"}[mode]
			t.Logf("first=%t/%v second=%t/%v", x.fresh, x.err, y.fresh, y.err)
			if y.fresh || fmt.Sprint(y.err) != wantErr {
				t.Fatal(y)
			}
			want, count := "hold", 1
			if mode == "applied" {
				if x.fresh || fmt.Sprint(x.err) != stale {
					t.Fatal(x)
				}
			} else {
				if !x.fresh || x.err != nil {
					t.Fatal(x)
				}
				must(apply("AcceptAnswer", 5))
				want, count = "approve", 2
			}
			var answer string
			var deliveries, wakes int
			must(l.DB.QueryRowContext(l.ctx, `SELECT state->>'answer',
   (SELECT count(*) FROM question_deliveries WHERE run_id=$1),
   (SELECT count(*) FROM question_wakes WHERE run_id=$1) FROM questions WHERE run_id=$1`, id).Scan(&answer, &deliveries, &wakes))
			if answer != want || deliveries != count || wakes != 1 {
				t.Fatal(answer, deliveries, wakes)
			}
		})
	}
}
