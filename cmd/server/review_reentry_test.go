package main

import (
	"slices"
	"testing"
)

// Keep the workflow definition, subject and request constant. Only the
// scripted reply on the worker handling a later run may differ.
func TestReviewReentry(t *testing.T) {
	for _, first := range []string{"approved", "changes"} {
		for _, next := range []string{"approved", "changes"} {
			t.Run(first+"/"+next, func(t *testing.T) {
				l := newLab(t)
				seedPublication(l, false)
				registerVerdict(l, l.queue, first)
				graph := l.graph("reviewer", reviewKey(l.queue, 8))
				l.start()
				original := l.wake(graph)
				var fixes []int
				want, consume := "approved", "RecordApproval"
				if first == "changes" {
					want, consume = "reserve", "ReserveFix"
					fixes = []int{8}
				}
				l.finish(original, want)
				changePull(l, func(p *pullRecord) { p.Open = []string{"F2"} })

				other := &lab{server: l.server, t: t, ctx: l.ctx, queue: l.queue + "-later"}
				registerVerdict(other, l.queue, next)
				other.start()
				again := other.wake(graph)
				if again.GetRunID() == original.GetRunID() {
					t.Fatal("expected another run")
				}
				if next == "approved" {
					waitForPhase(t, l.ctx, l.server, graph.ID, "sleeping", 0)
				} else {
					other.finish(again, want)
				}
				changePull(l, func(p *pullRecord) {
					blocked := first == "approved"
					// Control at the same locked snapshot. Supply the recorded
					// verdict to the blocker check on an already judged request.
					r := p.current()
					if r.Verdict != first || p.checkVerdict(r, r.Verdict).Value.Data["action"] != p.action() {
						t.Error(p)
					}
					result := p.consumeVerdict(consume)
					t.Logf("stored=%s script=%s sleeping=%t pull=%s superseded=%t launches=%v", first, next, next == "approved", p.action(), result.Superseded, p.Launches)
					if result.Superseded != blocked || len(p.Approvals) != 0 || !slices.Equal(p.Fixes, fixes) {
						t.Error(p)
					}
					p.Open = nil
				})
				if next == "approved" {
					other.wake(graph)
					other.finish(again, want)
				}
				changePull(l, func(p *pullRecord) {
					if p.current().Verdict != first || p.current().Revision != 1 || !slices.Equal(p.Launches, []int{8}) || p.action() != want {
						t.Error(p)
					}
				})
			})
		}
	}
}
