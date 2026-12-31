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
	"go.temporal.io/sdk/worker"
)

// Only GitHub and the repair itself are fixtures. Exercise the production
// HTTP adapter in both directions and a disposable Temporal owner.
func TestSimHubPull(t *testing.T) {
	ctx, s, key := durabilityHost(t)
	repo := time.Now().UnixNano()
	h, err := simhub.Run(simhub.Scenario{Repo: pull.Repository, RepoID: repo, Installation: 1})
	if err != nil {
		t.Fatal(err)
	}
	forge := httptest.NewServer(h)
	defer forge.Close()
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
	defer receiver.Close()
	sub, err := s.listenPulls()
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Unsubscribe()
	w := worker.New(s.temporal, key, worker.Options{})
	w.RegisterWorkflow(runtime.PullOwner)
	w.RegisterWorkflow(runtime.PullRepair)
	w.RegisterActivity(s.NextPull)
	w.RegisterActivity(s.CommitPull)
	w.RegisterActivity(s.PrepareRepair)
	if err = w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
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
	drive(simhub.Step{Op: "close", Number: 7})
	id := pull.Observation{Repository: repo}.Owner(7)
	if err = s.temporal.GetWorkflow(ctx, id, "").Get(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var ok bool
	err = s.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM pull_repairs)=1 AND
 (SELECT sum(repeats) FROM pull_deliveries)=1 AND
 (SELECT generation=2 AND head=repeat('b',40) FROM pull_repairs LIMIT 1)`).Scan(&ok)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
}
