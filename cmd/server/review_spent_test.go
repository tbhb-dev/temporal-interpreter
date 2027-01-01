package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// Both POST attempts lose their connection. Toggle the commit behind each
// disconnect independently and race two callers for the one retry grant.
func TestReviewSpent(t *testing.T) {
	for _, schedule := range []string{"00", "01", "10", "11"} {
		t.Run(schedule, func(t *testing.T) {
			l := newLab(t)
			seedPublication(l, true)
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"}}})
			if err != nil {
				t.Fatal(err)
			}
			var posts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" {
					h.ServeHTTP(w, r)
					return
				}
				i := posts.Add(1) - 1
				if i < 2 && schedule[i] == '1' {
					h.ServeHTTP(httptest.NewRecorder(), r)
				} else {
					_, _ = io.Copy(io.Discard, r.Body)
				}
				panic(http.ErrAbortHandler)
			}))
			t.Cleanup(srv.Close)
			p := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}
			call := func() string {
				out, err := p.invoke(nil, l.ctx, "", ir.Call{})
				if errors.Is(err, io.EOF) {
					return "EOF"
				}
				if err != nil {
					return err.Error()
				}
				return out.Value.Data["phase"].(string)
			}
			if got := call(); got != "EOF" {
				t.Fatal(got)
			}
			l.exec("UPDATE publication SET decision='retry' WHERE receipt=0 AND decision IS NULL")
			p.barrier = make(chan struct{})
			done := make(chan string, 2)
			for range 2 {
				go func() { done <- call() }()
			}
			a, b := <-done, <-done
			p.barrier = nil
			if !(a == "EOF" && b == "unresolved" || b == "EOF" && a == "unresolved") {
				t.Fatal(a, b)
			}
			replay, err := l.DB.ExecContext(l.ctx, "UPDATE publication SET decision='retry' WHERE receipt=0 AND decision IS NULL")
			if err != nil {
				t.Fatal(err)
			}
			if n, err := replay.RowsAffected(); err != nil || n != 0 {
				t.Fatal(n, err)
			}
			if got := call(); got != "unresolved" {
				t.Fatal(got)
			}
			var spent bool
			if err := l.DB.QueryRowContext(l.ctx, `SELECT decision='retry' AND consumed AND receipt=0 AND cardinality(evidence)=0 FROM publication`).Scan(&spent); err != nil || !spent {
				t.Fatal(err, spent)
			}
			if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
				t.Fatal(err)
			}
			got := call()
			n := int(schedule[0] - '0' + schedule[1] - '0')
			t.Logf("posts=%d commits=%d spent=%t afterSync=%s", posts.Load(), n, spent, got)
			if got != []string{"unresolved", "posted", "conflict"}[n] || posts.Load() != 2 || len(h.Snapshot().Truth.Reviews[7]) != n {
				t.Fatal(got, posts.Load(), h.Snapshot().Truth.Reviews[7])
			}
			changePull(l, func(a *pullRecord) {
				if len(a.Launches) != 0 {
					t.Error(a.Launches)
				}
			})
		})
	}
}
