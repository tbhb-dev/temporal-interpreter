package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/api/serviceerror"
)

// One aggregate lock is enough for this experiment. Production would need
// to compare all independently editable records at the reservation boundary.
type subject struct {
	Head       string
	Item, Plan int
}
type reviewRequest struct {
	ID, Revision int
	Subject      subject
	Causes       []string
	Claimed      bool
	Findings     []string
	Verdict      string
}
type pullRecord struct {
	Subject  subject
	Ready    bool
	Requests []reviewRequest
	Open     []string
	Fixes    []int
}

func (p *pullRecord) current() *reviewRequest { return &p.Requests[len(p.Requests)-1] }

func (p *pullRecord) requireReview(cause string) int {
	for _, r := range p.Requests {
		if slices.Contains(r.Causes, cause) {
			return r.ID
		}
	}
	if prev := p.current(); prev.Claimed {
		p.Requests = append(p.Requests, reviewRequest{ID: prev.ID + 1})
	}
	r := p.current()
	r.Subject = p.Subject
	r.Revision++
	r.Causes = append(r.Causes, cause)
	return r.ID
}

func TestRequestIdentity(t *testing.T) {
	p := pullRecord{Subject: subject{"A", 7, 1}, Requests: []reviewRequest{{ID: 7, Claimed: true, Causes: []string{"first"}}}}
	if p.requireReview("answers") != 8 || p.requireReview("blocker") != 8 {
		t.Fatal(p)
	}
	p.current().Claimed = true
	if p.requireReview("answers") != 8 || p.requireReview("another blocker") != 9 || p.requireReview("first") != 7 {
		t.Fatal(p)
	}
}

func mutatePull(ctx context.Context, db *sql.DB, change func(*pullRecord)) error {
	return mutatePullTx(ctx, db, func(p *pullRecord, _ *sql.Tx) error {
		change(p)
		return nil
	})
}

func mutatePullTx(ctx context.Context, db *sql.DB, change func(*pullRecord, *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw []byte
	if err = tx.QueryRowContext(ctx, "SELECT state FROM subject_fixture FOR UPDATE").Scan(&raw); err != nil {
		return err
	}
	var p pullRecord
	if err = json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if err = change(&p, tx); err != nil {
		return err
	}
	if raw, err = json.Marshal(p); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE subject_fixture SET state=$1", raw); err != nil {
		return err
	}
	return tx.Commit()
}

func TestReviewRequestBoundary(t *testing.T) {
	for _, verdict := range []string{"approved", "changes"} {
		t.Run(verdict, func(t *testing.T) { reviewRequestRun(newLab(t), verdict, "") })
	}
}

var pullTypes = ir.Types{"Key": {Record: ir.Fields{"id": "string"}}, "State": {Record: ir.Fields{"action": "Action", "phase": "string", "request": "int", "revision": "int", "due": "int"}}, "Action": {Enum: []string{"wait", "claim", "reserve", "approved", "fix"}}}

func pullResult(r *reviewRequest, action string) ir.Result {
	return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": action, "action": action, "request": r.ID, "revision": r.Revision, "due": time.Now().Add(time.Minute).Unix()}}}
}

func registerVerdict(l *lab, verdict string) string {
	// The request number is pinned by the review execution's key. A stale
	// workflow cannot apply its reviewer's reply to a successor request.
	const number = 8
	reviewID := "review/" + l.queue + "/8"
	l.register("CheckVerdict", pullTypes, "Key", ir.RecordEffect, func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (out ir.Result, err error) {
		err = mutatePull(ctx, l.DB, func(p *pullRecord) {
			r := p.current()
			out = pullResult(r, "wait")
			if id != reviewID || r.ID != number || !r.Claimed || r.Subject != p.Subject {
				return
			}
			if verdict == "approved" && len(p.Open) > 0 {
				return
			}
			r.Verdict = verdict
			out = pullResult(r, "approved")
			if verdict == "changes" {
				out = pullResult(r, "reserve")
			}
		})
		return
	})

	return reviewID
}

func reviewRequestRun(l *lab, verdict, crash string) {
	t := l.t
	l.exec("CREATE TABLE subject_fixture (state jsonb NOT NULL)")
	old := subject{"A", 7, 1}
	raw, err := json.Marshal(pullRecord{Subject: old, Ready: true, Open: []string{"F1"}, Requests: []reviewRequest{
		{ID: 7, Subject: old, Revision: 1, Claimed: true, Verdict: "changes", Causes: []string{"original"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	l.exec("INSERT INTO subject_fixture VALUES ($1)", raw)
	change := func(f func(*pullRecord)) {
		if err := mutatePull(l.ctx, l.DB, f); err != nil {
			t.Fatal(err)
		}
	}
	reviewID := registerVerdict(l, verdict)
	target := l.queue
	if crash != "" {
		// Keep the reviewer off the crashing worker so BeginV2 cannot
		// acknowledge the start before the replacement host inspects it.
		target += "-review"
	}
	submitter := server{Store: l.Store, temporal: crashClient{l.temporal, target, crash}}
	reviewer, revision, input := l.prepareGraph("reviewer", reviewID)
	l.register("ReadPull", pullTypes, "Key", ir.RecordEffect, func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (out ir.Result, err error) {
		err = mutatePull(ctx, l.DB, func(p *pullRecord) {
			r := p.current()
			action := "wait"
			if p.Ready && r.Subject == p.Subject {
				switch {
				case r.Verdict == "changes":
					action = "reserve"
				case r.Verdict == "approved" && len(p.Open) == 0:
					action = "approved"
				case !r.Claimed:
					action = "claim"
				}
			}
			out = pullResult(r, action)
		})
		return
	})
	// Inject each conflict after the graph has chosen its edge, before the
	// corresponding operation acquires the lock.
	var edited, closed, retried, lostFix atomic.Bool
	var conflicts atomic.Int32
	var firstRun atomic.Pointer[string]
	apply := func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (out ir.Result, err error) {
		if c.Activity == "ReserveFix" && edited.CompareAndSwap(false, true) {
			err = mutatePull(ctx, l.DB, func(p *pullRecord) { p.Subject.Item++; p.Ready = false; p.requireReview("item-v8") })
		}
		if c.Activity == "ClaimReview" && closed.CompareAndSwap(false, true) {
			err = mutatePull(ctx, l.DB, func(p *pullRecord) { p.requireReview("closed-blocker") })
		}
		if err != nil {
			return out, err
		}
		// Decode the typed snapshot after Temporal's JSON round trip.
		var seen struct{ Request, Revision int }
		data, err := json.Marshal(c.Input.Data)
		if err != nil {
			return out, err
		}
		if err = json.Unmarshal(data, &seen); err != nil {
			return out, err
		}
		err = mutatePullTx(ctx, l.DB, func(p *pullRecord, tx *sql.Tx) error {
			r := p.current()
			if !p.Ready || r.Subject != p.Subject || r.ID != seen.Request || r.Revision != seen.Revision {
				conflicts.Add(1)
				out.Superseded = true
				return nil
			}
			if c.Activity == "ClaimReview" {
				out = pullResult(r, "wait")
				if r.Claimed {
					return nil
				}
				r.Claimed = true
				r.Findings = slices.Clone(p.Open)
				// Only the first claim creates a start. A retry cannot re-arm
				// an acknowledged or canceled start.
				_, err := tx.ExecContext(ctx, "INSERT INTO runs(id,revision,input,start_pending) VALUES($1,$2,$3,true)", reviewID, revision, input)
				if err == nil && crash == "uncommitted" {
					os.Exit(71)
				}
				return err
			}
			if r.Verdict != "changes" {
				out.Superseded = true
				return nil
			}
			if !slices.Contains(p.Fixes, r.ID) {
				p.Fixes = append(p.Fixes, r.ID)
			}
			out = pullResult(r, "fix")
			return nil
		})
		if err != nil || out.Superseded {
			return
		}
		if c.Activity == "ClaimReview" {
			if err = submitter.dispatchStart(ctx, reviewID); err != nil {
				return
			}
			// Observe the accepted execution independently of the reply
			// lost between this activity and the Pull workflow.
			info, describeErr := l.temporal.DescribeWorkflowExecution(ctx, reviewID, "")
			if describeErr != nil {
				return out, describeErr
			}
			observed := info.WorkflowExecutionInfo.Execution.RunId
			if firstRun.CompareAndSwap(nil, &observed) {
				err = errors.New("lost claim activity reply")
			} else if observed != *firstRun.Load() {
				err = fmt.Errorf("second reviewer run %s", observed)
			} else {
				retried.Store(true)
			}
		} else if lostFix.CompareAndSwap(false, true) {
			err = errors.New("lost fix reservation reply")
		}
		return
	}
	l.register("ClaimReview", pullTypes, "State", ir.ExternalEffect, apply)
	l.register("ReserveFix", pullTypes, "State", ir.RecordEffect, apply)
	parent := l.graph("pull-review", l.queue)
	l.start()
	run := l.wake(parent)
	step := waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", 0)
	change(func(p *pullRecord) {
		if len(p.Fixes) != 0 || p.Ready || p.current().Claimed {
			t.Error("stale fix or early claim", p)
		}
		p.Ready = true
	})
	l.wake(parent)
	l.wake(parent)
	waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
	if verdict == "approved" {
		waitForPhase(t, l.ctx, l.server, reviewID, "sleeping", 0)
		change(func(p *pullRecord) {
			if p.current().Verdict != "" {
				t.Error("open finding ignored")
			}
			p.Open = nil // explicit reviewer disposition
		})
		l.wake(reviewer)
	}
	child := l.temporal.GetWorkflow(l.ctx, reviewID, "")
	want, decision := "approved", "approved"
	var fixes []int
	if verdict == "changes" {
		want, decision, fixes = "fix", "reserve", []int{8}
	}
	l.finish(child, decision)
	// A buffered duplicate wake may already have finished the parent.
	var closedRun *serviceerror.NotFound
	if err := l.temporal.SignalWorkflow(l.ctx, parent.ID, run.GetRunID(), "wake", true); err != nil && !errors.As(err, &closedRun) {
		t.Fatal(err)
	}
	l.finish(run, want)
	change(func(p *pullRecord) {
		r := p.current()
		if len(p.Requests) != 2 || p.Requests[0].Verdict != "changes" || r.ID != 8 || r.Subject.Item != 8 || r.Subject.Head != "A" ||
			!slices.Equal(r.Causes, []string{"item-v8", "closed-blocker"}) || !slices.Equal(r.Findings, []string{"F1"}) ||
			!slices.Equal(p.Fixes, fixes) || conflicts.Load() != 2 || !retried.Load() || lostFix.Load() != (verdict == "changes") {
			t.Fatal(p, conflicts.Load())
		}
		t.Logf("conflicts=%d request=%d causes=%v findings=%v fixes=%v", conflicts.Load(), r.ID, r.Causes, r.Findings, p.Fixes)
	})
}

// Kill the worker at the review RPC, then remove the Pull execution so
// neither a retry of ClaimReview nor another graph pass can rescue the claim.
func TestReviewDispatchRecovery(t *testing.T) {
	if key := crashSchema(t); key != "" {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		l := &lab{server: connectDurability(t, ctx, key), t: t, ctx: ctx, queue: key}
		reviewRequestRun(l, "changes", os.Getenv("DURABILITY_START_FAULT"))
		t.Fatal("expected worker loss")
	}
	for _, stage := range []string{"uncommitted", "before", "after"} {
		t.Run(stage, func(t *testing.T) {
			l := newLab(t)
			crashProcess(t, l.ctx, l.queue, stage, "TestReviewDispatchRecovery")
			if err := l.temporal.TerminateWorkflow(l.ctx, l.queue, "", "fixture Pull owner lost"); err != nil {
				t.Fatal(err)
			}
			id := registerVerdict(l, "changes")
			committed := stage != "uncommitted"
			check := func(verdict string) {
				t.Helper()
				var raw []byte
				if err := l.DB.QueryRowContext(l.ctx, "SELECT state FROM subject_fixture").Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var p pullRecord
				if err := json.Unmarshal(raw, &p); err != nil {
					t.Fatal(err)
				}
				if len(p.Requests) != 2 {
					t.Fatal("unexpected requests", p.Requests)
				}
				r := p.current()
				if r.ID != 8 || r.Claimed != committed || r.Verdict != verdict || len(p.Fixes) != 0 ||
					!slices.Equal(r.Causes, []string{"item-v8", "closed-blocker"}) {
					t.Fatal("unexpected claim", p)
				}
				if r.Claimed && !slices.Equal(r.Findings, []string{"F1"}) {
					t.Fatal("lost finding", r)
				}
			}
			check("")
			if !committed {
				var exists bool
				if err := l.DB.QueryRowContext(l.ctx, "SELECT EXISTS(SELECT FROM runs WHERE id=$1)", id).Scan(&exists); err != nil || exists {
					t.Fatal("orphaned review", exists, err)
				}
				return
			}
			l.queue += "-review"
			restarted := &server{Store: l.Store, temporal: crashClient{l.temporal, l.queue, ""}}
			run := recoverStart(t, l.ctx, restarted, id, stage)
			l.start()
			l.finish(l.temporal.GetWorkflow(l.ctx, id, run), "reserve")
			check("changes")
			checkStartCompleted(t, l.ctx, restarted, id, run)
			t.Logf("crash=%s claim=8 sweepers=2 run=%s", stage, run)
		})
	}
}
