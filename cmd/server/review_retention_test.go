package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// A single destination can remember the exact POST, keep its key only,
// or retire the entry. Expiry is a deterministic cut, without wall time.
func TestReviewRetention(t *testing.T) {
	for _, policy := range []string{"receipt", "key", "forget", "reencoded", "normalized"} {
		for _, dismiss := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dismiss-%t", policy, dismiss), func(t *testing.T) {
				l := newLab(t)
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
				must(err)
				const path = fixturePull + "/reviews"
				var mu sync.Mutex
				var queued []byte
				index := reviewIndex{}
				// This generated fixture sends exactly three string fields.
				encode := func(raw []byte) string {
					var fields map[string]string
					if err := json.Unmarshal(raw, &fields); err != nil {
						panic(err)
					}
					b, err := json.Marshal(fields)
					if err != nil {
						panic(err)
					}
					return string(b)
				}
				key := func(raw []byte) string {
					if policy == "normalized" {
						return encode(raw)
					}
					return string(raw)
				}
				sends := 0
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != "POST" {
						h.ServeHTTP(w, r)
						return
					}
					raw, err := io.ReadAll(r.Body)
					if err != nil {
						panic(err)
					}
					mu.Lock()
					defer mu.Unlock()
					sends++
					if sends == 1 {
						queued = raw
						panic(http.ErrAbortHandler)
					}
					if sends == 2 && !bytes.Equal(queued, raw) {
						http.Error(w, "retry changed", 409)
						return
					}
					index.post(w, h, key(raw), raw)
				}))
				defer srv.Close()
				start := startPublisher(l, &reviewPublisher{db: l.DB, url: srv.URL + path, reserve: true, keyedRetry: true, retainIDs: true}, true)
				finish := func(want string) {
					t.Helper()
					var v ir.Value
					must(start().Get(l.ctx, &v))
					got := fmt.Sprint(v.Data["phase"], "/", v.Data["review"])
					if got != want {
						t.Fatal(got, want)
					}
				}
				finish("posted/1")
				mu.Lock()
				raw := queued
				identical := sends == 2 && len(index[key(raw)]) > 0
				index.retire(policy, key(raw))
				mu.Unlock()
				if !identical || len(h.Snapshot().Truth.Reviews[7]) != 1 {
					t.Fatal("retry did not commit identical bytes once")
				}
				if dismiss {
					must(h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}))
				}
				must(h.Apply(simhub.Step{Op: "hold"}))
				if policy == "reencoded" || policy == "normalized" {
					raw = []byte(encode(raw))
					if bytes.Equal(raw, queued) {
						t.Fatal("unchanged encoding")
					}
				}
				req, err := http.NewRequestWithContext(l.ctx, "POST", srv.URL+path, bytes.NewReader(raw))
				must(err)
				res, err := http.DefaultClient.Do(req)
				must(err)
				defer res.Body.Close()
				if res.StatusCode == 200 {
					var cached simhub.Review
					must(json.NewDecoder(res.Body).Decode(&cached))
					if cached.ID != 1 || cached.State != "APPROVED" {
						t.Fatal(cached)
					}
				}
				// A stale GET plus the local receipt still reports the first publication.
				finish("posted/1")
				must(h.Apply(simhub.Step{Op: "sync"}))
				want, code, total, active := "posted/1", 200, 1, 1
				if policy == "key" {
					code = 410
				}
				if policy == "forget" || policy == "reencoded" {
					want, code, total, active = "conflict/0", 201, 2, 2
				}
				if dismiss {
					active--
				}
				finish(want)
				snap := h.Snapshot()
				rows := snap.Truth.Reviews[7]
				var gets, writes, completed int
				for _, call := range snap.Calls {
					if call.Method == "GET" {
						gets++
					}
					if call.Committed {
						writes++
					}
				}
				must(l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM events WHERE phase='completed'").Scan(&completed))
				if gets != 4 || writes != total || completed != 3 {
					t.Fatal(gets, writes, completed)
				}
				changePull(l, func(a *pullRecord) {
					if len(a.Launches) != 0 || len(a.Requests) != 1 || a.current().Verdict != "approved" {
						t.Error("stored verdict changed")
					}
				})
				approved := 0
				for _, r := range rows {
					if r.State == "APPROVED" {
						approved++
					}
				}
				mu.Lock()
				deliveries := sends
				mu.Unlock()
				t.Logf("release=%d stored=%d active=%d fresh=%s", res.StatusCode, len(rows), approved, want)
				if res.StatusCode != code || len(rows) != total || approved != active || deliveries != 3 {
					t.Fatal(rows, deliveries)
				}
			})
		}
	}
}

// Both fixtures serialize index lookup and commit under the gateway lock.
type reviewIndex map[string][]byte

func (index reviewIndex) post(w http.ResponseWriter, h *simhub.Hub, key string, raw []byte) {
	if reply, ok := index[key]; ok {
		if reply == nil {
			http.Error(w, "retired", 410)
			return
		}
		w.Write(reply)
		return
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", fixturePull+"/reviews", bytes.NewReader(raw)))
	if rec.Code == 201 {
		index[key] = rec.Body.Bytes()
	}
	w.WriteHeader(rec.Code)
	w.Write(rec.Body.Bytes())
}

func (index reviewIndex) retire(policy, key string) {
	switch policy {
	case "forget":
		delete(index, key)
	case "key":
		index[key] = nil
	}
}

// Hold discovery empty before the first write. No outstanding requests:
// the next publisher must decide from whatever each side retained.
func TestReviewReceiptLoss(t *testing.T) {
	for _, policy := range []string{"receipt", "key", "forget"} {
		for _, local := range []bool{true, false} {
			for _, dismiss := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/local-%t/dismiss-%t", policy, local, dismiss), func(t *testing.T) {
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
					index := reviewIndex{}
					var mu sync.Mutex
					sends := 0
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.Method != "POST" {
							h.ServeHTTP(w, r)
							return
						}
						raw, err := io.ReadAll(r.Body)
						if err != nil {
							panic(err)
						}
						mu.Lock()
						defer mu.Unlock()
						sends++
						index.post(w, h, string(raw), raw)
						if sends == 1 {
							index.retire(policy, string(raw))
						}
					}))
					defer srv.Close()
					pub := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, keyedRetry: true, retainIDs: true}
					publish := func() string {
						t.Helper()
						r, err := pub.publish(l.ctx, "R8.1/fixture/approved")
						if err != nil {
							return err.Error()
						}
						return fmt.Sprint(r.Value.Data["phase"], "/", r.Value.Data["review"])
					}
					if got := publish(); got != "posted/1" {
						t.Fatal(got)
					}
					if !local {
						l.exec("DELETE FROM publication")
					}
					if dismiss {
						must(h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}))
					}
					stale := publish()
					must(h.Apply(simhub.Step{Op: "sync"}))
					fresh := publish()
					mu.Lock()
					posts := sends
					mu.Unlock()
					wantStale, wantFresh, arrivals, writes := "posted/1", "posted/1", 1, 1
					if !local {
						arrivals = 2
						switch policy {
						case "key":
							wantStale = "POST: 410"
							if dismiss {
								wantFresh = wantStale
								arrivals++
							}
						case "forget":
							wantStale, wantFresh, writes = "posted/2", "conflict/0", 2
							if dismiss {
								wantFresh = wantStale
							}
						}
					}
					var ids string
					must(l.DB.QueryRowContext(l.ctx, "SELECT evidence::text FROM publication").Scan(&ids))
					wantIDs := map[string]string{"posted/1": "{1}", "posted/2": "{2}", "conflict/0": "{1,2}", "POST: 410": "{}"}
					if ids != wantIDs[wantFresh] {
						t.Fatal(ids, wantFresh)
					}
					// Read dismissed matches as possible publication evidence only.
					var rows []simhub.Review
					forgeRead(t, h, "pulls/7/reviews", &rows)
					possible := 0
					for _, row := range rows {
						if row.User["login"] == "fixture" && row.Commit == campaignHead && row.Body == "R8.1/fixture/approved" && (row.State == "APPROVED" || row.State == "DISMISSED") {
							possible++
						}
					}
					if possible != writes {
						t.Fatal(rows)
					}
					t.Logf("stale=%s fresh=%s posts=%d ids=%s possible=%d", stale, fresh, posts, ids, possible)
					snapshot := h.Snapshot()
					commits := 0
					for _, c := range snapshot.Calls {
						if c.Committed {
							commits++
						}
					}
					if stale != wantStale || fresh != wantFresh || posts != arrivals || len(snapshot.Truth.Reviews[7]) != writes || commits != writes {
						t.Fatal(stale, fresh, posts, commits)
					}
				})
			}
		}
	}
}

// Keep the text unchanged while varying the state of the first submission.
func TestDismissedReviewIdentity(t *testing.T) {
	var baseline, dismissal []byte
	const marker = "R8.1/fixture/approved"
	for _, state := range []string{"approved", "changes_requested", "commented"} {
		h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
			{Op: "open", Number: 7, SHA: campaignHead},
			{Op: "review", Number: 7, ID: 1, Actor: "fixture", Text: marker, State: state},
			{Op: "dismiss", Number: 7, ID: 1},
			{Op: "review", Number: 7, ID: 2, Actor: "fixture", Text: marker, State: "approved"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		var rows []simhub.Review
		forgeRead(t, h, "pulls/7/reviews", &rows)
		raw, err := json.Marshal(rows)
		if err != nil || len(rows) != 2 || rows[0].State != "DISMISSED" || rows[1].State != "APPROVED" {
			t.Fatal(rows, err)
		}
		// What if the submitted event was lost but the dismissal survived?
		var submitted, dismissed string
		for _, d := range h.Drain() {
			if d.Event != "pull_request_review" {
				continue
			}
			var event struct {
				Action string
				Review simhub.Review
			}
			if err := json.Unmarshal(d.Body, &event); err != nil {
				t.Fatal(err)
			}
			if event.Review.ID != 1 {
				continue
			}
			switch event.Action {
			case "submitted":
				submitted = event.Review.State
			case "dismissed":
				dismissed = event.Review.State
				if dismissal == nil {
					dismissal = d.Body
				}
				if !bytes.Equal(dismissal, d.Body) {
					t.Fatal("dismissal payload differs", state)
				}
			}
		}
		if submitted != state || dismissed != "dismissed" {
			t.Fatal(submitted, dismissed)
		}
		if baseline == nil {
			baseline = raw
		}
		if !bytes.Equal(raw, baseline) {
			t.Fatal(state, string(raw))
		}
	}
}
