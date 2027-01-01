package main

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"go.temporal.io/sdk/client"
)

// Restore only the two domain tables. Temporal, the run projection and the
// destination survive. No other writer is active at either snapshot boundary.
func TestPublicationRestore(t *testing.T) {
	for _, mode := range []string{"visible", "blind", "reserved", "unbound", "bound", "successor"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			apply := func(op string) {
				if err := h.Apply(simhub.Step{Op: op}); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "visible" {
				apply("hold")
			}
			srv := httptest.NewServer(h)
			defer srv.Close()
			p := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}
			start := startPublisher(l, p, true)
			l.exec(`CREATE TABLE saved_subject AS TABLE subject_fixture;
 CREATE TABLE saved_publication AS TABLE publication`)
			if mode == "reserved" {
				// Copy the committed reservation without retaining the later ID.
				l.exec(`CREATE FUNCTION save_reservation() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN INSERT INTO saved_publication VALUES (NEW.*); RETURN NEW; END $$;
 CREATE TRIGGER capture AFTER INSERT ON publication FOR EACH ROW
 EXECUTE FUNCTION save_reservation()`)
			}
			first := start()
			l.finish(first, "posted")
			latest := first
			if mode == "successor" {
				changePull(l, func(a *pullRecord) { a.requireReview("answered"); a.current().Claimed = true })
				latest = start()
				l.finish(latest, "posted")
			}
			var key string
			if err := l.DB.QueryRowContext(l.ctx, "SELECT intent FROM publication WHERE receipt=1").Scan(&key); err != nil {
				t.Fatal(err)
			}
			if mode == "reserved" {
				l.exec("DROP TRIGGER capture ON publication")
			}
			l.exec(`TRUNCATE publication,subject_fixture;
 INSERT INTO publication TABLE saved_publication;
 INSERT INTO subject_fixture TABLE saved_subject`)
			changePull(l, func(a *pullRecord) {
				if a.current().ID != 8 || a.current().Verdict != "approved" {
					t.Fatal(a)
				}
			})
			wantRows := 0
			if mode == "reserved" {
				wantRows = 1
			}
			var rows int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM publication").Scan(&rows); err != nil || rows != wantRows {
				t.Fatal(rows, err)
			}
			// A new handle reads the closed Temporal execution, not the restored DB.
			result := func(run client.WorkflowRun) int64 {
				var v ir.Value
				if err := l.temporal.GetWorkflow(l.ctx, run.GetID(), run.GetRunID()).Get(l.ctx, &v); err != nil || v.Data["phase"] != "posted" {
					t.Fatal(v, err)
				}
				var id int64
				if _, err := fmt.Sscan(fmt.Sprint(v.Data["review"]), &id); err != nil || id <= 0 {
					t.Fatal(v, err)
				}
				return id
			}
			old, newest := result(first), result(latest)
			if old != 1 {
				t.Fatal(old)
			}
			switch mode {
			case "visible", "blind":
				l.finish(start(), "posted")
			case "reserved":
				l.finish(start(), "unresolved")
			case "bound":
				// Positive control: supervisor retained the exact run-to-intent pair.
				if _, err := p.mergeReceipts(l.ctx, key, []int64{old}); err != nil {
					t.Fatal(err)
				}
				l.finish(start(), "posted")
			case "unbound", "successor":
				// Without a surviving binding do not dispatch. Wait for an exact listing.
				var empty []simhub.Review
				forgeRead(t, h, "pulls/7/reviews", &empty)
				if len(empty) != 0 {
					t.Fatal(empty)
				}
			}
			apply("sync")
			if mode == "unbound" || mode == "successor" {
				// Recover by exact observation only. No authority to dispatch from a restored subject.
				var visible []simhub.Review
				forgeRead(t, h, "pulls/7/reviews", &visible)
				var matches []int64
				for _, v := range visible {
					if v.User["login"] == "fixture" && v.Commit == campaignHead && v.Body == key {
						matches = append(matches, v.ID)
					}
				}
				if len(matches) != 1 || matches[0] != old || (mode == "successor" && newest == old) {
					t.Fatal(matches, old, newest)
				}
				if _, err := p.mergeReceipts(l.ctx, key, matches); err != nil {
					t.Fatal(err)
				}
			}
			phase := "posted"
			if mode == "blind" {
				phase = "conflict"
			}
			if mode != "unbound" && mode != "successor" {
				l.finish(start(), phase)
			} else {
				phase = "reconstructed"
			}
			var receipt, n int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT receipt,cardinality(evidence) FROM publication WHERE intent=$1", key).Scan(&receipt, &n); err != nil {
				t.Fatal(err)
			}
			stored := h.Snapshot().Truth.Reviews[7]
			writes := 0
			for _, c := range h.Snapshot().Calls {
				if c.Committed {
					writes++
				}
			}
			want := 1
			if mode == "blind" || mode == "successor" {
				want = 2
			}
			if writes != want || len(stored) != want || (mode == "blind" && (n != 2 || receipt != 2)) || (mode != "blind" && (n != 1 || receipt != 1)) {
				t.Fatal(writes, stored, n, receipt)
			}
			t.Logf("restored reservations=%d temporal=%d latest=%d writes=%d receipt=%d matching IDs=%d phase=%s", rows, old, newest, writes, receipt, n, phase)
		})
	}
}
