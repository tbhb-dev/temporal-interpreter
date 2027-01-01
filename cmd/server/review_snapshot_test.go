package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// The review really targets B. The first pull lookup still sees A.
func TestReviewSnapshot(t *testing.T) {
	for _, mode := range []string{"same-id", "new-id", "push-later", "reread", "still-stale", "dismissed"} {
		t.Run(mode, func(t *testing.T) {
			p := newSimPull(t)
			defer p.close()
			a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: a})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			p.drive(simhub.Step{Op: "hold"}, simhub.Step{Op: "push", Number: 7, SHA: b, Drop: true})
			var delivered simhub.Delivery
			p.accepted = func(d simhub.Delivery) { delivered = d }
			fresh := mode == "reread" || mode == "dismissed"
			lookup := p.s.pulls.lookup
			var reads []string
			p.s.pulls.lookup = func(ctx context.Context, o pull.Observation) ([]pull.Snapshot, error) {
				snapshots, err := lookup(ctx, o)
				if err != nil || o.Key != "review/31" {
					return snapshots, err
				}
				if len(snapshots) != 1 {
					t.Fatal(snapshots)
				}
				reads = append(reads, snapshots[0].Head)
				if len(reads) == 1 && (fresh || mode == "still-stale") && snapshots[0].Head != o.SHA {
					if mode == "dismissed" {
						if err := p.h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 31, Drop: true}); err != nil {
							t.Fatal(err)
						}
					}
					if fresh {
						if err := p.h.Apply(simhub.Step{Op: "sync"}); err != nil {
							t.Fatal(err)
						}
					}
					snapshots, err = lookup(ctx, o)
					if err != nil || len(snapshots) != 1 {
						t.Fatal(snapshots, err)
					}
					reads = append(reads, snapshots[0].Head)
				}
				return snapshots, err
			}
			p.drive(simhub.Step{Op: "review", Number: 7, ID: 31, State: "changes_requested", Actor: "fixture"})
			p.accepted = nil
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='review/31' AND disposition IS NOT NULL)")
			if !fresh {
				p.drive(simhub.Step{Op: "sync"})
			}
			wantHead, wantAction, wantReads := a, "archiveStale", a
			switch mode {
			case "same-id":
				p.drive(simhub.Step{Op: "replay", Delivery: delivered.ID})
			case "new-id":
				delivered.ID += "-copy"
				req, err := delivered.Request("http://127.0.0.1:8091/", p.s.secret)
				if err != nil {
					t.Fatal(err)
				}
				res := httptest.NewRecorder()
				p.s.webhook().ServeHTTP(res, req.WithContext(p.ctx))
				if res.Code != 202 {
					t.Fatal(res.Code, res.Body.String())
				}
				p.drive()
				wantReads += b
			case "push-later":
				p.drive(simhub.Step{Op: "replay", Delivery: p.h.Snapshot().Dropped[0].ID})
				p.wait("SELECT count(*)=2 FROM pull_inbox WHERE disposition='refreshHead'")
				wantHead = b
			case "reread", "dismissed":
				wantReads += b
				wantHead, wantAction = b, "startFix"
				p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE status='prepared')")
			case "still-stale":
				wantReads += a
			}
			var head, action, sha string
			var count, repairs int
			wantRepairs := 0
			if fresh {
				wantRepairs = 1
			}
			err := p.s.DB.QueryRowContext(p.ctx, `SELECT o.head,i.disposition,i.input->'data'->>'reviewed',
 (SELECT count(*) FROM pull_inbox WHERE observation_id='review/31'),(SELECT count(*) FROM pull_repairs)
 FROM pull_inbox i JOIN pull_owners o USING(run_id) WHERE i.observation_id='review/31'`).Scan(&head, &action, &sha, &count, &repairs)
			if err != nil || head != wantHead || action != wantAction || sha != b || count != 1 || strings.Join(reads, "") != wantReads || repairs != wantRepairs {
				t.Fatal(head, action, sha, count, repairs, reads, err)
			}
			active, err := p.currentReason(p.ctx, pull.Observation{Kind: "ReviewSubmitted", Number: 7, Review: "31", SHA: b, State: "changes_requested"})
			if err != nil || active != (mode != "dismissed") {
				t.Fatal(active, err)
			}
			t.Logf("lookups=%d owner=%.1s action=%s repairs=%d active=%t", len(reads), head, action, repairs, active)
		})
	}
}
