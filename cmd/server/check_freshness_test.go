package main

import (
	"testing"

	"github.com/tbhb-dev/simhub"
)

// Each tick represents the interval [s,s+1). We model a consumer able to
// expire a decision locally, even when the publisher is unavailable.
func TestCheckFreshness(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		dismiss, notify, sync int // 60 means outside the observation window
		// Incorrect seconds in order: event only, poll, renewable TTL, fixed TTL, combined.
		want [5]int
	}{
		{"delivered", 1, 3, 26, [5]int{2, 29, 29, 9, 2}},
		{"dropped", 1, 60, 26, [5]int{59, 29, 29, 9, 9}},
		{"frozen", 1, 60, 60, [5]int{59, 59, 59, 9, 9}},
		{"valid", 60, 60, 26, [5]int{0, 0, 0, 50, 20}},
		{"valid-frozen", 60, 60, 60, [5]int{0, 0, 0, 50, 50}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
				{Op: "open", Number: 7, SHA: campaignHead},
				{Op: "review", Number: 7, ID: 1, Actor: "fixture", State: "approved", SHA: campaignHead},
				{Op: "hold"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			h.Drain()
			apply := func(s simhub.Step) {
				if err := h.Apply(s); err != nil {
					t.Fatal(err)
				}
			}
			var wrong [5]int
			approved, event, renew, proof := true, true, 0, 0
			for s := 0; s < 60; s++ {
				if s == tc.dismiss {
					apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1, Drop: tc.notify == 60})
				}
				if s == tc.notify {
					if len(h.Drain()) != 1 {
						t.Fatal("expected dismissal")
					}
					event = false
				}
				if s == tc.sync {
					apply(simhub.Step{Op: "sync"})
				}
				if s%5 == 0 {
					var rs []simhub.Review
					forgeRead(t, h, "pulls/7/reviews", &rs)
					if len(rs) != 1 || rs[0].ID != 1 {
						t.Fatal(rs)
					}
					approved = rs[0].State == "APPROVED"
					renew = s
					// Optimistic comparison only. The scheduler knows when the
					// snapshot advanced. A successful HTTP GET cannot prove this.
					if s >= tc.sync {
						proof = s
					}
				}
				valid := h.Snapshot().Truth.Reviews[7][0].State == "APPROVED"
				if valid != (s < tc.dismiss) {
					t.Fatal(s, valid)
				}
				for i, green := range []bool{event, approved, approved && s-renew < 10, s < 10, event && approved && s-proof < 10} {
					if green != valid {
						wrong[i]++
					}
				}
			}
			if wrong != tc.want {
				t.Fatal(wrong, tc.want)
			}
			t.Log("incorrect seconds", wrong)
		})
	}
}
