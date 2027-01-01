package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// A and B reserve after both stale reads. P commits the one authorized POST.
// a and b merge a response or observe the index. R restores receipt 1.
func TestReviewRestoreOrders(t *testing.T) {
	l := newLab(t)
	const key = "R8.1/fixture/approved"
	l.exec("CREATE TABLE publication(intent text PRIMARY KEY,receipt bigint NOT NULL DEFAULT 0,decision text,consumed boolean NOT NULL DEFAULT false,evidence bigint[] NOT NULL DEFAULT '{}')")
	addReviewNotices(l)
	for _, prior := range []string{"empty", "pending", "granted"} {
		t.Run(prior, func(t *testing.T) {
			counts := map[string]int{}
			seen := map[string]bool{}
			check := func(order string) {
				t.Helper()
				if seen[order] {
					t.Fatal(order)
				}
				seen[order] = true
				l.exec("DELETE FROM publication; DELETE FROM review_notices")
				if prior != "empty" {
					l.exec("INSERT INTO publication(intent,decision) VALUES($1,$2)", key, map[string]string{"pending": "", "granted": "retry"}[prior])
				}
				h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
					{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"}, {Op: "review", Number: 7, ID: 1, Actor: "fixture", Text: key, State: "approved"},
				}})
				if err != nil {
					t.Fatal(err)
				}
				srv := httptest.NewServer(h)
				defer srv.Close()
				ctx, cancel := context.WithCancel(l.ctx)
				defer cancel()
				type writer struct {
					next   chan string
					resume chan struct{}
					step   string
				}
				writers := map[byte]*writer{}
				receive := func(w *writer) string {
					select {
					case s := <-w.next:
						return s
					case <-ctx.Done():
						t.Fatal(order, ctx.Err())
						return ""
					}
				}
				for _, name := range []byte{'A', 'B'} {
					w := &writer{next: make(chan string, 1), resume: make(chan struct{})}
					writers[name] = w
					go func() {
						p := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true, before: func(step string) {
							w.next <- step
							select {
							case <-w.resume:
							case <-ctx.Done():
							}
						}}
						r, err := p.publish(ctx, key)
						if err != nil {
							w.next <- err.Error()
							return
						}
						w.next <- fmt.Sprint(r.Value.Data["phase"], "/", r.Value.Data["review"])
					}()
					w.step = receive(w)
					if w.step != "reserve" {
						t.Fatal(order, w.step)
					}
				}
				var restored, recorded bool
				winner := order[0]
				extra := strings.Contains(order, "P")
				outcomes := ""
				for _, event := range []byte(order) {
					if event == 'R' {
						p := reviewPublisher{db: l.DB}
						if _, err := p.mergeReceipts(ctx, key, []int64{1}); err != nil {
							t.Fatal(order, err)
						}
						restored = true
						continue
					}
					name, step := event, "reserve"
					if event == 'P' {
						name, step = winner, "post"
					} else if event == 'a' || event == 'b' {
						name, step = event-'a'+'A', "merge"
					}
					w := writers[name]
					if w.step != step {
						t.Fatal(order, event, w.step)
					}
					w.resume <- struct{}{}
					w.step = receive(w)
					if step == "merge" {
						if extra && name == winner {
							recorded = true
						}
						want := "unresolved/0"
						switch {
						case restored && recorded:
							want = "conflict/0"
						case restored:
							want = "posted/1"
						case recorded:
							want = "posted/2"
						}
						if w.step != want {
							t.Fatal(order, w.step, want)
						}
						outcomes += w.step + " "
					}
				}
				snap := h.Snapshot()
				wantIDs, writes := "{1}", 0
				if extra {
					wantIDs, writes = "{1,2}", 1
				}
				var notices int
				if err := l.DB.QueryRowContext(ctx, "SELECT count(*) FROM review_notices WHERE intent=$1", key).Scan(&notices); err != nil || notices != writes {
					t.Fatal(order, notices, err)
				}
				var ids string
				if err := l.DB.QueryRowContext(ctx, "SELECT evidence::text FROM publication").Scan(&ids); err != nil {
					t.Fatal(err)
				}
				var held, committed int
				for _, c := range snap.Calls {
					if c.Held && c.Method == "GET" {
						held++
					}
					if c.Committed {
						committed++
					}
				}
				if held != 2 || committed != writes || len(snap.Truth.Reviews[7]) != 1+writes || ids != wantIDs {
					t.Fatal(order, ids)
				}
				counts[strings.TrimSpace(outcomes)]++
			}
			// Interleave three ordered strings without changing any local order.
			var visit func(string, [3]string)
			visit = func(prefix string, rest [3]string) {
				done := true
				for i, s := range rest {
					if s == "" {
						continue
					}
					done = false
					next := rest
					next[i] = s[1:]
					visit(prefix+s[:1], next)
				}
				if done {
					check(prefix)
				}
			}
			want := 66
			if prior == "pending" {
				visit("", [3]string{"Aa", "Bb", "R"})
				want = 30
			} else {
				visit("R", [3]string{"Aa", "Bb"})
				visit("A", [3]string{"Pa", "Bb", "R"})
				visit("B", [3]string{"Pb", "Aa", "R"})
			}
			t.Logf("orders=%d returns=%v", len(seen), counts)
			if prior != "pending" && counts["posted/2 posted/2"] != 6 {
				t.Fatal(counts)
			}
			if len(seen) != want {
				t.Fatal(len(seen))
			}
		})
	}
}
