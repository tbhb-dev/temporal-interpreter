package main

import (
	"context"
	"database/sql"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/faultlab"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// CommitPull checks the pending inbox row while locking the owner. Hold
// that lock across an invalidation to distinguish a check at SELECT from
// a condition enforced when the transaction actually records a repair.
func TestReservationBoundary(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		retire, race, guard, after bool
		want                       string
	}{
		{"dispatch-only", false, false, false, false, "startFix"},
		{"retired", true, false, false, false, "superseded"},
		{"overlap", true, true, false, false, "startFix"},
		{"abort-overwrite", true, true, true, false, "superseded"},
		{"already-committed", true, false, true, true, "startFix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paused, resume := make(chan struct{}), make(chan struct{})
			edge := "before"
			if tc.after {
				edge = "after"
			}
			var retries atomic.Int32
			var calls atomic.Int32
			hook := &activityHooks{hit: func(ctx context.Context, point faultlab.Point, attempt int) error {
				if point.Step == "CommitPull" && point.Edge == "before" && attempt > 1 {
					retries.Add(1)
				}
				if point.Step == "CommitPull" && point.Edge == edge && calls.Add(1) == 2 {
					close(paused)
					select {
					case <-resume:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			}}
			p := newSimPull(t, hook)
			defer p.close()
			defer func() {
				select {
				case <-resume:
				default:
					close(resume)
				}
			}()
			p.captureInvalidations(t)
			if tc.guard {
				_, err := p.s.DB.ExecContext(p.ctx, `CREATE FUNCTION reject_retired() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 IF OLD.disposition='superseded' AND NEW.disposition='startFix' THEN
 RAISE EXCEPTION 'fixture reason retired' USING ERRCODE='40001';
 END IF;
 RETURN NEW;
 END $$;
 CREATE TRIGGER check_reason BEFORE UPDATE ON pull_inbox FOR EACH ROW EXECUTE FUNCTION reject_retired()`)
				if err != nil {
					t.Fatal(err)
				}
			}
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: campaignHead})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			p.drive(simhub.Step{Op: "job", Number: 7, ID: 31, Run: 80, Attempt: 1, Name: "slugify", State: "failure"})
			select {
			case <-paused:
			case <-time.After(6 * time.Second):
				t.Fatal("missing commit boundary")
			}
			p.drive(simhub.Step{Op: "job", Number: 7, ID: 32, Run: 80, Attempt: 2, Name: "slugify", State: "success"})
			if veto, err := p.invalidated(p.ctx, pull.Observation{Key: "job/31"}); err != nil || !veto {
				t.Fatal("missing newer evidence", err)
			}
			var retired int64
			if tc.retire {
				tx, err := p.s.DB.BeginTx(p.ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				var pid int
				if err := tx.QueryRowContext(p.ctx, "SELECT pg_backend_pid() FROM pull_owners FOR UPDATE").Scan(&pid); err != nil {
					t.Fatal(err)
				}
				if tc.race {
					close(resume)
					// The worker has begun its SELECT and is waiting for this transaction.
					waitForBlockedWriter(t, p.ctx, tx, pid)
				}
				res, err := tx.ExecContext(p.ctx, "UPDATE pull_inbox SET disposition='superseded' WHERE observation_id='job/31' AND disposition IS NULL")
				if err != nil {
					t.Fatal(err)
				}
				retired, err = res.RowsAffected()
				if err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.race {
				close(resume)
			}
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='job/32' AND disposition='reconcile')")
			var action string
			var repairs, events int
			if err := p.s.DB.QueryRowContext(p.ctx, "SELECT disposition,(SELECT count(*) FROM pull_repairs),(SELECT count(*) FROM events) FROM pull_inbox WHERE observation_id='job/31'").Scan(&action, &repairs, &events); err != nil {
				t.Fatal(err)
			}
			t.Logf("retired=%d action=%s repairs=%d events=%d retries=%d", retired, action, repairs, events, retries.Load())
			if events != 4+3*repairs || (retries.Load() == 1) != (tc.race && tc.guard) || retries.Load() > 1 {
				t.Fatal("unexpected rollback or retry")
			}
			if (retired == 1) != (tc.retire && !tc.after) || action != tc.want || repairs > 1 || (repairs == 1) != (tc.want == "startFix") {
				t.Fatal("unexpected reservation")
			}
			if repairs == 1 {
				p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE status='prepared')")
			}
		})
	}
}

func waitForBlockedWriter(t *testing.T, parent context.Context, tx *sql.Tx, pid int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	for {
		var waiting bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity a WHERE $1=ANY(pg_blocking_pids(a.pid)))`, pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}
