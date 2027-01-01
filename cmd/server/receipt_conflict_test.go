package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"go.temporal.io/sdk/client"
)

// Keep the first receipt for audit. Only the union of all observations
// determines whether a caller can still receive a single review ID.
func (p *reviewPublisher) mergeReceipts(ctx context.Context, key string, ids []int64) (ir.Result, error) {
	if p.before != nil {
		p.before("merge")
	}
	var count int
	var id int64
	err := p.db.QueryRowContext(ctx, `INSERT INTO publication(intent,receipt,evidence) VALUES($1,COALESCE(($2::bigint[])[1],0),$2)
 ON CONFLICT(intent) DO UPDATE SET
 receipt=CASE WHEN publication.receipt=0 THEN excluded.receipt ELSE publication.receipt END,
 evidence=ARRAY(SELECT DISTINCT x FROM unnest(publication.evidence || excluded.evidence) x ORDER BY x)
 RETURNING receipt,cardinality(evidence)`, key, ids).Scan(&id, &count)
	if err != nil {
		return ir.Result{}, err
	}
	phase := "posted"
	if count == 0 {
		phase = "unresolved"
	}
	if count > 1 {
		phase = "conflict"
		id = 0
	}
	return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": phase, "review": id}}}, nil
}

func TestReceiptConflict(t *testing.T) {
	for _, tc := range []struct {
		name, fault   string
		retain, keyed bool
	}{
		{"scalar", "late", false, false},
		{"late", "late", true, false},
		{"hidden", "hidden", true, false},
		{"unique", "late", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			const path = "/repos/demo/orbit/pulls/7/reviews"
			steps := []simhub.Step{{Op: "open", Number: 7, Branch: "feature", SHA: campaignHead}}
			hidden := tc.fault == "hidden"
			if hidden {
				steps = append(steps, simhub.Step{Op: "hold"}, simhub.Step{Op: "fault", Method: "POST", Fault: "lost-ack"})
			}
			hub, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: steps})
			if err != nil {
				t.Fatal(err)
			}
			dst := &reviewDestination{hub: hub, fault: tc.fault, keyed: tc.keyed}

			// Hold one fully rendered response while a different workflow reconciles.
			var pause atomic.Bool
			captured, release := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" && pause.Swap(false) {
					rec := httptest.NewRecorder()
					dst.ServeHTTP(rec, r)
					close(captured)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					w.WriteHeader(rec.Code)
					w.Write(rec.Body.Bytes())
					return
				}
				dst.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			start := startPublisher(l, &reviewPublisher{db: l.DB, url: srv.URL + path, reserve: true, retainIDs: tc.retain}, true)
			var outcomes []string
			finish := func(run client.WorkflowRun, want string) {
				t.Helper()
				var v ir.Value
				if err := run.Get(l.ctx, &v); err != nil {
					t.Fatal(err)
				}
				got := fmt.Sprint(v.Data["phase"], "/", v.Data["review"])
				if got != want {
					t.Fatalf("got %s want %s after %v", got, want, outcomes)
				}
				outcomes = append(outcomes, got)
			}
			finish(start(), "unresolved/0")
			l.exec("UPDATE publication SET decision='retry' WHERE receipt=0")
			first := "posted/1"
			if hidden {
				first = "posted/2"
			}
			finish(start(), first)
			finish(start(), first)
			// The next response contains either one matching ID or an empty list.
			visible := hub.Snapshot().Visible.Reviews[7]
			if (hidden && len(visible) != 0) || (!hidden && (len(visible) != 1 || visible[0].ID != 1)) {
				t.Fatal(visible)
			}
			pause.Store(true)
			old := start()
			select {
			case <-captured:
			case <-time.After(5 * time.Second):
				t.Fatal("missing concurrent read")
			}
			if hidden {
				if err := hub.Apply(simhub.Step{Op: "sync"}); err != nil {
					t.Fatal(err)
				}
			} else {
				dst.mu.Lock()
				rec := httptest.NewRecorder()
				dst.commit(rec, path, dst.delayed)
				dst.mu.Unlock()
				if rec.Code/100 != 2 {
					t.Fatal(rec.Code)
				}
			}
			want := "posted/1"
			if tc.retain && !tc.keyed {
				want = "conflict/0"
			}
			finish(start(), want)
			close(release)
			finish(old, want)
			finish(start(), want)

			var receipt, done int
			var ids string
			if err := l.DB.QueryRowContext(l.ctx, `SELECT receipt,evidence::text,(SELECT count(*) FROM events WHERE phase='completed') FROM publication`).Scan(&receipt, &ids, &done); err != nil {
				t.Fatal(err)
			}
			wantIDs, original, writes := "{1,2}", 1, 2
			if hidden {
				original = 2
			}
			if !tc.retain {
				wantIDs = "{}"
			}
			if tc.keyed {
				wantIDs = "{1}"
				writes = 1
			}
			snap := hub.Snapshot()
			gets, commits := 0, 0
			for _, c := range snap.Calls {
				if c.Method == "GET" {
					gets++
				}
				if c.Committed {
					commits++
				}
			}
			dst.mu.Lock()
			posts := dst.attempts
			dst.mu.Unlock()
			t.Logf("outcomes=%v first=%d evidence=%s GET=%d POST=%d commits=%d reviews=%d completed=%d", outcomes, receipt, ids, gets, posts, commits, len(snap.Truth.Reviews[7]), done)
			if ids != wantIDs || receipt != original || done != len(outcomes) || gets != 7 || posts != 2 || commits != writes || len(snap.Truth.Reviews[7]) != writes {
				t.Fatal("unexpected evidence")
			}
			changePull(l, func(a *pullRecord) {
				if len(a.Launches) != 0 {
					t.Fatal(a.Launches)
				}
			})
			if tc.name == "late" {
				// A fresh claim on the same head must not inherit the old conflict.
				changePull(l, func(a *pullRecord) { a.requireReview("answered"); a.current().Claimed = true })
				finish(start(), "posted/3")
				finish(start(), "posted/3")
				var records string
				if err := l.DB.QueryRowContext(l.ctx, `SELECT string_agg(evidence::text,',' ORDER BY receipt) FROM publication`).Scan(&records); err != nil || records != "{1,2},{3}" {
					t.Fatalf("evidence=%s err=%v", records, err)
				}
				changePull(l, func(a *pullRecord) {
					if len(a.Launches) != 1 || a.Launches[0] != 9 {
						t.Fatal(a.Launches)
					}
				})
				if len(hub.Snapshot().Truth.Reviews[7]) != 3 {
					t.Fatal("expected one successor publication")
				}
				t.Logf("after same-head successor evidence=%s", records)
			}
		})
	}
}
