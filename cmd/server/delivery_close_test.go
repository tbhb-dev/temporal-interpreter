package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

// The request has reached a fixture destination. The test controls
// its commit independently of the Activity's lifetime.
func TestDeliveryClose(t *testing.T) {
	for _, mode := range []string{"finish", "close", "close-guard", "reopen", "reopen-generation"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			raw, err := os.ReadFile("../../examples/pull-events.json")
			must(err)
			rev, err := l.saveRaw(l.ctx, raw)
			must(err)
			head, commit := strings.Repeat("a", 40), strings.Repeat("c", 40)
			o := pull.Observation{Repository: time.Now().UnixNano(), Number: 7, Kind: "Closed", Key: "closed", SHA: head}
			id := o.Owner(7)
			repair := id + "-fix-1"
			l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,'{}')", id, rev)
			l.exec("INSERT INTO pull_owners(run_id,number,head,closed) VALUES($1,7,$2,false)", id, head)
			l.exec("INSERT INTO pull_repairs(id,run_id,generation,head,status) VALUES($1,$2,1,$3,'prepared')", repair, id, head)
			l.exec("INSERT INTO pull_finishes(repair_id) VALUES($1)", repair)
			l.exec("CREATE TABLE fixture_destination(commits int,closed boolean,generation int); INSERT INTO fixture_destination VALUES(0,false,1)")
			host := worker.New(l.temporal, l.queue, worker.Options{})
			host.RegisterWorkflow(runtime.PullOwner)
			host.RegisterWorkflow(runtime.DeliverRepair)
			host.RegisterActivity(l.NextPull)
			host.RegisterActivity(l.CommitPull)
			host.RegisterActivity(l.EndDelivery)
			must(host.Start())
			defer host.Stop()
			ops := worker.New(l.temporal, "deliver-"+repair, worker.Options{})
			ops.RegisterActivityWithOptions(func(context.Context, int) (map[string]any, error) {
				return map[string]any{"passed": true, "commit": commit, "digest": "fixture"}, nil
			}, activity.RegisterOptions{Name: "BuildCandidate"})
			ops.RegisterActivityWithOptions(func(context.Context, int, string) (review.Reply, error) {
				return review.Reply{Verdict: "approve"}, nil
			}, activity.RegisterOptions{Name: "ReviewCandidate"})
			entered, release := make(chan string, 1), make(chan struct{})
			done := make(chan error, 1)
			unblock := sync.OnceFunc(func() { close(release) })
			ops.RegisterActivityWithOptions(func(ctx context.Context, _ int) error {
				if _, err := l.DB.ExecContext(ctx, "UPDATE pull_finishes SET status='publishing',commit_sha=$1", commit); err != nil {
					return err
				}
				entered <- activity.GetInfo(ctx).WorkflowExecution.RunID
				// Once sent, worker cancellation cannot recall this request.
				select {
				case <-release:
				case <-l.ctx.Done():
					return l.ctx.Err()
				}
				_, err := l.DB.ExecContext(l.ctx, "UPDATE fixture_destination SET commits=commits+1 WHERE (NOT closed OR NOT $1) AND (generation=1 OR NOT $2)", mode != "close", mode == "reopen-generation")
				done <- err
				return err
			}, activity.RegisterOptions{Name: "PushCandidate"})
			must(ops.Start())
			defer ops.Stop()
			defer unblock()
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: l.queue, WorkflowExecutionTimeout: time.Minute}, runtime.PullOwner, id, json.RawMessage(raw))
			must(err)
			var childID string
			select {
			case childID = <-entered:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			child := l.temporal.GetWorkflow(l.ctx, repair+"-delivery", childID)
			if mode == "finish" {
				unblock()
				must(child.Get(l.ctx, nil))
			}
			l.exec("UPDATE fixture_destination SET closed=true,generation=2")
			tx, err := l.DB.BeginTx(l.ctx, nil)
			must(err)
			defer tx.Rollback()
			body, err := json.Marshal(o)
			must(err)
			var seq int64
			must(tx.QueryRowContext(l.ctx, "INSERT INTO pull_deliveries(delivery,digest,observation,ready_at) VALUES('closed','fixture',$1,NULL) RETURNING seq", body).Scan(&seq))
			_, err = pull.Enqueue(l.ctx, tx, rev, seq, o, pull.Snapshot{Number: 7, Head: head, Closed: true}, true)
			must(err)
			must(tx.Commit())
			must(l.temporal.SignalWorkflow(l.ctx, id, run.GetRunID(), "wake", true))
			must(run.Get(l.ctx, nil))
			want := "published"
			if mode != "finish" {
				var terminated *temporal.TerminatedError
				if err := child.Get(l.ctx, nil); !errors.As(err, &terminated) {
					t.Fatal(err)
				}
				want = "publishing"
				if strings.HasPrefix(mode, "reopen") {
					l.exec("UPDATE fixture_destination SET closed=false,generation=3")
				}
				unblock()
			}
			select {
			case err := <-done:
				must(err)
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			var status string
			var commits, pending int
			must(l.DB.QueryRowContext(l.ctx, "SELECT status,commits,(SELECT count(*) FROM ("+pull.Pending+") p) FROM pull_finishes CROSS JOIN fixture_destination").Scan(&status, &commits, &pending))
			t.Logf("finish=%s commits=%d pending=%d", status, commits, pending)
			wantCommits := 1
			if mode == "close-guard" || mode == "reopen-generation" {
				wantCommits = 0
			}
			if status != want || pending != 0 || commits != wantCommits {
				t.Fatal(status, commits, pending)
			}
		})
	}
}
