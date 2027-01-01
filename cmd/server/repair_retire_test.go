package main

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/faultlab"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// Try retiring a reservation after a signed rerun but before PrepareRepair
// writes a result. The next objection is independent of the failed job.
func TestRepairRetire(t *testing.T) {
	for _, mode := range []string{"keep", "retire", "retire-without-review", "reopen"} {
		t.Run(mode, func(t *testing.T) {
			paused, resume := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			p := newSimPull(t, &activityHooks{hit: func(ctx context.Context, point faultlab.Point, _ int) error {
				if point.Step == "PrepareRepair" && point.Edge == "before" && calls.Add(1) == 1 {
					close(paused)
					select {
					case <-resume:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			}})
			defer func() {
				select {
				case <-resume:
				default:
					close(resume)
				}
			}()
			p.captureInvalidations(t)
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: campaignHead})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			failed := simhub.Step{Op: "job", ID: 31, Run: 80, Attempt: 1, Name: "slugify", Number: 7, State: "failure"}
			p.drive(failed)
			select {
			case <-paused:
			case <-p.ctx.Done():
				t.Fatal(p.ctx.Err())
			}
			p.drive(simhub.Step{Op: "job", ID: 32, Run: 80, Attempt: 2, Name: "slugify", Number: 7, State: "success"})
			if veto, err := p.invalidated(p.ctx, pull.Observation{Key: "job/31"}); err != nil || !veto {
				t.Fatal(veto, err)
			}
			if mode != "keep" {
				result, err := p.s.DB.ExecContext(p.ctx, "UPDATE pull_repairs SET status='retired' WHERE generation=1 AND status='reserved'")
				if err != nil {
					t.Fatal(err)
				}
				if n, err := result.RowsAffected(); err != nil || n != 1 {
					t.Fatal(n, err)
				}
			}
			close(resume)
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='job/32' AND disposition='reconcile')")
			if mode != "retire-without-review" {
				p.drive(simhub.Step{Op: "review", Number: 7, ID: 41, Actor: "fixture", State: "changes_requested"})
				p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='review/41' AND disposition IS NOT NULL)")
			}
			var status, action string
			var prepared, pending bool
			err := p.s.DB.QueryRowContext(p.ctx, `SELECT status,result IS NOT NULL,
 coalesce((SELECT disposition FROM pull_inbox WHERE observation_id='review/41' AND repair_id=r.id),''),
 EXISTS(SELECT FROM (`+pull.Pending+`) p WHERE p.run_id=r.run_id)
 FROM pull_repairs r WHERE generation=1`).Scan(&status, &prepared, &action, &pending)
			if err != nil {
				t.Fatal(err)
			}
			wantStatus, wantAction, wantResults := "retired", "attachEvidence", 1
			if mode == "keep" {
				wantStatus = "prepared"
				wantResults = 2
			}
			if mode == "retire-without-review" {
				wantAction = ""
			}
			t.Logf("first=%s result=%t review=%q pending=%t", status, prepared, action, pending)
			if status != wantStatus || prepared != (mode == "keep") || action != wantAction || pending || calls.Load() != 1 {
				t.Fatal("unexpected first generation")
			}
			if mode == "reopen" {
				if _, err := p.s.DB.ExecContext(p.ctx, "UPDATE pull_repairs SET status='reserved' WHERE generation=1 AND status='retired'"); err != nil {
					t.Fatal(err)
				}
				p.s.sweepPulls()
				p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE generation=1 AND status='prepared')")
				var selected, active string
				err := p.s.DB.QueryRowContext(p.ctx, `SELECT r.result->'reason'->>'tag',i.reason->>'tag'
 FROM pull_repairs r JOIN pull_inbox i ON i.repair_id=r.id
 WHERE i.reason IS NOT NULL AND NOT EXISTS(SELECT FROM invalidated_reasons x WHERE x.seq=i.seq)`).Scan(&selected, &active)
				t.Logf("calls=%d selected=%s active=%s", calls.Load(), selected, active)
				if err != nil || calls.Load() != 2 || selected != "FailedCI" || active != "ChangesRequested" {
					t.Fatal(err, selected, active)
				}
				wantResults = 2
			}
			for i, head := range []string{"b", "c"} {
				failed.ID, failed.Run = int64(33+i), int64(81+i)
				p.drive(simhub.Step{Op: "push", Number: 7, SHA: strings.Repeat(head, 40)}, failed)
				if i == 0 {
					p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE generation=2 AND status='prepared')")
				}
			}
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='job/34' AND disposition IS NOT NULL)")
			var count, results int
			var asked bool
			err = p.s.DB.QueryRowContext(p.ctx, `SELECT i.disposition,o.question_id IS NOT NULL,
 (SELECT count(*) FROM pull_repairs),(SELECT count(result) FROM pull_repairs)
 FROM pull_inbox i JOIN pull_owners o USING(run_id) WHERE observation_id='job/34'`).Scan(&action, &asked, &count, &results)
			t.Logf("rows=%d results=%d last=%s question=%t", count, results, action, asked)
			if err != nil || count != 2 || results != wantResults || action != "budgetExhausted" || !asked {
				t.Fatal(err)
			}
			p.close()
		})
	}
}
