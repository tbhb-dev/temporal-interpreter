package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// All POSTs, including delayed deliveries, enter the same critical section.
// Only this hypothetical destination can consult committed truth during a write.
type reviewDestination struct {
	hub               *simhub.Hub
	fault             string
	keyed             bool
	mu                sync.Mutex
	attempts, replays int
	delayed           []byte
}

func (d *reviewDestination) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		d.hub.ServeHTTP(w, r)
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		panic(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.attempts++
	if d.attempts == 1 {
		switch d.fault {
		case "dropped":
			panic(http.ErrAbortHandler)
		case "late":
			d.delayed = raw
			panic(http.ErrAbortHandler)
		}
	}
	d.commit(w, r.URL.Path, raw)
}

func (d *reviewDestination) commit(w http.ResponseWriter, path string, raw []byte) {
	if d.keyed {
		var req struct{ Body string }
		if err := json.Unmarshal(raw, &req); err != nil {
			panic(err)
		}
		for _, review := range d.hub.Snapshot().Truth.Reviews[7] {
			if review.Body == req.Body {
				d.replays++
				json.NewEncoder(w).Encode(review)
				return
			}
		}
	}
	d.hub.ServeHTTP(w, httptest.NewRequest("POST", path, bytes.NewReader(raw)))
}

func TestPublicationRecovery(t *testing.T) {
	for _, tc := range []struct {
		fault, policy string
		before, after int // committed reviews before and after releasing the fault
	}{
		{"dropped", "wait", 0, 0},
		{"dropped", "retry", 1, 1},
		{"dropped", "keyed", 1, 1},
		{"hidden", "wait", 1, 1},
		{"hidden", "retry", 2, 2},
		{"hidden", "keyed", 1, 1},
		{"twice", "retry", 2, 2},
		{"late", "wait", 0, 1},
		{"late", "retry", 1, 2},
		{"late", "keyed", 1, 1},
	} {
		t.Run(tc.fault+"/"+tc.policy, func(t *testing.T) {
			l := newLab(t)
			const path = "/repos/demo/orbit/pulls/7/reviews"
			steps := []simhub.Step{{Op: "open", Number: 7, Branch: "feature", SHA: campaignHead}}
			if tc.fault == "hidden" || tc.fault == "twice" {
				losses := 1
				if tc.fault == "twice" {
					losses = 2
				}
				steps = append(steps, simhub.Step{Op: "hold"}, simhub.Step{Op: "fault", Method: "POST", Fault: "lost-ack", Count: losses})
			}
			hub, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: steps})
			if err != nil {
				t.Fatal(err)
			}
			dst := &reviewDestination{hub: hub, fault: tc.fault, keyed: tc.policy == "keyed"}
			srv := httptest.NewServer(dst)
			t.Cleanup(srv.Close)
			start := startPublisher(l, &reviewPublisher{db: l.DB, url: srv.URL + path, reserve: true, keyedRetry: dst.keyed}, true)
			runs := 2
			if dst.keyed {
				l.finish(start(), "posted")
			} else {
				l.finish(start(), "unresolved")
				// Script a decision for the one pending intent. Replaying the answer
				// cannot authorize another send, even if the first grant is consumed.
				answer := func(want int64) {
					t.Helper()
					res, err := l.DB.ExecContext(l.ctx, `UPDATE publication SET decision=$1
      WHERE receipt=0 AND decision IS NULL`, tc.policy)
					if err != nil {
						t.Fatal(err)
					}
					if n, err := res.RowsAffected(); err != nil || n != want {
						t.Fatalf("decision rows=%d err=%v", n, err)
					}
				}
				answer(1)
				phase := "unresolved"
				if tc.policy == "retry" && tc.fault != "twice" {
					phase = "posted"
				}
				l.finish(start(), phase)
				runs++
				answer(0)
			}
			if tc.fault == "twice" {
				// A redelivered answer and a fresh workflow still cannot spend the grant again.
				l.finish(start(), "unresolved")
				runs++
			}
			var initialReceipt int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT receipt FROM publication").Scan(&initialReceipt); err != nil {
				t.Fatal(err)
			}
			wantReceipt := tc.before
			if tc.policy == "wait" || tc.fault == "twice" {
				wantReceipt = 0
			}
			if initialReceipt != wantReceipt {
				t.Fatalf("receipt before reconciliation=%d want %d", initialReceipt, wantReceipt)
			}
			before := hub.Snapshot()
			if len(before.Truth.Reviews[7]) != tc.before {
				t.Fatal(before.Calls)
			}
			if tc.fault == "hidden" || tc.fault == "twice" {
				if len(before.Visible.Reviews[7]) != 0 {
					t.Fatal("write visible early")
				}
				if err := hub.Apply(simhub.Step{Op: "sync"}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.fault == "late" {
				dst.mu.Lock()
				rec := httptest.NewRecorder()
				dst.commit(rec, path, dst.delayed)
				dst.mu.Unlock()
				if rec.Code/100 != 2 {
					t.Fatal(rec.Code)
				}
			}
			phase := "posted"
			if tc.after == 0 {
				phase = "unresolved"
			}
			l.finish(start(), phase)
			snap := hub.Snapshot()
			writes, reads := 0, 0
			for _, c := range snap.Calls {
				if c.Committed {
					writes++
				}
				if c.Method == "GET" {
					reads++
				}
			}
			var done, receipt int
			var consumed bool
			if err := l.DB.QueryRowContext(l.ctx, `SELECT receipt,consumed,(SELECT count(*) FROM events WHERE phase='completed') FROM publication`).Scan(&receipt, &consumed, &done); err != nil {
				t.Fatal(err)
			}
			changePull(l, func(p *pullRecord) {
				if len(p.Launches) != 0 || p.current().Verdict != "approved" {
					t.Fatal(p)
				}
			})
			dst.mu.Lock()
			defer dst.mu.Unlock()
			t.Logf("GET=%d POST=%d reused=%d before=%d commits=%d reviews=%d receipt=%d->%d completed=%d final=%s", reads, dst.attempts, dst.replays, tc.before, writes, len(snap.Truth.Reviews[7]), initialReceipt, receipt, done, phase)
			sends, reused := 2, 0
			if tc.policy == "wait" {
				sends = 1
			}
			if dst.keyed && tc.fault != "dropped" {
				reused = 1
			}
			expectedReads := runs + 1
			if tc.fault == "twice" {
				expectedReads++
			}
			if dst.attempts != sends || dst.replays != reused || writes != tc.after || len(snap.Truth.Reviews[7]) != tc.after || done != runs || reads != expectedReads || receipt != min(1, tc.after) || consumed != (tc.policy == "retry") {
				t.Fatal("unexpected recovery")
			}
		})
	}
}
