package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// Keep the archived webhook intact. An internal recheck has a separate
// identity derived from the review and observed owner generation.
func TestReconcileArchivedReview(t *testing.T) {
	for _, tc := range []struct {
		mode                string
		generation, repairs int
	}{
		{"active", 2, 1},
		{"dismissed", 2, 0},
		{"hidden-dismissal", 2, 1},
		{"late-dismissal", 2, 1},
		{"late-push", 3, 0},
		{"unchecked-push", 4, 1},
		{"missing-push", 2, 1},
		{"return", 4, 0},
		{"missing-return", 2, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			p := newSimPull(t)
			defer p.close()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: a})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			p.drive(simhub.Step{Op: "hold"}, simhub.Step{Op: "push", Number: 7, SHA: b, Drop: true}, simhub.Step{Op: "review", Number: 7, ID: 31, State: "changes_requested", Actor: "fixture"})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='review/31' AND disposition='archiveStale')")
			p.drive(simhub.Step{Op: "sync"}, simhub.Step{Op: "replay", Delivery: p.h.Snapshot().Dropped[0].ID})
			p.wait("SELECT count(*)=2 FROM pull_inbox WHERE disposition='refreshHead'")
			var data []byte
			var gen int
			must(p.s.DB.QueryRowContext(p.ctx, `SELECT d.observation,o.generation FROM pull_deliveries d JOIN pull_inbox i USING(seq)
 JOIN pull_owners o USING(run_id) WHERE i.observation_id='review/31'`).Scan(&data, &gen))
			var o pull.Observation
			must(json.Unmarshal(data, &o))
			dismiss := simhub.Step{Op: "dismiss", Number: 7, ID: 31, Drop: true}
			switch tc.mode {
			case "dismissed":
				p.drive(dismiss)
			case "hidden-dismissal":
				p.drive(simhub.Step{Op: "hold"}, dismiss)
			}
			snapshots, err := p.s.pulls.lookup(p.ctx, o)
			must(err)
			if len(snapshots) != 1 || snapshots[0].Head != o.SHA || snapshots[0].Closed {
				t.Fatal(snapshots)
			}
			active, err := p.currentReason(p.ctx, o)
			must(err)
			switch tc.mode {
			case "late-dismissal":
				p.drive(dismiss)
			case "missing-push":
				p.drive(simhub.Step{Op: "push", Number: 7, SHA: c, Drop: true})
			case "missing-return":
				p.drive(simhub.Step{Op: "push", Number: 7, SHA: c, Drop: true}, simhub.Step{Op: "push", Number: 7, SHA: b, Drop: true})
			case "late-push", "unchecked-push", "return":
				p.drive(simhub.Step{Op: "push", Number: 7, SHA: c})
				p.wait("SELECT count(*)=3 FROM pull_inbox WHERE disposition='refreshHead'")
			}
			if tc.mode == "return" {
				p.drive(simhub.Step{Op: "push", Number: 7, SHA: b})
				p.wait("SELECT count(*)=4 FROM pull_inbox WHERE disposition='refreshHead'")
			}
			if active {
				for i := range 2 {
					tx, err := p.s.DB.BeginTx(p.ctx, nil)
					must(err)
					defer tx.Rollback()
					id := o.Owner(7)
					var current bool
					must(tx.QueryRowContext(p.ctx, "SELECT generation=$2 AND head=$3 AND NOT closed FROM pull_owners WHERE run_id=$1 FOR UPDATE", id, gen, o.SHA).Scan(&current))
					if !current && tc.mode != "unchecked-push" {
						must(tx.Rollback())
						break
					}
					check := o
					check.Key = fmt.Sprintf("check/%s/%d", o.Key, gen)
					body, err := json.Marshal(check)
					must(err)
					var seq int64
					must(tx.QueryRowContext(p.ctx, "INSERT INTO pull_deliveries(delivery,digest,observation,ready_at) VALUES($1,'fixture',$2,NULL) RETURNING seq", fmt.Sprintf("fixture-check-%d", i), body).Scan(&seq))
					_, err = pull.Enqueue(p.ctx, tx, p.s.pulls.revision, seq, check, snapshots[0], false)
					must(err)
					must(tx.Commit())
					p.s.wakePull(id)
				}
			}
			if tc.repairs > 0 {
				p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE status='prepared')")
			}
			p.drive(simhub.Step{Op: "sync"})
			final, err := p.currentReason(p.ctx, o)
			must(err)
			var owner, checks, repairs, archived int
			var head string
			must(p.s.DB.QueryRowContext(p.ctx, `SELECT generation,head,
 (SELECT count(*) FROM pull_inbox WHERE observation_id LIKE 'check/%'),
 (SELECT count(*) FROM pull_repairs),
 (SELECT count(*) FROM pull_inbox WHERE observation_id='review/31' AND disposition='archiveStale')
 FROM pull_owners`).Scan(&owner, &head, &checks, &repairs, &archived))
			remote := p.h.Snapshot().Truth.Pulls[7].Head.SHA
			if (remote != head) != (tc.mode == "missing-push" || tc.mode == "unchecked-push") {
				t.Fatal(head, remote)
			}
			t.Logf("generation=%d active=%t finalReviewActive=%t checks=%d repairs=%d", owner, active, final, checks, repairs)
			if owner != tc.generation || checks != tc.repairs || repairs != tc.repairs || archived != 1 || active != (tc.mode != "dismissed") || final == strings.Contains(tc.mode, "dismiss") {
				t.Fatal("unexpected recheck")
			}
		})
	}
}
