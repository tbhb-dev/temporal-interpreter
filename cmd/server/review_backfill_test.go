package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
)

// The publisher lost its SQL index. A separate observer retained the
// original submission delivery. Interpose its receipt around redispatch.
func TestReviewBackfill(t *testing.T) {
	for _, edge := range []string{"lookup", "dispatch", "reply"} {
		for _, dismiss := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dismiss-%t", edge, dismiss), func(t *testing.T) {
				l := newLab(t)
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"}}})
				must(err)
				l.exec("CREATE TABLE publication(intent text PRIMARY KEY,receipt bigint NOT NULL DEFAULT 0,decision text,consumed boolean NOT NULL DEFAULT false,evidence bigint[] NOT NULL DEFAULT '{}')")
				const key = "R8.1/fixture/approved"
				pub := reviewPublisher{db: l.DB, reserve: true, retainIDs: true}
				var observed atomic.Int64
				var restored atomic.Bool
				restore := func() error {
					_, err := pub.mergeReceipts(l.ctx, key, []int64{observed.Load()})
					return err
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					// On GET the reply still has to reach the caller. On POST the
					// reservation has committed but the destination has not written yet.
					if observed.Load() != 0 && ((edge == "lookup" && r.Method == "GET") || (edge == "dispatch" && r.Method == "POST")) && restored.CompareAndSwap(false, true) {
						if err := restore(); err != nil {
							http.Error(w, err.Error(), 500)
							return
						}
					}
					h.ServeHTTP(w, r)
				}))
				defer srv.Close()
				pub.url = srv.URL + fixturePull + "/reviews"
				publish := func() string {
					t.Helper()
					r, err := pub.publish(l.ctx, key)
					must(err)
					return fmt.Sprint(r.Value.Data["phase"], "/", r.Value.Data["review"])
				}
				if got := publish(); got != "posted/1" {
					t.Fatal(got)
				}
				l.exec("DELETE FROM publication")
				if dismiss {
					must(h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}))
				}
				secret := []byte("local fixture")
				for _, d := range h.Drain() {
					if d.Event != "pull_request_review" {
						continue
					}
					req, err := d.Request("http://fixture.invalid/", secret)
					must(err)
					body, err := github.ValidatePayload(req, secret)
					req.Body.Close()
					must(err)
					var event struct {
						Action string
						Review simhub.Review
					}
					must(json.Unmarshal(body, &event))
					r := event.Review
					if event.Action == "submitted" && r.User["login"] == "fixture" && r.State == "approved" && r.Commit == campaignHead && r.Body == key {
						observed.Store(r.ID)
					}
				}
				if observed.Load() != 1 {
					t.Fatal("missing submitted approval")
				}
				initial := publish()
				if edge == "reply" {
					must(restore())
				} else if !restored.Load() {
					t.Fatal("missed delivery boundary")
				}
				must(restore()) // repeat the identical observation
				must(h.Apply(simhub.Step{Op: "sync"}))
				final := publish()
				var ids string
				var receipt int
				must(l.DB.QueryRowContext(l.ctx, "SELECT receipt,evidence::text FROM publication").Scan(&receipt, &ids))
				wantInitial, wantFinal, wantIDs, first, writes := "posted/1", "posted/1", "{1}", 1, 1
				if edge != "lookup" {
					wantInitial, wantFinal, wantIDs, writes = "conflict/0", "conflict/0", "{1,2}", 2
				}
				if edge == "reply" {
					wantInitial, first = "posted/2", 2
				}
				snapshot := h.Snapshot()
				committed, active := 0, 0
				for _, c := range snapshot.Calls {
					if c.Committed {
						committed++
					}
				}
				for _, r := range snapshot.Truth.Reviews[7] {
					if r.State == "APPROVED" {
						active++
					}
				}
				wantActive := writes
				if dismiss {
					wantActive--
				}
				t.Logf("retry=%s final=%s receipt=%d evidence=%s writes=%d active=%d", initial, final, receipt, ids, committed, active)
				if initial != wantInitial || final != wantFinal || ids != wantIDs || receipt != first || committed != writes || len(snapshot.Truth.Reviews[7]) != writes || active != wantActive {
					t.Fatal("unexpected publication evidence")
				}
			})
		}
	}
}
