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
			h, p, key := interruptedApproval(l, loss)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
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
				if _, err := p.invoke(nil, l.ctx, "", ir.Call{}); err == nil || err.Error() != "no eligible approval" {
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

func interruptedApproval(l *lab, loss string) (*simhub.Hub, *reviewPublisher, string) {
	seedPublication(l, true)
	must := func(err error) {
		l.t.Helper()
		if err != nil {
			l.t.Fatal(err)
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
	l.t.Cleanup(srv.Close)
	p := reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true, stopBeforeSend: loss == "before-send"}
	if _, err := p.invoke(nil, l.ctx, "", ir.Call{}); err == nil {
		l.t.Fatal("expected interrupted publication")
	}
	p.stopBeforeSend = false
	var key string
	must(l.DB.QueryRowContext(l.ctx, "UPDATE publication SET decision='retry' WHERE receipt=0 RETURNING intent").Scan(&key))
	return h, &p, key
}

// Keep R8.1 unchanged. F2 opens and closes before the POST. Compare
// withdrawing an unspent grant with retroactively changing a spent one.
func TestReviewGrantWindow(t *testing.T) {
	for _, loss := range []string{"before-send", "hidden"} {
		for _, edge := range []string{"keep", "before", "reserve", "post"} {
			t.Run(loss+"/"+edge, func(t *testing.T) {
				l := newLab(t)
				h, p, key := interruptedApproval(l, loss)
				var changed bool
				cycle := func() {
					t.Helper()
					changePull(l, func(a *pullRecord) { a.Open = []string{"F2"} })
					if edge != "keep" {
						result, err := l.DB.ExecContext(l.ctx, "UPDATE publication SET decision=NULL WHERE intent=$1 AND decision='retry' AND NOT consumed", key)
						if err != nil {
							t.Fatal(err)
						}
						n, err := result.RowsAffected()
						if err != nil || (n == 1) != (edge != "post") {
							t.Fatal(n, err)
						}
					}
					changePull(l, func(a *pullRecord) { a.Open = nil })
					changed = true
				}
				if edge == "before" || edge == "keep" {
					cycle()
				}
				p.before = func(point string) {
					if point == edge {
						cycle()
					}
				}
				invoke := func() string {
					t.Helper()
					result, err := p.invoke(nil, l.ctx, "", ir.Call{})
					if err != nil {
						t.Fatal(err)
					}
					return result.Value.Data["phase"].(string)
				}
				phase := invoke()
				p.before = nil
				var used bool
				if err := l.DB.QueryRowContext(l.ctx, "SELECT consumed FROM publication WHERE intent=$1", key).Scan(&used); err != nil {
					t.Fatal(err)
				}
				sent := edge == "keep" || edge == "post"
				want := "unresolved"
				n := 0
				if sent {
					want = "posted"
					n++
				}
				if loss == "hidden" {
					n++
				}
				if !changed || phase != want || used != sent || len(h.Snapshot().Truth.Reviews[7]) != n {
					t.Fatal(changed, phase, used, n)
				}
				if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
					t.Fatal(err)
				}
				after := invoke()
				expected := []string{"unresolved", "posted", "conflict"}[n]
				t.Logf("consumed=%t first=%s afterSync=%s reviews=%d", used, phase, after, n)
				if after != expected || len(h.Snapshot().Truth.Reviews[7]) != n {
					t.Fatal(after, n)
				}
				changePull(l, func(a *pullRecord) {
					if len(a.Launches) != 0 || a.action() != "approved" || a.current().ID != 8 || a.current().Revision != 1 {
						t.Error(a)
					}
				})
			})
		}
	}
}
