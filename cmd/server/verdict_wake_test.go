package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
)

// One scan of the isolated fixture. No run ID, verdict or wake payload is
// supplied by the caller. Reading this snapshot cannot acknowledge delivery.
func pendingPull(l *lab) *runtime.RunV2 {
	l.t.Helper()
	var run runtime.RunV2
	var state, input []byte
	err := l.DB.QueryRowContext(l.ctx, `SELECT f.state,p.id,v.definition,p.input
 FROM subject_fixture f JOIN runs p ON p.id=f.pull_id JOIN revisions v ON v.id=p.revision`).Scan(&state, &run.ID, &run.Definition, &input)
	if err != nil {
		l.t.Fatal(err)
	}
	var p pullRecord
	if err := json.Unmarshal(state, &p); err != nil {
		l.t.Fatal(err)
	}
	if !p.pendingVerdict() {
		return nil
	}
	if err := ir.Decode(input, &run.Input); err != nil {
		l.t.Fatal(err)
	}
	return &run
}

func TestPendingVerdict(t *testing.T) {
	s := subject{"A", 8, 1}
	p := pullRecord{Subject: s, Ready: true, Requests: []reviewRequest{{ID: 8, Subject: s, Claimed: true, Verdict: "approved"}}}
	if !p.pendingVerdict() {
		t.Fatal("missing approval")
	}
	p.Open = []string{"new-blocker"}
	if p.pendingVerdict() || !p.consumeVerdict("RecordApproval").Superseded || len(p.Approvals) != 0 {
		t.Fatal("consumed an approval despite a new blocker")
	}
	p.Open = nil
	p.Subject.Plan++
	if p.pendingVerdict() || !p.consumeVerdict("RecordApproval").Superseded {
		t.Fatal("accepted the wrong plan")
	}
	p.requireReview("new-plan")
	if p.pendingVerdict() {
		t.Fatal("rediscovered a previous request")
	}
}

func TestLostVerdictWake(t *testing.T) {
	for _, verdict := range []string{"approved", "changes"} {
		t.Run(verdict, func(t *testing.T) {
			l := newLab(t)
			parent, reviewer, probe := preparePull(l, verdict, "")
			l.start()
			original := l.wake(parent)
			step := waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", 0)
			changePull(l, func(p *pullRecord) { p.Ready = true })
			l.wake(parent)
			waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
			decision, want := "reserve", "fix"
			var fixes, approvals []int
			if verdict == "approved" {
				decision, want = "approved", "approved"
				approvals = []int{8}
				waitForPhase(t, l.ctx, l.server, reviewer.ID, "sleeping", 0)
				changePull(l, func(p *pullRecord) { p.Open = nil })
				l.wake(reviewer)
			} else {
				fixes = []int{8}
			}
			l.finish(l.temporal.GetWorkflow(l.ctx, reviewer.ID, ""), decision)

			// Drop the entire verdict notification. Kill the sleeping owner before
			// its timer can recover. Only a scan of committed state remains.
			kill := func(run client.WorkflowRun) {
				t.Helper()
				if err := l.temporal.TerminateWorkflow(l.ctx, run.GetID(), run.GetRunID(), "fixture owner lost"); err != nil {
					t.Fatal(err)
				}
			}
			kill(original)
			rescue := &lab{t: t, ctx: l.ctx, server: l.server, queue: l.queue + "-rescue", ops: l.ops}
			sweep := func() client.WorkflowRun {
				t.Helper()
				r := pendingPull(rescue)
				if r == nil {
					t.Fatal("lost pending verdict")
				}
				return rescue.wake(*r)
			}
			// Hold the new queue idle until two sweeps have reached the same
			// replacement. Even a successful signal must leave recovery possible.
			first := sweep()
			duplicate := sweep()
			if first.GetID() != parent.ID || first.GetRunID() == original.GetRunID() || duplicate.GetRunID() != first.GetRunID() {
				t.Fatal("sweeps did not find one replacement")
			}
			kill(first)
			// One more scanner reads the same work, then stalls before sending.
			delayed := pendingPull(rescue)
			if delayed == nil {
				t.Fatal("signal acknowledged a verdict")
			}
			second := sweep()
			if second.GetRunID() == first.GetRunID() {
				t.Fatal("no replacement after second loss")
			}
			rescue.start()
			l.finish(second, want)
			if !probe.lostDecision.Load() || pendingPull(rescue) != nil {
				t.Fatal("missing retry or settled verdict still pending")
			}
			// Signal-With-Start can reopen a completed workflow. Verify the
			// late pass returns the existing outcome without a second charge.
			late := rescue.wake(*delayed)
			if late.GetRunID() == second.GetRunID() {
				t.Fatal("expected a late run")
			}
			l.finish(late, want)
			if pendingPull(rescue) != nil {
				t.Fatal("late pass rearmed a verdict")
			}
			changePull(l, func(p *pullRecord) {
				if len(p.Requests) != 2 || p.current().Verdict != verdict || !slices.Equal(p.Launches, []int{8}) ||
					!slices.Equal(p.Fixes, fixes) || !slices.Equal(p.Approvals, approvals) {
					t.Fatal("unexpected consumption", p)
				}
				t.Logf("verdict=%s launches=%v approvals=%v fixes=%v", verdict, p.Launches, p.Approvals, p.Fixes)
			})
		})
	}
}
