package main

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
)

// Version 8 lands while the panel is judging version 7. Contrast a lost
// transaction with a lost activity reply using the same panel graph.
func TestReviewSeatWorkflow(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		reject   bool
		attempts int32
		seat     string
	}{
		{"normal", false, 1, "approve"},
		{"lost-reply", false, 2, "approve"},
		{"lost-save", true, 2, "pending"},
		{"before-retry", true, 2, "pending"},
		{"after-retry", true, 2, "unavailable"},
	} {
		mode := tc.mode
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			input := ir.Value{Tag: "PanelSubject", Data: map[string]any{"subject": "review", "version": 7, "maker": "builder", "policy": "majority"}}
			entered, release := make(chan struct{}), make(chan struct{})
			var attempts, turns atomic.Int32
			change := review.Change{ID: "push", Version: 8}
			retire := func(ctx context.Context) error {
				ok, err := review.Submit(ctx, l.DB, l.queue, change)
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("version already submitted")
				}
				return nil
			}
			invoke := func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				target := c.Activity == "PanelVote" && c.ID == "agy"
				retry := target && attempts.Add(1) == 2
				if retry && mode == "before-retry" {
					if err := retire(ctx); err != nil {
						return ir.Result{}, err
					}
				}
				out, err := review.Execute(ctx, l.DB, id, c, func(context.Context, review.Record) (review.Reply, error) {
					if target && turns.Add(1) == 1 {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return review.Reply{}, ctx.Err()
						}
					}
					return review.Reply{Verdict: "approve"}, nil
				}, nil)
				if retry && mode == "after-retry" && err == nil {
					err = retire(ctx)
				}
				if target && mode == "lost-reply" && attempts.Load() == 1 && err == nil {
					return ir.Result{}, errors.New("fixture reply lost")
				}
				return out, err
			}
			run := startReservedTurn(t, l, "panel", input, invoke, release)
			select {
			case <-entered:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			if tc.reject {
				l.exec("ALTER TABLE reviews ADD CONSTRAINT reject_answer CHECK (state #>> '{votes,agy,verdict}' <> 'approve')")
			}
			if mode != "before-retry" && mode != "after-retry" {
				if err := retire(l.ctx); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			var result ir.Value
			outcome := run.Get(l.ctx, &result)
			ok, err := review.Submit(l.ctx, l.DB, l.queue, change)
			if err != nil || ok {
				t.Fatal(err, ok)
			}
			var status, stage, vote string
			var dirty, pending bool
			err = l.DB.QueryRowContext(l.ctx, `SELECT status,state->>'stage',state #>> '{votes,agy,verdict}',dirty,
 EXISTS(SELECT FROM (`+pendingRecords+`) q WHERE q.run_id=$1)
 FROM runs JOIN reviews ON run_id=id WHERE id=$1`, l.queue).Scan(&status, &stage, &vote, &dirty, &pending)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("attempts=%d turns=%d status=%s stage=%s seat=%s dirty=%t pending=%t result=%v error=%v", attempts.Load(), turns.Load(), status, stage, vote, dirty, pending, result.Data, outcome)
			captureSeatRun(t, l, vote, "")
			if turns.Load() != 1 || stage != "Outdated" || attempts.Load() != tc.attempts || vote != tc.seat {
				t.Fatal(mode)
			}
			if tc.seat == "pending" {
				if outcome == nil || !strings.Contains(outcome.Error(), "stale panel reservation") || status != "failed" || vote != "pending" || !dirty || pending {
					t.Fatal(outcome)
				}
				// Bypass automatic dispatch deliberately. Can a fresh pass
				// observe retirement without consuming the pending seat?
				l.exec("ALTER TABLE reviews DROP CONSTRAINT reject_answer")
				next := runtime.RunV2{ID: l.queue, Input: input}
				if err := l.DB.QueryRowContext(l.ctx, "SELECT definition FROM revisions JOIN runs ON revision=revisions.id WHERE runs.id=$1", l.queue).Scan(&next.Definition); err != nil {
					t.Fatal(err)
				}
				replacement := l.wake(next)
				if err := replacement.Get(l.ctx, &result); err != nil || replacement.GetRunID() == run.GetRunID() {
					t.Fatal(err)
				}
				err = l.DB.QueryRowContext(l.ctx, `SELECT status,state #>> '{votes,agy,verdict}',dirty FROM runs JOIN reviews ON run_id=id WHERE id=$1`, l.queue).Scan(&status, &vote, &dirty)
				t.Logf("restart status=%s vote=%s dirty=%t result=%v", status, vote, dirty, result.Data)
				captureSeatRun(t, l, vote, replacement.GetRunID())
				if err != nil || status != "completed" || vote != "pending" || dirty || result.Data["stage"] != "Outdated" || turns.Load() != 1 || attempts.Load() != 2 {
					t.Fatal(err, result)
				}
			} else if outcome != nil || status != "completed" || dirty || pending || result.Data["stage"] != "Outdated" {
				t.Fatal(outcome, result)
			}
		})
	}
}
