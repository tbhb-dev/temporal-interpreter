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
				index := map[string][]byte{}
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
					if reply, ok := index[key(raw)]; ok {
						if reply == nil {
							http.Error(w, "retired", 410)
							return
						}
						w.Write(reply)
						return
					}
					rec := httptest.NewRecorder()
					h.ServeHTTP(rec, httptest.NewRequest("POST", path, bytes.NewReader(raw)))
					if rec.Code == 201 {
						index[key(raw)] = rec.Body.Bytes()
					}
					w.WriteHeader(rec.Code)
					w.Write(rec.Body.Bytes())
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
				switch policy {
				case "forget":
					delete(index, key(raw))
				case "key":
					index[key(raw)] = nil
				}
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
