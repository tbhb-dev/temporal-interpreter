package runtime

import (
	"context"
	"database/sql"
	"errors"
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

func deliveryFixture(t *testing.T) *sql.DB {
	t.Helper()
	if os.Getenv("PULL_INTEGRATION") != "1" {
		t.Skip("requires Compose PostgreSQL")
	}
	db, err := sql.Open("pgx", "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TEMP TABLE pull_owners AS SELECT 'r'::text run_id,1 generation,false closed,7 number,'old'::text head;
 CREATE TEMP TABLE pull_repairs AS SELECT 'r'::text run_id,'fix'::text id,1 generation,'prepared'::text status,'old'::text head,NULL::jsonb proposal;
 CREATE TEMP TABLE pull_inbox AS SELECT 'fix'::text repair_id,'{"data":{"job":{"job":"slugify"}}}'::jsonb reason;
 CREATE TEMP TABLE pull_finishes(repair_id text PRIMARY KEY,status text DEFAULT 'queued',details jsonb DEFAULT '{}',commit_sha text)`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestDeliveryClaims(t *testing.T) {
	var err error
	db := deliveryFixture(t)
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

// Model a successful rerun by withdrawing just the old job from a
// test-only view. A review objection stays attached in every schedule.
func TestDeliveryReason(t *testing.T) {
	for _, mode := range []string{"historical", "before-claim", "before-build", "before-review", "before-publish", "moved"} {
		t.Run(mode, func(t *testing.T) {
			db := deliveryFixture(t)
			ctx := t.Context()
			exec := func(q string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			exec(`ALTER TABLE pull_inbox RENAME TO reasons;
 ALTER TABLE reasons ADD COLUMN active boolean NOT NULL DEFAULT true;
 INSERT INTO reasons(repair_id,reason) VALUES('fix','{"tag":"ChangesRequested","data":{"review":{"review":"41"}}}');
 CREATE TEMP VIEW pull_inbox AS SELECT * FROM reasons WHERE active`)
			withdraw := func(at string) {
				if mode == at || mode == "historical" && at == "before-claim" {
					exec("UPDATE reasons SET active=false WHERE reason->'data' ? 'job'")
				}
			}
			if mode == "historical" {
				exec("CREATE OR REPLACE TEMP VIEW pull_inbox AS SELECT * FROM reasons")
			}
			d := Delivery{store: &Store{DB: db}, repair: "fix", head: "old", number: 7}
			withdraw("before-claim")
			err := d.claim(ctx)
			if mode == "before-claim" {
				var untouched bool
				if err != sql.ErrNoRows || db.QueryRowContext(ctx, "SELECT proposal IS NULL AND NOT EXISTS(SELECT FROM pull_finishes) FROM pull_repairs").Scan(&untouched) != nil || !untouched {
					t.Fatal(err, untouched)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			change := func(from, to, key string, value any) {
				t.Helper()
				if _, err := d.change(ctx, from, to, key, value); err != nil {
					t.Fatal(err)
				}
			}
			withdraw("before-build")
			change("queued", "building1", "1", nil)
			change("building1", "candidate1", "1", candidate{Commit: "new", Passed: true, Votes: map[string]review.Reply{}})
			withdraw("before-review")
			for _, seat := range []string{"claude", "agy"} {
				for _, verdict := range []string{"started", "approve"} {
					change("candidate1", "candidate1", "1.votes."+seat, review.Reply{Verdict: verdict})
				}
			}
			withdraw("before-publish")
			if mode == "moved" {
				exec("UPDATE pull_owners SET generation=2,head='other'")
			}
			_, err = d.change(ctx, "candidate1", "publishing", "1", nil)
			var status, commit string
			var active int
			if readErr := db.QueryRowContext(ctx, `SELECT status,coalesce(commit_sha,''),(SELECT count(*) FROM reasons WHERE active AND reason->'data' ? 'job') FROM pull_finishes`).Scan(&status, &commit, &active); readErr != nil {
				t.Fatal(readErr)
			}
			t.Logf("active jobs=%d state=%s commit=%q", active, status, commit)
			if mode == "moved" {
				if !errors.Is(err, sql.ErrNoRows) || status != "candidate1" || commit != "" || active != 1 {
					t.Fatal(err, status, commit, active)
				}
			} else if err != nil || status != "publishing" || commit != "new" || active != 0 {
				t.Fatal(err, status, commit, active)
			}
		})
	}
}
