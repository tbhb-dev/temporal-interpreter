package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// A rollback to a plain-body writer after a formatted approval. Hold the
// decision fixed. Only how the previous writer indexed and rendered it varies.
func TestReviewRendering(t *testing.T) {
	for _, tc := range []struct {
		index            string
		recognize, stale bool
		rows, writes     int
	}{
		{"body", false, false, 2, 1},
		{"body", true, false, 2, 0},
		{"body", true, true, 2, 1},
		{"intent", false, false, 1, 0},
		{"intent", false, true, 1, 0},
		{"missing", false, false, 1, 1},
		{"missing", true, false, 1, 0},
		{"missing", true, true, 1, 1},
	} {
		name := tc.index
		if tc.recognize {
			name += "/compatible"
		} else {
			name += "/exact"
		}
		if tc.stale {
			name += "/held"
		}
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			seedPublication(l, true)
			key := "demo/orbit/7/" + campaignHead + "/item8/plan1/R8.1/fixture/approved"
			formatted := "Review complete.\n\n" + key
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			apply := func(s simhub.Step) {
				t.Helper()
				if err := h.Apply(s); err != nil {
					t.Fatal(err)
				}
			}
			if tc.stale {
				apply(simhub.Step{Op: "hold"})
			}
			apply(simhub.Step{Op: "review", Number: 7, ID: 1, SHA: campaignHead, Actor: "fixture", Text: formatted, State: "approved"})
			if tc.index != "missing" {
				stored := key
				if tc.index == "body" {
					stored = formatted
				}
				l.exec("INSERT INTO publication(intent,receipt,evidence) VALUES($1,1,'{1}')", stored)
			}
			// Decode exactly one additional spelling on GET. SimHub retains the
			// original body. The publisher still checks actor, state and commit.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || !tc.recognize {
					h.ServeHTTP(w, r)
					return
				}
				var reviews []simhub.Review
				response := httptest.NewRecorder()
				h.ServeHTTP(response, r)
				if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &reviews) != nil {
					w.WriteHeader(500)
					return
				}
				for i := range reviews {
					if reviews[i].Body == formatted {
						reviews[i].Body = key
					}
				}
				json.NewEncoder(w).Encode(reviews)
			}))
			t.Cleanup(srv.Close)
			p := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}
			publish := func() string {
				t.Helper()
				out, err := p.publish(l.ctx, key)
				if err != nil {
					t.Fatal(err)
				}
				return out.Value.Data["phase"].(string)
			}
			first := publish()
			apply(simhub.Step{Op: "sync"})
			again := publish()
			var rows int
			var ids string
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*),max(evidence::text) FILTER (WHERE intent=$1) FROM publication", key).Scan(&rows, &ids); err != nil {
				t.Fatal(err)
			}
			reviews := h.Snapshot().Truth.Reviews[7]
			t.Logf("rows=%d reviews=%d first=%s refreshed=%s ids=%s", rows, len(reviews), first, again, ids)
			want, evidence := "posted", "{1}"
			if tc.writes == 1 {
				evidence = "{2}"
				if tc.recognize {
					want, evidence = "conflict", "{1,2}"
				}
			}
			if rows != tc.rows || len(reviews) != 1+tc.writes || reviews[0].Body != formatted || first != "posted" || again != want || ids != evidence {
				t.Fatal(rows, reviews, first, again, ids)
			}
		})
	}
}
