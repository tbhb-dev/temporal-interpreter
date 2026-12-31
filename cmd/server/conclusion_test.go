package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
)

// One check per fixed pull/head, one historical approval ID. Compare the
// same sequence of writes at three hypothetical destinations.
func TestDelayedConclusion(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		drop, lag, tombstone bool
		want                 string
	}{
		{"delivered", false, false, true, "110"},
		{"frozen", false, true, true, "110"},
		{"forget-dismissal", false, true, false, "111"},
		{"missed", true, false, true, "110"},
		{"missed-frozen", true, true, true, "111"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			h.Drain()
			srv := httptest.NewServer(h)
			defer srv.Close()
			start := startPublisher(l, &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}, true)
			l.finish(start(), "posted")
			var id int64
			var key string
			if err := l.DB.QueryRowContext(l.ctx, "SELECT receipt,intent FROM publication").Scan(&id, &key); err != nil || id == 0 {
				t.Fatal(id, err)
			}
			l.exec(`CREATE TABLE checks(rule int primary key, review bigint, revision int, green bool);
 CREATE TABLE dismissed(review bigint primary key)`)
			l.exec("INSERT INTO checks SELECT n,$1,0,false FROM generate_series(1,3) n", id)
			publish := func(rev int, green bool) {
				l.exec(`UPDATE checks SET revision=$1,green=$2
 WHERE rule=1 OR (rule=2 AND review=$3) OR (rule=3 AND review=$3 AND revision<$1)`, rev, green, id)
			}
			apply := func(s simhub.Step) {
				t.Helper()
				if err := h.Apply(s); err != nil {
					t.Fatal(err)
				}
			}
			if tc.lag {
				apply(simhub.Step{Op: "hold"})
			}
			apply(simhub.Step{Op: "dismiss", Number: 7, ID: id, Drop: tc.drop, Duplicate: !tc.drop})
			// Process signed deliveries in reverse, including a duplicate dismissal.
			events := h.Drain()
			if (tc.drop && len(events) != 1) || (!tc.drop && len(events) != 3) {
				t.Fatal(len(events))
			}
			secret := []byte("local fixture")
			for i := len(events) - 1; i >= 0; i-- {
				req, err := events[i].Request("http://fixture.invalid/", secret)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := github.ValidatePayload(req, secret)
				req.Body.Close()
				var e struct {
					Action string
					Review simhub.Review
				}
				if err != nil || json.Unmarshal(raw, &e) != nil || e.Review.ID != id || e.Review.Commit != campaignHead || e.Review.Body != key || e.Review.User["login"] != "fixture" {
					t.Fatal(e, err)
				}
				if e.Action == "dismissed" {
					publish(2, false)
					if tc.tombstone {
						l.exec("INSERT INTO dismissed VALUES($1) ON CONFLICT DO NOTHING", id)
					}
				}
			}
			// A read can still show the original approval. Does it mint a NEW
			// decision, even though the destination correctly orders revisions?
			refresh := func(rev int) {
				var rs []simhub.Review
				forgeRead(t, h, "pulls/7/reviews", &rs)
				if len(rs) != 1 || rs[0].ID != id || rs[0].Body != key {
					t.Fatal(rs)
				}
				var veto bool
				if err := l.DB.QueryRowContext(l.ctx, "SELECT EXISTS(SELECT FROM dismissed WHERE review=$1)", id).Scan(&veto); err != nil {
					t.Fatal(err)
				}
				publish(rev, rs[0].State == "APPROVED" && !veto)
			}
			check := func(want string) {
				t.Helper()
				var flags string
				if err := l.DB.QueryRowContext(l.ctx, "SELECT string_agg(green::int::text,'' ORDER BY rule) FROM checks").Scan(&flags); err != nil || flags != want {
					t.Fatal(flags, want, err)
				}
			}
			refresh(3)
			if tc.want == "111" {
				check("111")
			} else {
				check("000")
			}
			publish(1, true) // original write finally arrives
			check(tc.want)
			if tc.lag {
				apply(simhub.Step{Op: "sync"})
			}
			refresh(4)
			check("000")
			if len(h.Snapshot().Truth.Reviews[7]) != 1 {
				t.Fatal("extra review")
			}
			t.Logf("late green=%s synchronized=000", tc.want)
		})
	}
}
