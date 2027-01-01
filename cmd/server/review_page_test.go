package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// Model a gateway serving one review per page in creation order. SimHub
// itself serves a single list, so each page is sliced from a separate GET.
func TestReviewPage(t *testing.T) {
	for _, tc := range []struct {
		mode, outcome string
		total, active int
	}{
		{"first", "posted/3", 3, 2},
		{"first-reserved", "posted/2", 2, 1},
		{"all", "posted/2", 2, 1},
		{"second-failed", "error", 2, 1},
		{"dismiss", "posted/1", 2, 0},
		{"dismiss-refresh", "posted/3", 3, 1},
		{"dismiss-reserved", "posted/1", 2, 0},
		{"replace", "conflict/0", 3, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			const path = fixturePull + "/reviews"
			key := "demo/orbit/7/" + campaignHead + "/item8/plan1/R8.1/fixture/approved"
			match := simhub.Step{Op: "review", Number: 7, Actor: "fixture", Text: key, State: "approved"}
			other := simhub.Step{Op: "review", Number: 7, Actor: "other", Text: "unrelated", State: "commented"}
			change := tc.mode == "dismiss" || tc.mode == "dismiss-refresh" || tc.mode == "dismiss-reserved" || tc.mode == "replace"
			first, second := other, match
			if change {
				first, second = match, other
			}
			first.ID, second.ID = 1, 2
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}, first, second}})
			must(err)
			l.exec("CREATE TABLE publication(intent text PRIMARY KEY, receipt bigint NOT NULL DEFAULT 0, decision text, consumed boolean NOT NULL DEFAULT false, evidence bigint[] NOT NULL DEFAULT '{}')")
			if tc.mode == "first-reserved" || tc.mode == "dismiss-reserved" {
				id := 2
				if change {
					id = 1
				}
				l.exec("INSERT INTO publication(intent,receipt,evidence) VALUES($1,$2,ARRAY[$2::bigint])", key, id)
			}
			var before []simhub.Review
			forgeRead(t, h, "pulls/7/reviews", &before)
			page := before[:1:1]
			if change {
				must(h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}))
				if tc.mode == "replace" {
					match.ID = 3
					must(h.Apply(match))
				}
			}
			single := tc.mode == "first" || tc.mode == "first-reserved"
			if !single {
				for i := 1; ; i++ {
					var rows []simhub.Review
					forgeRead(t, h, "pulls/7/reviews", &rows)
					page = append(page, rows[i])
					if i+1 == len(rows) {
						break
					}
				}
			}
			if tc.mode == "dismiss-refresh" || tc.mode == "dismiss-reserved" {
				forgeRead(t, h, "pulls/7/reviews", &page)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					h.ServeHTTP(w, r)
					return
				}
				if single {
					w.Header().Set("Link", "<"+path+"?page=2>; rel=\"next\"")
				}
				if tc.mode == "second-failed" {
					http.Error(w, "incomplete list", 503)
					return
				}
				json.NewEncoder(w).Encode(page)
			}))
			defer srv.Close()
			pub := &reviewPublisher{db: l.DB, url: srv.URL + path, reserve: true, retainIDs: true}
			r, err := pub.publish(l.ctx, key)
			got := fmt.Sprint(r.Value.Data["phase"], "/", r.Value.Data["review"])
			if err != nil {
				if err.Error() != "GET: 503" {
					t.Fatal(err)
				}
				got = "error"
			}
			rows := h.Snapshot().Truth.Reviews[7]
			active := 0
			for _, row := range rows {
				if row.Body == key && row.State == "APPROVED" {
					active++
				}
			}
			t.Logf("result=%s total=%d active=%d", got, len(rows), active)
			if got != tc.outcome || len(rows) != tc.total || active != tc.active {
				t.Fatal(got, rows)
			}
		})
	}
}
