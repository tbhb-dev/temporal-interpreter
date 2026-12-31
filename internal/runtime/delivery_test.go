package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func TestDeliveryBudget(t *testing.T) {
	for _, tc := range []struct {
		name                string
		builds, votes, push int32
	}{
		{"approved", 1, 2, 1}, {"changes", 2, 4, 2}, {"failed tests", 2, 0, 0}, {"split twice", 2, 4, 0}, {"lost reviewer", 1, 2, 0}, {"lost push", 1, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			var builds, votes, pushed atomic.Int32
			env.RegisterActivityWithOptions(func(ctx context.Context, n int) (candidate, error) {
				builds.Add(1)
				return candidate{Commit: fmt.Sprint(n), Digest: "abc", Passed: tc.name != "failed tests"}, nil
			}, activity.RegisterOptions{Name: "BuildCandidate"})
			env.RegisterActivityWithOptions(func(ctx context.Context, n int, seat string) (review.Reply, error) {
				votes.Add(1)
				if seat == "agy" {
					if tc.name == "lost reviewer" {
						return review.Reply{}, fmt.Errorf("lost")
					}
					if tc.name == "split twice" || tc.name == "changes" && n == 1 {
						return review.Reply{Verdict: "changes"}, nil
					}
				}
				return review.Reply{Verdict: "approve"}, nil
			}, activity.RegisterOptions{Name: "ReviewCandidate"})
			env.RegisterActivityWithOptions(func(ctx context.Context, n int) error {
				if !pushed.CompareAndSwap(0, int32(n)) {
					t.Error("duplicate push")
				}
				if tc.name == "lost push" {
					return fmt.Errorf("lost acknowledgement")
				}
				return nil
			}, activity.RegisterOptions{Name: "PushCandidate"})
			var stopped atomic.Bool
			env.RegisterActivityWithOptions(func(ctx context.Context, id, reason string) error {
				stopped.Store(reason != "")
				return nil
			}, activity.RegisterOptions{Name: "EndDelivery"})
			env.ExecuteWorkflow(DeliverRepair, "r")
			if err := env.GetWorkflowError(); err != nil {
				t.Fatal(err)
			}
			if builds.Load() != tc.builds || votes.Load() != tc.votes || pushed.Load() != tc.push || stopped.Load() != (tc.push == 0 || tc.name == "lost push") {
				t.Fatalf("builds %d votes %d pushed round %d stopped %v", builds.Load(), votes.Load(), pushed.Load(), stopped.Load())
			}
		})
	}
}

func TestDeliveryClaims(t *testing.T) {
	if os.Getenv("PULL_INTEGRATION") != "1" {
		t.Skip("requires Compose PostgreSQL")
	}
	db, err := sql.Open("pgx", "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TEMP TABLE pull_owners AS SELECT 'r'::text run_id,1 generation,false closed,7 number,'old'::text head;
 CREATE TEMP TABLE pull_repairs AS SELECT 'r'::text run_id,'fix'::text id,1 generation,'prepared'::text status,'old'::text head,NULL::jsonb proposal;
 CREATE TEMP TABLE pull_inbox AS SELECT 'fix'::text repair_id,'{"data":{"job":{"job":"slugify"}}}'::jsonb reason;
 CREATE TEMP TABLE pull_finishes(repair_id text PRIMARY KEY,status text DEFAULT 'queued',details jsonb DEFAULT '{}',commit_sha text)`)
	if err != nil {
		t.Fatal(err)
	}
	d := Delivery{store: &Store{DB: db}, repair: "fix", head: "old", number: 7}
	ctx := t.Context()
	if err = d.claim(ctx); err != nil || d.run != "r" {
		t.Fatal("claim", err)
	}
	if err = d.claim(ctx); err == nil {
		t.Fatal("duplicate grant")
	}
	if _, err = d.change(ctx, "queued", "building1", "1", nil); err != nil {
		t.Fatal(err)
	}
	a := candidate{Commit: "new", Digest: "abc", Passed: true, Votes: map[string]review.Reply{}}
	if _, err = d.change(ctx, "building1", "candidate1", "1", a); err != nil {
		t.Fatal(err)
	}
	for _, seat := range []string{"agy", "claude"} {
		if _, err = d.change(ctx, "candidate1", "publishing", "1", nil); err == nil {
			t.Fatal("incomplete review published")
		}
		vote := func(v string) (map[string]candidate, error) {
			return d.change(ctx, "candidate1", "candidate1", "1.votes."+seat, review.Reply{Verdict: v})
		}
		if _, err = vote("started"); err != nil {
			t.Fatal(err)
		}
		if _, err = vote("started"); err == nil {
			t.Fatal("duplicate seat")
		}
		rounds, err := vote("approve")
		if err != nil || rounds["1"].ready() != (seat == "claude") {
			t.Fatal(rounds, err)
		}
		if _, err = vote("changes"); err == nil {
			t.Fatal("overwrote vote")
		}
	}
	if _, err = db.Exec("UPDATE pull_owners SET generation=2"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.change(ctx, "candidate1", "publishing", "1", nil); err == nil {
		t.Fatal("published stale revision")
	}
	if _, err = db.Exec("UPDATE pull_owners SET generation=1"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.change(ctx, "candidate1", "publishing", "1", nil); err != nil {
		t.Fatal(err)
	}
	var sha string
	if err = db.QueryRow("SELECT commit_sha FROM pull_finishes").Scan(&sha); err != nil || sha != "new" {
		t.Fatal("publication intent", err)
	}
}
