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
	Subject   subject
	Ready     bool
	Requests  []reviewRequest
	Open      []string
	Fixes     []int
	Approvals []int
	Launches  []int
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

var pullTypes = ir.Types{"Key": {Record: ir.Fields{"id": "string"}}, "State": {Record: ir.Fields{"action": "Action", "phase": "string", "request": "int", "revision": "int", "due": "int"}}, "Action": {Enum: []string{"wait", "claim", "reserve", "approved", "fix", "outdated"}}}

func pullResult(r *reviewRequest, action string) ir.Result {
	return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": action, "action": action, "request": r.ID, "revision": r.Revision, "due": time.Now().Add(time.Minute).Unix()}}}
}

func reviewKey(pull string, number int) string {
	return fmt.Sprintf("review/%s/%d", pull, number)
}

func (p *pullRecord) checkVerdict(r *reviewRequest, verdict string) ir.Result {
	// Pull can reread after a conflict. This workflow is pinned to one
	// request forever, so it must finish when that request is obsolete.
	if r.ID != p.current().ID || r.Subject != p.Subject {
		return pullResult(r, "outdated")
	}
	if !r.Claimed || !p.Ready || (verdict == "approved" && len(p.Open) > 0) {
		return pullResult(r, "wait")
	}
	// A scripted launch and its reply share a transaction in this fixture.
	if r.Verdict == "" {
		p.Launches = append(p.Launches, r.ID)
		r.Verdict = verdict
	}
	if r.Verdict == "changes" {
		return pullResult(r, "reserve")
	}
	return pullResult(r, "approved")
}

func TestReviewAdmission(t *testing.T) {
	for _, change := range []string{"same-subject", "different-plan"} {
		t.Run(change, func(t *testing.T) {
			s := subject{"A", 8, 1}
			p := pullRecord{Subject: s, Ready: true, Requests: []reviewRequest{{ID: 8, Subject: s, Claimed: true}}}
			if change == "same-subject" {
				p.requireReview("answers")
				p.current().Claimed = true
			} else {
				p.Subject.Plan++
			}
			got := p.checkVerdict(&p.Requests[0], "changes")
			if got.Value.Data["action"] != "outdated" || got.Value.Data["request"] != 8 || len(p.Launches) != 0 || p.Requests[0].Verdict != "" {
				t.Fatalf("old review returned %v, launches=%v", got, p.Launches)
			}
		})
	}
}

func registerVerdict(l *lab, pull, verdict string) {
	l.register("CheckVerdict", pullTypes, "Key", ir.RecordEffect, func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (out ir.Result, err error) {
		if c.Input.Data["id"] != id {
			return out, fmt.Errorf("review input does not match %s", id)
		}
		err = mutatePullTx(ctx, l.DB, func(p *pullRecord, _ *sql.Tx) error {
			for i := range p.Requests {
				r := &p.Requests[i]
				if reviewKey(pull, r.ID) == id {
					out = p.checkVerdict(r, verdict)
					return nil
				}
			}
			return fmt.Errorf("unknown review %s", id)
		})
		return
	})
}

func (p *pullRecord) action() string {
	r := p.current()
	switch {
	case !p.Ready || r.Subject != p.Subject:
		return "wait"
	case !r.Claimed:
		return "claim"
	case r.Verdict == "changes":
		return "reserve"
	case r.Verdict == "approved" && len(p.Open) == 0:
		return "approved"
	default:
		return "wait"
	}
}

// The single-pull fixture can derive the obligation directly from its record.
func (p *pullRecord) pendingVerdict() bool {
	r := p.current()
	switch p.action() {
	case "approved":
		return !slices.Contains(p.Approvals, r.ID)
	case "reserve":
		return !slices.Contains(p.Fixes, r.ID)
	}
	return false
}

// The caller has locked the aggregate and checked the request and revision.
// A scan or read may predate a change to the verdict or open findings.
func (p *pullRecord) consumeVerdict(activity string) ir.Result {
	r := p.current()
	switch {
	case activity == "ReserveFix" && p.action() == "reserve":
		if !slices.Contains(p.Fixes, r.ID) {
			p.Fixes = append(p.Fixes, r.ID)
		}
		return pullResult(r, "fix")
	case activity == "RecordApproval" && p.action() == "approved":
		if !slices.Contains(p.Approvals, r.ID) {
			p.Approvals = append(p.Approvals, r.ID)
		}
		return pullResult(r, "approved")
	default:
		return ir.Result{Superseded: true}
	}
}

type pullProbe struct {
	conflicts             atomic.Int32
	retried, lostDecision atomic.Bool
}

func registerPull(l *lab, revision, crash string) *pullProbe {
	target := l.queue
	if crash != "" {
		// Keep the reviewer off the crashing worker so BeginV2 cannot
		// acknowledge the start before the replacement host inspects it.
		target += "-review"
	}
	submitter := server{Store: l.Store, temporal: crashClient{l.temporal, target, crash}}
	l.register("ReadPull", pullTypes, "Key", ir.RecordEffect, func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (out ir.Result, err error) {
		err = mutatePull(ctx, l.DB, func(p *pullRecord) {
			out = pullResult(p.current(), p.action())
		})
		return
	})
	// Inject each conflict after the graph has chosen its edge, before the
	// corresponding operation acquires the lock.
	var edited, closed atomic.Bool
	var probe pullProbe
	var firstRun atomic.Pointer[string]
	apply := func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (out ir.Result, err error) {
		// Decode the typed snapshot after Temporal's JSON round trip.
		var seen struct{ Request, Revision int }
		data, err := json.Marshal(c.Input.Data)
		if err != nil {
			return out, err
		}
		if err = json.Unmarshal(data, &seen); err != nil {
			return out, err
		}
		reviewID := reviewKey(id, seen.Request)
		if c.Activity == "ReserveFix" && seen.Request == 7 && edited.CompareAndSwap(false, true) {
			err = mutatePull(ctx, l.DB, func(p *pullRecord) { p.Subject.Item++; p.Ready = false; p.requireReview("item-v8") })
		}
		if c.Activity == "ClaimReview" && seen.Request == 8 && closed.CompareAndSwap(false, true) {
			err = mutatePull(ctx, l.DB, func(p *pullRecord) { p.requireReview("closed-blocker") })
		}
		if err != nil {
			return out, err
		}
		err = mutatePullTx(ctx, l.DB, func(p *pullRecord, tx *sql.Tx) error {
			r := p.current()
			if !p.Ready || r.Subject != p.Subject || r.ID != seen.Request || r.Revision != seen.Revision {
				probe.conflicts.Add(1)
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
				input, err := json.Marshal(ir.Value{Tag: "Key", Data: map[string]any{"id": reviewID}})
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, "INSERT INTO runs(id,revision,input,start_pending) VALUES($1,$2,$3,true)", reviewID, revision, input)
				if err == nil && crash == "uncommitted" {
					os.Exit(71)
				}
				return err
			}
			out = p.consumeVerdict(c.Activity)
			return nil
		})
		if err != nil || out.Superseded {
			return
		}
		if c.Activity == "ClaimReview" {
			if err = submitter.dispatchStart(ctx, reviewID); err != nil {
				return
			}
			if probe.retried.Load() {
				return // Inject reply loss for just the first claim on this worker.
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
				probe.retried.Store(true)
			}
		} else if probe.lostDecision.CompareAndSwap(false, true) {
			err = errors.New("lost verdict consumption reply")
		}
		return
	}
	l.register("ClaimReview", pullTypes, "State", ir.ExternalEffect, apply)
	l.register("RecordApproval", pullTypes, "State", ir.RecordEffect, apply)
	l.register("ReserveFix", pullTypes, "State", ir.RecordEffect, apply)
	return &probe
}

func changePull(l *lab, change func(*pullRecord)) {
	l.t.Helper()
	if err := mutatePull(l.ctx, l.DB, change); err != nil {
		l.t.Fatal(err)
	}
}

func preparePull(l *lab, verdict, crash string) (runtime.RunV2, runtime.RunV2, *pullProbe) {
	t := l.t
	old := subject{"A", 7, 1}
	raw, err := json.Marshal(pullRecord{Subject: old, Ready: true, Open: []string{"F1"}, Requests: []reviewRequest{
		{ID: 7, Subject: old, Revision: 1, Claimed: true, Verdict: "changes", Causes: []string{"original"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	registerVerdict(l, l.queue, verdict)
	reviewID := reviewKey(l.queue, 8)
	reviewer, revision, _ := l.prepareGraph("reviewer", reviewID)
	probe := registerPull(l, revision, crash)
	parent := l.graph("pull-review", l.queue)
	l.exec("CREATE TABLE subject_fixture (pull_id text PRIMARY KEY REFERENCES runs(id), state jsonb NOT NULL)")
	l.exec("INSERT INTO subject_fixture VALUES ($1,$2)", parent.ID, raw)
	return parent, reviewer, probe
}

func reviewRequestRun(l *lab, verdict, crash string) {
	t := l.t
	parent, reviewer, probe := preparePull(l, verdict, crash)
	reviewID := reviewer.ID
	l.start()
	run := l.wake(parent)
	step := waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", 0)
	changePull(l, func(p *pullRecord) {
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
		changePull(l, func(p *pullRecord) {
			if p.current().Verdict != "" {
				t.Error("open finding ignored")
			}
			p.Open = nil // explicit reviewer disposition
		})
		l.wake(reviewer)
	}
	child := l.temporal.GetWorkflow(l.ctx, reviewID, "")
	want, decision := "approved", "approved"
	var fixes, approvals []int
	if verdict == "changes" {
		want, decision, fixes = "fix", "reserve", []int{8}
	} else {
		approvals = []int{8}
	}
	l.finish(child, decision)
	// A buffered duplicate wake may already have finished the parent.
	var closedRun *serviceerror.NotFound
	if err := l.temporal.SignalWorkflow(l.ctx, parent.ID, run.GetRunID(), "wake", true); err != nil && !errors.As(err, &closedRun) {
		t.Fatal(err)
	}
	l.finish(run, want)
	changePull(l, func(p *pullRecord) {
		r := p.current()
		if len(p.Requests) != 2 || p.Requests[0].Verdict != "changes" || r.ID != 8 || r.Subject.Item != 8 || r.Subject.Head != "A" ||
			!slices.Equal(r.Causes, []string{"item-v8", "closed-blocker"}) || !slices.Equal(r.Findings, []string{"F1"}) ||
			!slices.Equal(p.Launches, []int{8}) || !slices.Equal(p.Fixes, fixes) || !slices.Equal(p.Approvals, approvals) ||
			probe.conflicts.Load() != 2 || !probe.retried.Load() || !probe.lostDecision.Load() {
			t.Fatal(p, probe.conflicts.Load())
		}
		t.Logf("conflicts=%d request=%d causes=%v findings=%v fixes=%v", probe.conflicts.Load(), r.ID, r.Causes, r.Findings, p.Fixes)
	})
}

func crashPull(l *lab, stage string) string {
	t := l.t
	t.Helper()
	crashProcess(t, l.ctx, l.queue, stage, "TestReviewDispatchRecovery")
	first, err := l.temporal.DescribeWorkflowExecution(l.ctx, l.queue, "")
	if err != nil {
		t.Fatal(err)
	}
	original := first.WorkflowExecutionInfo.Execution.RunId
	if err := l.temporal.TerminateWorkflow(l.ctx, l.queue, original, "fixture Pull owner lost"); err != nil {
		t.Fatal(err)
	}
	return original
}

// Submit through the pending scan now. The caller controls when the
// isolated review worker receives its first task.
func recoverReview(l *lab, id, stage string) func(string) {
	t := l.t
	t.Helper()
	review := &lab{t: t, ctx: l.ctx, server: l.server, queue: l.queue + "-review"}
	registerVerdict(review, l.queue, "changes")
	restarted := &server{Store: l.Store, temporal: crashClient{l.temporal, review.queue, ""}}
	run := recoverStart(t, l.ctx, restarted, id, stage)
	return func(want string) {
		t.Helper()
		review.start()
		l.finish(l.temporal.GetWorkflow(l.ctx, id, run), want)
		checkStartCompleted(t, l.ctx, restarted, id, run)
		t.Logf("crash=%s sweepers=2 run=%s result=%s", stage, run, want)
	}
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
			crashPull(l, stage)
			id := reviewKey(l.queue, 8)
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
			finish := recoverReview(l, id, stage)
			finish("reserve")
			check("changes")
		})
	}
}

// A durable start promises delivery. Only the receiving operation knows
// whether this request may still spend a reviewer turn when it arrives.
func TestSupersededReviewRecovery(t *testing.T) {
	for _, stage := range []string{"before", "after"} {
		t.Run(stage, func(t *testing.T) {
			l := newLab(t)
			original := crashPull(l, stage)
			changePull(l, func(p *pullRecord) {
				if p.current().ID != 8 || !p.current().Claimed {
					t.Fatal("expected frozen R8", p)
				}
				p.Subject.Item++
				p.Ready = false
				p.requireReview("item-v9")
			})

			id := reviewKey(l.queue, 8)
			finishOld := recoverReview(l, id, stage)
			if stage == "before" {
				finishOld("outdated")
			}

			// Restore both pinned revisions and the parent input from storage.
			parent := runtime.RunV2{ID: l.queue}
			var input []byte
			var revision string
			var step int
			err := l.DB.QueryRowContext(l.ctx, `SELECT v.definition,p.input,r.revision,
 (SELECT max(step) FROM events WHERE run_id=p.id)
 FROM runs p JOIN revisions v ON v.id=p.revision JOIN runs r ON r.id=$2 WHERE p.id=$1`, l.queue, id).Scan(&parent.Definition, &input, &revision, &step)
			if err != nil {
				t.Fatal(err)
			}
			if err = ir.Decode(input, &parent.Input); err != nil {
				t.Fatal(err)
			}
			registerVerdict(l, l.queue, "changes")
			probe := registerPull(l, revision, "")
			l.start()
			replacement := l.wake(parent)
			if replacement.GetRunID() == original {
				t.Fatal("expected replacement Pull")
			}
			step = waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
			changePull(l, func(p *pullRecord) {
				if p.current().ID != 9 || p.current().Claimed || len(p.Launches) != 0 || len(p.Fixes) != 0 {
					t.Fatal("work before prerequisites", p)
				}
				p.Ready = true
			})
			signal := func() {
				t.Helper()
				if err := l.temporal.SignalWorkflow(l.ctx, parent.ID, replacement.GetRunID(), "wake", true); err != nil {
					t.Fatal(err)
				}
			}
			signal()
			waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
			l.finish(l.temporal.GetWorkflow(l.ctx, reviewKey(l.queue, 9), ""), "reserve")
			if stage == "after" {
				finishOld("outdated")
			}
			signal()
			l.finish(replacement, "fix")
			changePull(l, func(p *pullRecord) {
				if len(p.Requests) != 3 {
					t.Fatal(p.Requests)
				}
				old, current := p.Requests[1], p.current()
				if old.Subject != (subject{"A", 8, 1}) || old.Verdict != "" || !slices.Equal(old.Findings, []string{"F1"}) ||
					current.Subject != (subject{"A", 9, 1}) || !slices.Equal(current.Causes, []string{"item-v9"}) ||
					current.Verdict != "changes" || !slices.Equal(current.Findings, []string{"F1"}) ||
					!slices.Equal(p.Launches, []int{9}) || !slices.Equal(p.Fixes, []int{9}) ||
					!probe.retried.Load() || !probe.lostDecision.Load() {
					t.Fatal("unexpected recovery", p)
				}
				t.Logf("crash=%s R8=outdated R9=%s launches=%v fixes=%v", stage, current.Verdict, p.Launches, p.Fixes)
			})
		})
	}
}
