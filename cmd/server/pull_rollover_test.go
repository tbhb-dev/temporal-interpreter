package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// The 40th pass commits a reservation. The new Temporal run owns the
// repair. Change the head while its fixture is still working, without
// delivering a wake, and then return to the same SHA as generation one.
func TestPullRollover(t *testing.T) {
	ctx, s, key := durabilityHost(t)
	raw, err := os.ReadFile("../../examples/pull-events.json")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.saveRaw(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	s.pulls = &pulls{revision: rev, queue: key}
	repo := time.Now().UnixNano()
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	id := pull.Observation{Repository: repo}.Owner(7)
	enqueue := func(n int, kind, head string) {
		t.Helper()
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		o := pull.Observation{Repository: repo, Number: 7, Key: fmt.Sprint(n), Kind: kind, SHA: head, Job: "slugify", Failed: true, Conclusion: "failure"}
		delivery, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		var seq int64
		if err = tx.QueryRowContext(ctx, `INSERT INTO pull_deliveries(delivery,digest,observation,ready_at) VALUES ($1,'fixture',$2,NULL) RETURNING seq`, o.Key, delivery).Scan(&seq); err != nil {
			t.Fatal(err)
		}
		got, err := pull.Enqueue(ctx, tx, rev, seq, o, pull.Snapshot{Number: 7, Head: head, Closed: kind == "Closed"}, true)
		if err != nil || got != id {
			t.Fatal(got, err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	for n := 1; n < 40; n++ {
		enqueue(n, "Pushed", a)
	}
	enqueue(40, "JobCompleted", a)
	blocked, release := make(chan string, 1), make(chan struct{})
	w := worker.New(s.temporal, key, worker.Options{})
	w.RegisterWorkflow(runtime.PullOwner)
	w.RegisterWorkflow(runtime.PullRepair)
	w.RegisterActivity(s.NextPull)
	w.RegisterActivity(s.CommitPull)
	w.RegisterActivityWithOptions(func(ctx context.Context, repair string) (string, error) {
		if repair == id+"-fix-1" {
			select {
			case blocked <- repair:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return s.PrepareRepair(ctx, repair)
	}, activity.RegisterOptions{Name: "PrepareRepair"})
	if err = w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	run, err := s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: key, WorkflowExecutionTimeout: 90 * time.Second}, runtime.PullOwner, id, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	old := run.GetRunID()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-blocked:
	}
	enqueue(41, "JobCompleted", b)
	close(release)
	wait := func(q string) {
		t.Helper()
		for {
			var ok bool
			if err := s.DB.QueryRowContext(ctx, q).Scan(&ok); err != nil {
				t.Fatal(err)
			}
			if ok {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal(q, ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	wait("SELECT EXISTS (SELECT FROM pull_repairs WHERE generation=2 AND status='prepared')")
	enqueue(42, "JobCompleted", a)
	s.sweepPulls()
	wait("SELECT EXISTS (SELECT FROM pull_inbox WHERE generation=3 AND disposition='budgetExhausted')")
	var spent, generation, questions int
	var head, revision string
	err = s.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM pull_repairs),o.generation,o.head,r.revision,
 (SELECT count(*) FROM questions WHERE run_id=o.question_id AND dirty)
 FROM pull_owners o JOIN runs r ON o.run_id=r.id WHERE r.id=$1`, id).Scan(&spent, &generation, &head, &revision, &questions)
	if err != nil || spent != 2 || generation != 3 || head != a || revision != rev || questions != 1 {
		t.Fatal(spent, generation, head, revision, questions, err)
	}
	enqueue(43, "Closed", a)
	s.sweepPulls()
	if err = run.Get(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var runs, steps, last, events int
	err = s.DB.QueryRowContext(ctx, `SELECT count(distinct payload->>'temporalRun'),count(distinct step),max(step),count(*)
 FROM events WHERE run_id=$1`, id).Scan(&runs, &steps, &last, &events)
	if err != nil || runs != 2 || steps != last || steps != events || old == run.GetRunID() {
		t.Fatal(runs, steps, last, events, err)
	}
	var remaining int
	if err = s.DB.QueryRowContext(ctx, "SELECT count(*) FROM ("+pull.Pending+") p").Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal(remaining, err)
	}
	t.Logf("43 observations across %d runs and %d steps. A-B-A spent %d repairs, asked %d Question", runs, steps, spent, questions)
}
