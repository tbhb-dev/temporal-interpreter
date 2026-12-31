package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// The ordinary parser keeps neither the run attempt nor the dismissed
// review ID. Attach just those facts after the receiver accepts the digest.
// This fixture serializes capture before dispatch, with no crash in between.
func (p *simPull) captureInvalidations(t *testing.T) {
	if _, err := p.s.DB.ExecContext(p.ctx, `ALTER TABLE pull_deliveries
 ADD job_run bigint, ADD attempt int, ADD dismissed bigint;
 CREATE VIEW invalidated_reasons AS
 SELECT DISTINCT old.seq FROM pull_deliveries old JOIN pull_deliveries newer
 ON old.observation->>'Repository'=newer.observation->>'Repository'
 WHERE (
 (old.job_run=newer.job_run AND newer.attempt>old.attempt)
 OR (newer.dismissed::text=old.observation->>'Review'
 AND newer.observation->>'Number'=old.observation->>'Number'))`); err != nil {
		t.Fatal(err)
	}
	p.accepted = func(d simhub.Delivery) {
		var event struct {
			Action string
			Job    simhub.Job `json:"workflow_job"`
			Review simhub.Review
		}
		if err := json.Unmarshal(d.Body, &event); err != nil {
			t.Fatal(err)
		}
		switch d.Event {
		case "workflow_job":
			if _, err := p.s.DB.ExecContext(p.ctx, "UPDATE pull_deliveries SET job_run=$1,attempt=$2 WHERE delivery=$3", event.Job.Run, event.Job.Attempt, d.ID); err != nil {
				t.Fatal(err)
			}
		case "pull_request_review":
			if event.Action == "dismissed" {
				if _, err := p.s.DB.ExecContext(p.ctx, "UPDATE pull_deliveries SET dismissed=$1 WHERE delivery=$2", event.Review.ID, d.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func (p *simPull) invalidated(ctx context.Context, o pull.Observation) (bool, error) {
	var veto bool
	err := p.s.DB.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT FROM invalidated_reasons JOIN pull_deliveries USING(seq) WHERE observation->>'Key'=$1)`, o.Key).Scan(&veto)
	return veto, err
}

func TestSignedInvalidation(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		review, missed, veto bool
	}{
		{"rerun", false, false, true},
		{"other-run", false, false, false},
		{"same-attempt", false, false, false},
		{"other-job-new-attempt", false, false, true},
		{"missed-rerun", false, true, false},
		{"dismissal", true, false, true},
		{"other-review", true, false, false},
		{"missed-dismissal", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newSimPull(t)
			defer p.close()
			p.captureInvalidations(t)
			lookup := p.s.pulls.lookup
			var checked, veto bool
			p.s.pulls.lookup = func(ctx context.Context, o pull.Observation) ([]pull.Snapshot, error) {
				targets, err := lookup(ctx, o)
				if err != nil || len(targets) == 0 || !(o.Failed || o.State == "changes_requested") {
					return targets, err
				}
				// Require the old reason to still pass the stale REST check so the
				// signed observation is the only possible reason for withholding it.
				checked, err = p.currentReason(ctx, o)
				if err != nil || !checked {
					return nil, err
				}
				veto, err = p.invalidated(ctx, o)
				if err != nil || veto {
					return nil, err
				}
				return targets, nil
			}
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: campaignHead})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			old := simhub.Step{Op: "job", ID: 31, Number: 7, Run: 80, Attempt: 1, Name: "slugify", State: "failure", Delay: 100}
			newer := simhub.Step{Op: "job", ID: 32, Number: 7, Run: 80, Attempt: 2, Name: "slugify", State: "success", Drop: tc.missed}
			if tc.review {
				old = simhub.Step{Op: "review", ID: 31, Number: 7, Actor: "fixture", State: "changes_requested", Delay: 100}
				newer = simhub.Step{Op: "dismiss", ID: 31, Number: 7, Drop: tc.missed}
			}
			switch tc.name {
			case "other-run":
				newer.Run = 81
			case "same-attempt":
				newer.Attempt = 1
				newer.Name = "lint"
			case "other-job-new-attempt":
				newer.Name = "lint"
			case "other-review":
				p.drive(simhub.Step{Op: "review", Number: 7, ID: 32, Actor: "other", State: "approved", Drop: true})
				newer.ID = 32
			}
			p.drive(old, simhub.Step{Op: "hold"}, newer)
			if !tc.missed {
				p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='reconcile')")
			}
			p.drive(simhub.Step{Op: "advance", MS: 100})
			p.drive(simhub.Step{Op: "sync"})
			if !checked || veto != tc.veto {
				t.Fatalf("stale reason=%t veto=%t", checked, veto)
			}
			if !veto {
				p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE status='prepared')")
			}
			var repairs, inbox, pending int
			if err := p.s.DB.QueryRowContext(p.ctx, `SELECT (SELECT count(*) FROM pull_repairs),
 (SELECT count(*) FROM pull_inbox WHERE observation_id IN ('job/31','review/31')),
 (SELECT count(*) FROM pull_deliveries WHERE ready_at IS NOT NULL)`).Scan(&repairs, &inbox, &pending); err != nil {
				t.Fatal(err)
			}
			t.Logf("stale reason=%t veto=%t inbox=%d repairs=%d pending=%d", checked, veto, inbox, repairs, pending)
			if repairs != inbox || repairs > 1 || (repairs == 0) != veto || pending != 0 {
				t.Fatal("unexpected admission")
			}
		})
	}
}
