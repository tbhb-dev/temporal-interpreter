package main

import (
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// The grant predates a new finding. Compare recovering the receipt with
// retrying the original operation while the same approval is ineligible.
func TestReviewBlocker(t *testing.T) {
	for _, tc := range []struct {
		loss, path, evidence, final string
		prior, writes               int
	}{
		{"before-send", "current", "{}", "{}", 0, 0},
		{"before-send", "bound", "{1}", "{1}", 0, 1},
		{"before-send", "observe", "{}", "{}", 0, 0},
		{"lost", "current", "{}", "{1}", 1, 0},
		{"lost", "bound", "{1}", "{1}", 1, 0},
		{"lost", "observe", "{1}", "{1}", 1, 0},
		{"hidden", "current", "{}", "{1}", 1, 0},
		{"hidden", "bound", "{2}", "{1,2}", 1, 1},
		{"hidden", "observe", "{}", "{1}", 1, 0},
	} {
		loss, path := tc.loss, tc.path
		t.Run(loss+"/"+path, func(t *testing.T) {
			l := newLab(t)
			seedPublication(l, true)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			must(err)
			if loss == "hidden" {
				must(h.Apply(simhub.Step{Op: "hold"}))
			}
			if loss != "before-send" {
				must(h.Apply(simhub.Step{Op: "fault", Method: "POST", Fault: "lost-ack"}))
			}
			srv := httptest.NewServer(h)
			defer srv.Close()
			p := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true, stopBeforeSend: loss == "before-send"}
			invoke := func() error { _, err := p.invoke(nil, l.ctx, "", ir.Call{}); return err }
			if err := invoke(); err == nil {
				t.Fatal("expected interrupted publication")
			}
			p.stopBeforeSend = false
			var key string
			must(l.DB.QueryRowContext(l.ctx, "UPDATE publication SET decision='retry' WHERE receipt=0 RETURNING intent").Scan(&key))
			changePull(l, func(a *pullRecord) { a.Open = []string{"F2"} })
			initial := len(h.Snapshot().Truth.Reviews[7])
			if initial != tc.prior {
				t.Fatal(initial)
			}
			observe := func() {
				t.Helper()
				var reviews []simhub.Review
				forgeRead(t, h, "pulls/7/reviews", &reviews)
				ids := []int64{}
				for _, r := range reviews {
					if r.User["login"] == "fixture" && r.Commit == campaignHead && r.State == "APPROVED" && r.Body == key {
						ids = append(ids, r.ID)
					}
				}
				_, err := p.mergeReceipts(l.ctx, key, ids)
				must(err)
			}
			switch path {
			case "current":
				if err := invoke(); err == nil || err.Error() != "no eligible approval" {
					t.Fatal(err)
				}
			case "bound":
				_, err := p.publish(l.ctx, key)
				must(err)
			case "observe":
				observe()
			}
			check := func(want string, spent bool) {
				t.Helper()
				var ids string
				var used bool
				must(l.DB.QueryRowContext(l.ctx, "SELECT evidence::text,consumed FROM publication WHERE intent=$1", key).Scan(&ids, &used))
				if ids != want || used != spent {
					t.Fatal(ids, used, want, spent)
				}
			}
			extra := tc.writes == 1
			check(tc.evidence, extra)
			writes := len(h.Snapshot().Truth.Reviews[7]) - initial
			if writes != tc.writes {
				t.Fatal(writes)
			}
			must(h.Apply(simhub.Step{Op: "sync"}))
			observe()
			check(tc.final, extra)
			changePull(l, func(a *pullRecord) {
				if len(a.Launches) != 0 || !a.consumeVerdict("RecordApproval").Superseded || len(a.Approvals) != 0 {
					t.Error("blocked approval consumed or rerun")
				}
			})
			t.Logf("prior=%d new=%d evidence=%s consumed=%t afterSync=%s", initial, writes, tc.evidence, extra, tc.final)
		})
	}
}
