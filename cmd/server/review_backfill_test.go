package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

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

// Hold the recovered receipt uncommitted until both stale readers have
// reached the unique index. Block any new POST until one caller returns.
func TestReviewRestoreRace(t *testing.T) {
	for _, action := range []string{"commit", "rollback", "pending", "granted"} {
		t.Run(action, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			const key = "R8.1/fixture/approved"
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
				{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"},
				{Op: "review", Number: 7, ID: 1, Actor: "fixture", State: "approved", Text: key},
			}})
			must(err)
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" {
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				h.ServeHTTP(w, r)
			}))
			defer srv.Close()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			l.exec("CREATE TABLE publication(intent text PRIMARY KEY,receipt bigint NOT NULL DEFAULT 0,decision text,consumed boolean NOT NULL DEFAULT false,evidence bigint[] NOT NULL DEFAULT '{}')")
			if action == "pending" || action == "granted" {
				l.exec("INSERT INTO publication(intent) VALUES($1)", key)
				if action == "granted" {
					l.exec("UPDATE publication SET decision='retry'")
				}
			}
			tx, err := l.DB.BeginTx(l.ctx, nil)
			must(err)
			defer tx.Rollback()
			_, err = tx.ExecContext(l.ctx, `INSERT INTO publication(intent,receipt,evidence) VALUES($1,1,'{1}') ON CONFLICT(intent) DO UPDATE SET receipt=1,evidence='{1}'`, key)
			must(err)
			p := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true, barrier: make(chan struct{})}
			publish := func() string {
				r, err := p.publish(l.ctx, key)
				if err != nil {
					return err.Error()
				}
				return fmt.Sprint(r.Value.Data["phase"], "/", r.Value.Data["review"])
			}
			results := make(chan string, 2)
			for range 2 {
				go func() { results <- publish() }()
			}
			deadline := time.Now().Add(6 * time.Second)
			for {
				// With a preexisting reservation the second writer may
				// queue behind the first one on the same tuple.
				var blocked int
				var direct bool
				must(tx.QueryRowContext(l.ctx, `SELECT count(DISTINCT pid),coalesce(bool_or(pg_backend_pid()=ANY(pg_blocking_pids(pid))),false) FROM pg_locks
 WHERE relation='publication'::regclass AND mode='RowExclusiveLock' AND granted
 AND pid<>pg_backend_pid() AND cardinality(pg_blocking_pids(pid))>0`).Scan(&blocked, &direct))
				if blocked == 2 && direct {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("blocked writers", blocked)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if action == "commit" {
				must(tx.Commit())
			} else {
				must(tx.Rollback())
			}
			receive := func() string {
				select {
				case s := <-results:
					return s
				case <-l.ctx.Done():
					t.Fatal(l.ctx.Err())
					return ""
				}
			}
			first := receive()
			close(release)
			second := receive()
			must(h.Apply(simhub.Step{Op: "sync"}))
			fresh := publish()
			snap := h.Snapshot()
			var posts, held int
			for _, c := range snap.Calls {
				if c.Committed {
					posts++
				}
				if c.Held && c.Method == "GET" {
					held++
				}
			}
			t.Logf("first=%s second=%s refreshed=%s new writes=%d", first, second, fresh, posts)
			want := []string{"posted/1", "posted/1", "posted/1"}
			writes := 0
			if action == "pending" {
				want = []string{"unresolved/0", "unresolved/0", "posted/1"}
			}
			if action == "rollback" || action == "granted" {
				want = []string{"unresolved/0", "posted/2", "conflict/0"}
				writes = 1
			}
			if first != want[0] || second != want[1] || fresh != want[2] || held != 2 || posts != writes || len(snap.Truth.Reviews[7]) != 1+writes {
				t.Fatal(first, second, fresh, held, posts)
			}
		})
	}
}
