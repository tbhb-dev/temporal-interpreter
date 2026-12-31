package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// Only the association test rearms empty results. A filtered observation
// also has no targets, so these two policies cannot share that signal.
func TestAssociationRecheck(t *testing.T) {
	for _, tc := range []struct {
		name         string
		empty, reads int
		repair       bool
	}{
		{"immediate", 0, 1, true},
		{"once", 1, 2, true},
		{"twice", 2, 3, true},
		{"past-budget", 3, 3, false},
		{"unrelated", 0, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newSimPull(t)
			defer p.close()
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: campaignHead})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			if _, err := p.s.DB.ExecContext(p.ctx, "ALTER TABLE pull_deliveries ADD rechecks int NOT NULL DEFAULT 0"); err != nil {
				t.Fatal(err)
			}
			if tc.empty > 0 {
				p.drive(simhub.Step{Op: "fault", Fault: "empty-association", Count: tc.empty})
			}
			sha := campaignHead
			if tc.name == "unrelated" {
				sha = strings.Repeat("b", 40)
			}
			p.drive(simhub.Step{Op: "job", ID: 31, SHA: sha, Name: "slugify", State: "failure", Duplicate: true})
			// Two scanners compete for one rearm before each dispatch. The third
			// pass checks exhaustion. No timer or production sweep is installed.
			for pass := 1; pass <= 3; pass++ {
				var pair sync.WaitGroup
				var claims atomic.Int64
				for range 2 {
					pair.Go(func() {
						res, err := p.s.DB.ExecContext(p.ctx, `UPDATE pull_deliveries SET ready_at=now(),rechecks=rechecks+1
 WHERE observation->>'Kind'='JobCompleted' AND ready_at IS NULL AND error=''
 AND coalesce(cardinality(targets),0)=0 AND rechecks<2`)
						if err != nil {
							t.Error(err)
							return
						}
						n, err := res.RowsAffected()
						if err != nil {
							t.Error(err)
							return
						}
						claims.Add(n)
					})
				}
				pair.Wait()
				want := int64(0)
				if pass < tc.reads {
					want = 1
				}
				if claims.Load() != want {
					t.Fatalf("pass=%d claims=%d", pass, claims.Load())
				}
				p.drive()
			}
			if tc.repair {
				p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE status='prepared')")
			}
			var scans, repeats, inbox, repairs int
			if err := p.s.DB.QueryRowContext(p.ctx, `SELECT rechecks,repeats,(SELECT count(*) FROM pull_inbox WHERE observation_id='job/31'),
 (SELECT count(*) FROM pull_repairs) FROM pull_deliveries WHERE observation->>'Key'='job/31' AND ready_at IS NULL`).Scan(&scans, &repeats, &inbox, &repairs); err != nil {
				t.Fatal(err)
			}
			reads := 0
			for _, call := range p.h.Snapshot().Calls {
				if strings.Contains(call.Path, "/commits/") {
					reads++
				}
			}
			// Independent probe after the budget, never delivered to the owner.
			pulls, err := p.s.pulls.lookup(p.ctx, pull.Observation{Repository: p.h.Snapshot().Truth.Pulls[7].Base.Repo.ID, SHA: sha})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("reads=%d rechecks=%d repeats=%d inbox=%d repairs=%d laterTargets=%d", reads, scans, repeats, inbox, repairs, len(pulls))
			if reads != tc.reads || scans != reads-1 || repeats != 1 || inbox != repairs || repairs > 1 || (repairs == 1) != tc.repair || (len(pulls) == 0) != (tc.name == "unrelated") {
				t.Fatal("unexpected association recovery")
			}
		})
	}
}

// In these fixtures each endpoint returns one page. Check the identity
// behind the delayed reason before handing any targets to the real router.
func (p simPull) currentReason(ctx context.Context, o pull.Observation) (bool, error) {
	owner, repo, _ := strings.Cut(pull.Repository, "/")
	switch {
	case o.Kind == "JobCompleted" && o.Failed:
		id, err := strconv.ParseInt(strings.TrimPrefix(o.Key, "job/"), 10, 64)
		if err != nil {
			return false, err
		}
		job, _, err := p.gh.Actions.GetWorkflowJobByID(ctx, owner, repo, id)
		if err != nil {
			return false, err
		}
		jobs, _, err := p.gh.Actions.ListWorkflowJobs(ctx, owner, repo, job.GetRunID(), nil)
		if err != nil {
			return false, err
		}
		for _, j := range jobs.Jobs {
			if j.GetID() == id && j.GetRunAttempt() == job.GetRunAttempt() && j.GetHeadSHA() == o.SHA && j.GetName() == o.Job && j.GetConclusion() == "failure" {
				return true, nil
			}
		}
		return false, nil
	case o.Kind == "ReviewSubmitted" && o.State == "changes_requested":
		reviews, _, err := p.gh.PullRequests.ListReviews(ctx, owner, repo, o.Number, nil)
		if err != nil {
			return false, err
		}
		for _, r := range reviews {
			if fmt.Sprint(r.GetID()) == o.Review && r.GetCommitID() == o.SHA && r.GetState() == "CHANGES_REQUESTED" {
				return true, nil
			}
		}
		return false, nil
	}
	return true, nil
}

func TestReasonRecheck(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		review, changed, held, repair bool
	}{
		{"failed", false, false, false, true},
		{"rerun", false, true, false, false},
		{"hidden-rerun", false, true, true, true},
		{"requested", true, false, false, true},
		{"dismissed", true, true, false, false},
		{"hidden-dismissal", true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newSimPull(t)
			defer p.close()
			lookup := p.s.pulls.lookup
			p.s.pulls.lookup = func(ctx context.Context, o pull.Observation) ([]pull.Snapshot, error) {
				targets, err := lookup(ctx, o)
				if err != nil || len(targets) == 0 {
					return targets, err
				}
				ok, err := p.currentReason(ctx, o)
				if !ok {
					return nil, err
				}
				return targets, nil
			}
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: campaignHead})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			old := simhub.Step{Op: "job", Number: 7, ID: 31, Run: 80, Attempt: 1, Name: "slugify", State: "failure", Delay: 100}
			change := simhub.Step{Op: "job", Number: 7, ID: 32, Run: 80, Attempt: 2, Name: "slugify", State: "success"}
			if tc.review {
				old = simhub.Step{Op: "review", Number: 7, ID: 31, State: "changes_requested", Actor: "fixture", Delay: 100}
				change = simhub.Step{Op: "dismiss", Number: 7, ID: 31}
			}
			p.drive(old)
			if tc.held {
				p.drive(simhub.Step{Op: "hold"})
			}
			if tc.changed {
				p.drive(change)
				p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='reconcile')")
			}
			p.drive(simhub.Step{Op: "advance", MS: 100})
			p.drive(simhub.Step{Op: "sync"})
			if tc.repair {
				var found bool
				if err := p.s.DB.QueryRowContext(p.ctx, "SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id IN ('review/31','job/31'))").Scan(&found); err != nil || !found {
					t.Fatal("reason did not reach inbox", err)
				}
				p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE status='prepared')")
			}
			var inbox, repairs, pending int
			if err := p.s.DB.QueryRowContext(p.ctx, `SELECT (SELECT count(*) FROM pull_inbox WHERE observation_id IN ('review/31','job/31')),
 (SELECT count(*) FROM pull_repairs),(SELECT count(*) FROM pull_deliveries WHERE ready_at IS NOT NULL)`).Scan(&inbox, &repairs, &pending); err != nil {
				t.Fatal(err)
			}
			checks := 0
			for _, c := range p.h.Snapshot().Calls {
				if strings.HasSuffix(c.Path, "/reviews") || strings.Contains(c.Path, "/actions/") {
					checks++
				}
			}
			t.Logf("checks=%d inbox=%d repairs=%d pending=%d", checks, inbox, repairs, pending)
			expected := 2
			if tc.review {
				expected = 1
			}
			if checks != expected || inbox != repairs || repairs > 1 || (repairs == 1) != tc.repair || pending != 0 {
				t.Fatal("unexpected filtering")
			}
		})
	}
}
