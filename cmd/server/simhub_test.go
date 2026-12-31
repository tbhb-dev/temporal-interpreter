package main

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/worker"
)

type simPull struct {
	accepted func(simhub.Delivery)
	gh       *github.Client
	ctx      context.Context
	s        *server
	h        *simhub.Hub
	drive    func(...simhub.Step)
	wait     func(string)
	close    func()
}

// Only GitHub and the repair itself are fixtures. Exercise the production
// HTTP adapter in both directions and a disposable Temporal owner.
func newSimPull(t *testing.T, hooks ...interceptor.WorkerInterceptor) *simPull {
	t.Helper()
	ctx, s, key := durabilityHost(t)
	repo := time.Now().UnixNano()
	h, err := simhub.Run(simhub.Scenario{Repo: pull.Repository, RepoID: repo, Installation: 1})
	if err != nil {
		t.Fatal(err)
	}
	forge := httptest.NewServer(h)
	t.Cleanup(forge.Close)
	base := forge.URL + "/"
	gh, err := github.NewClient(github.WithHTTPClient(forge.Client()), github.WithURLs(&base, &base))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../examples/pull-events.json")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.saveRaw(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	s.secret = []byte("simulated-hook")
	s.pulls = &pulls{revision: rev, subject: key, queue: key, required: map[string]bool{"slugify": true}, lookup: func(ctx context.Context, o pull.Observation) ([]pull.Snapshot, error) {
		owner, name, _ := strings.Cut(pull.Repository, "/")
		return lookupPulls(ctx, gh, owner, name, o)
	}}
	receiver := httptest.NewServer(s.webhook())
	t.Cleanup(receiver.Close)
	sub, err := s.listenPulls()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sub.Unsubscribe() })
	w := worker.New(s.temporal, key, worker.Options{Interceptors: hooks})
	w.RegisterWorkflow(runtime.PullOwner)
	w.RegisterWorkflow(runtime.PullRepair)
	w.RegisterActivity(s.NextPull)
	w.RegisterActivity(s.CommitPull)
	w.RegisterActivity(s.PrepareRepair)
	if err = w.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Stop)
	p := &simPull{gh: gh, ctx: ctx, s: s, h: h}
	drive := func(steps ...simhub.Step) {
		t.Helper()
		for _, v := range steps {
			if err := h.Apply(v); err != nil {
				t.Fatal(err)
			}
		}
		for _, d := range h.Drain() {
			req, err := d.Request(receiver.URL, s.secret)
			if err != nil {
				t.Fatal(err)
			}
			res, err := receiver.Client().Do(req.WithContext(ctx))
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != 202 {
				t.Fatal(res.Status)
			}
			if p.accepted != nil {
				p.accepted(d)
			}
		}
		for {
			more, err := s.dispatchPull(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !more {
				break
			}
		}
	}
	wait := func(sql string) {
		t.Helper()
		for {
			var yes bool
			if err := s.DB.QueryRowContext(ctx, sql).Scan(&yes); err != nil {
				t.Fatal(err)
			}
			if yes {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal(sql, ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	p.drive, p.wait = drive, wait
	p.close = func() {
		drive(simhub.Step{Op: "close", Number: 7})
		id := pull.Observation{Repository: repo}.Owner(7)
		if err := s.temporal.GetWorkflow(ctx, id, "").Get(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestSimHubPull(t *testing.T) {
	p := newSimPull(t)
	ctx, s, drive, wait := p.ctx, p.s, p.drive, p.wait
	drive(simhub.Step{Op: "fault", Fault: "503"}, simhub.Step{Op: "open", Number: 7, SHA: strings.Repeat("a", 40)})
	// Bring the production retry forward without sleeping for its 30s backoff.
	res, err := s.DB.ExecContext(ctx, "UPDATE pull_deliveries SET ready_at=now() WHERE error='GitHub lookup pending' AND ready_at IS NOT NULL")
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatal("missing delayed retry")
	}
	drive()
	wait("SELECT EXISTS (SELECT FROM pull_inbox WHERE disposition IS NOT NULL)")
	drive(simhub.Step{Op: "job", ID: 31, Name: "slugify", Number: 7, State: "success", Delay: 5000},
		simhub.Step{Op: "push", Number: 7, SHA: strings.Repeat("b", 40), Drop: true},
		simhub.Step{Op: "job", ID: 32, Name: "slugify", Number: 7, State: "failure", Duplicate: true},
		simhub.Step{Op: "advance", MS: 5000})
	wait("SELECT EXISTS (SELECT FROM pull_repairs WHERE status='prepared')")
	wait("SELECT EXISTS (SELECT FROM pull_inbox WHERE observation_id='job/31' AND disposition='archiveStale')")
	p.close()
	var ok bool
	err = s.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM pull_repairs)=1 AND
 (SELECT sum(repeats) FROM pull_deliveries)=1 AND
 (SELECT generation=2 AND head=repeat('b',40) FROM pull_repairs LIMIT 1)`).Scan(&ok)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
}

// The assertions describe what the shipped graph did. A negative result
// here is a reproducible counterexample, not a proposed repair policy.
func TestPullFreshness(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		generation   int
	}{
		{"failure", "startFix", 1},
		{"new-attempt", "startFix", 1},
		{"dismissed", "startFix", 1},
		{"changed", "archiveStale", 2},
		{"returned", "startFix", 3},
		{"missed-pushes", "startFix", 1},
		{"empty-association", "missing", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newSimPull(t)
			defer p.close()
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: campaignHead})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			old := simhub.Step{Op: "job", Number: 7, ID: 31, Run: 80, Attempt: 1, Name: "slugify", State: "failure", Delay: 100}
			key := "job/31"
			if tc.name == "dismissed" {
				old = simhub.Step{Op: "review", Number: 7, ID: 31, State: "changes_requested", Actor: "fixture", Delay: 100}
				key = "review/31"
			}
			p.drive(old)
			switch tc.name {
			case "new-attempt":
				p.drive(simhub.Step{Op: "job", Number: 7, ID: 32, Run: 80, Attempt: 2, Name: "slugify", State: "success"})
				p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='job/32' AND disposition='reconcile')")
			case "dismissed":
				p.drive(simhub.Step{Op: "dismiss", Number: 7, ID: 31})
				p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='reconcile')")
			case "changed", "returned", "missed-pushes":
				drop := tc.name == "missed-pushes"
				p.drive(simhub.Step{Op: "push", Number: 7, SHA: strings.Repeat("b", 40), Drop: drop})
				if tc.name != "changed" {
					p.drive(simhub.Step{Op: "push", Number: 7, SHA: campaignHead, Drop: drop})
				}
			case "empty-association":
				p.drive(simhub.Step{Op: "fault", Fault: "empty-association"})
			}
			p.drive(simhub.Step{Op: "advance", MS: 100})
			if tc.action == "missing" {
				// Replay the exact signed delivery after associations recover.
				var delivery string
				if err := p.s.DB.QueryRowContext(p.ctx, `SELECT delivery FROM pull_deliveries WHERE observation->>'Key'=$1 AND ready_at IS NULL AND coalesce(cardinality(targets),0)=0`, key).Scan(&delivery); err != nil {
					t.Fatal(err)
				}
				p.drive(simhub.Step{Op: "replay", Delivery: delivery})
				var repeated bool
				if err := p.s.DB.QueryRowContext(p.ctx, "SELECT repeats=1 AND ready_at IS NULL FROM pull_deliveries WHERE delivery=$1", delivery).Scan(&repeated); err != nil || !repeated {
					t.Fatal(repeated, err)
				}
				repo := p.h.Snapshot().Truth.Pulls[7].Base.Repo.ID
				pulls, err := p.s.pulls.lookup(p.ctx, pull.Observation{Repository: repo, SHA: campaignHead})
				if err != nil || len(pulls) != 1 || pulls[0].Number != 7 {
					t.Fatal(pulls, err)
				}
			} else {
				p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='" + key + "' AND disposition IS NOT NULL)")
				if tc.action == "startFix" {
					p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE status='prepared')")
				}
			}
			var action string
			var generation, repairs int
			if err := p.s.DB.QueryRowContext(p.ctx, `SELECT generation,coalesce((SELECT disposition FROM pull_inbox WHERE observation_id=$1),'missing'),(SELECT count(*) FROM pull_repairs) FROM pull_owners`, key).Scan(&generation, &action, &repairs); err != nil {
				t.Fatal(err)
			}
			truth := p.h.Snapshot().Truth
			t.Logf("generation=%d forge=%d action=%s repairs=%d", generation, truth.Pulls[7].Generation, action, repairs)
			wantRepairs := 0
			if tc.action == "startFix" {
				wantRepairs = 1
			}
			if generation != tc.generation || action != tc.action || repairs != wantRepairs {
				t.Fatal("unexpected dispatch")
			}
			if tc.name == "missed-pushes" && truth.Pulls[7].Generation != 3 {
				t.Fatal("missing ABA")
			}
		})
	}
}
