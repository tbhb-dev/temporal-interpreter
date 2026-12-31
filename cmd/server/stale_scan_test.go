package main

import (
	"slices"
	"testing"

	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
)

// Count server history independently of the domain records. An activity
// schedule need not correspond to one attempt.
func wakeCost(l *lab, run client.WorkflowRun) (signals, scheduled, events int) {
	it := l.temporal.GetWorkflowHistory(l.ctx, run.GetID(), run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
	for it.HasNext() {
		e, err := it.Next()
		if err != nil {
			l.t.Fatal(err)
		}
		events++
		switch e.EventType {
		case enum.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED:
			signals++
		case enum.EVENT_TYPE_ACTIVITY_TASK_SCHEDULED:
			scheduled++
		}
	}
	return
}

func TestStaleScanFlood(t *testing.T) {
	l := newLab(t)
	parent, reviewer, _ := preparePull(l, "changes", "")
	l.start()
	original := l.wake(parent)
	step := waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", 0)
	changePull(l, func(p *pullRecord) { p.Ready = true })
	l.wake(parent)
	step = waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
	l.finish(l.temporal.GetWorkflow(l.ctx, reviewer.ID, ""), "reserve")
	delayed := pendingPull(l)
	if delayed == nil {
		t.Fatal("missing R8 scan")
	}
	if err := l.temporal.TerminateWorkflow(l.ctx, parent.ID, original.GetRunID(), "hold R8 scan"); err != nil {
		t.Fatal(err)
	}

	// Same subject, different request. R8 wants a fix. R9 will approve.
	changePull(l, func(p *pullRecord) { p.requireReview("answers"); p.Ready = false })
	if pendingPull(l) != nil {
		t.Fatal("scan still sees R8")
	}
	fresh := &lab{server: l.server, t: t, ctx: l.ctx, queue: l.queue + "-new"}
	var rev string
	if err := l.DB.QueryRowContext(l.ctx, "SELECT revision FROM runs WHERE id=$1", reviewer.ID).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	registerVerdict(fresh, parent.ID, "approved")
	registerPull(fresh, rev, "")
	const burst = 32
	owner := fresh.wake(*delayed)
	for i := 1; i < burst; i++ {
		if fresh.wake(*delayed).GetRunID() != owner.GetRunID() {
			t.Fatal("split burst")
		}
	}
	fresh.start()
	step = waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
	changePull(l, func(p *pullRecord) {
		if p.current().ID != 9 || p.current().Claimed || !slices.Equal(p.Launches, []int{8}) || len(p.Approvals)+len(p.Fixes) != 0 {
			t.Fatal("R8 authorized R9", p)
		}
		p.Ready = true
	})
	fresh.wake(parent)
	waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
	id := reviewKey(parent.ID, 9)
	waitForPhase(t, l.ctx, l.server, id, "sleeping", 0)
	changePull(l, func(p *pullRecord) {
		if !p.current().Claimed || p.current().Verdict != "" || !slices.Equal(p.current().Findings, []string{"F1"}) {
			t.Fatal("missing finding", p)
		}
		p.Open = nil
	})
	if err := l.temporal.SignalWorkflow(l.ctx, id, "", "wake", true); err != nil {
		t.Fatal(err)
	}
	l.finish(l.temporal.GetWorkflow(l.ctx, id, ""), "approved")
	fresh.wake(parent)
	l.finish(owner, "approved")
	signals, activities, events := wakeCost(l, owner)
	if signals != burst+2 {
		t.Fatalf("got %d signals", signals)
	}
	t.Logf("queued=%d current=2 runs=1 scheduled=%d events=%d", burst, activities, events)

	const serial = 4
	seen := map[string]bool{owner.GetRunID(): true}
	var totalActivities, totalEvents int
	for range serial {
		if pendingPull(l) != nil {
			t.Fatal("fresh scan redelivered settled work")
		}
		late := fresh.wake(*delayed)
		if seen[late.GetRunID()] {
			t.Fatal("expected a distinct late execution")
		}
		seen[late.GetRunID()] = true
		l.finish(late, "approved")
		_, a, e := wakeCost(l, late)
		totalActivities += a
		totalEvents += e
	}
	changePull(l, func(p *pullRecord) {
		if len(p.Requests) != 3 || p.Requests[1].Verdict != "changes" || p.current().Verdict != "approved" || !slices.Equal(p.Launches, []int{8, 9}) || !slices.Equal(p.Approvals, []int{9}) || len(p.Fixes) != 0 {
			t.Fatal("duplicate or stale effect", p)
		}
		t.Logf("serial=%d extra_runs=%d scheduled=%d events=%d launches=%v approvals=%v fixes=%v", serial, len(seen)-1, totalActivities, totalEvents, p.Launches, p.Approvals, p.Fixes)
	})
}
