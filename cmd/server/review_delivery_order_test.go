package main

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// Both requests are already authorized for delivery. Change commit order
// independently of request order, then replay the old transport key.
func TestReviewDeliveryOrder(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		approve9, late, held bool
		latest, current      string
	}{
		{"changes", false, false, false, "CHANGES_REQUESTED", "CHANGES_REQUESTED"},
		{"late-approval", false, true, false, "APPROVED", "CHANGES_REQUESTED"},
		{"hidden-changes", false, false, true, "APPROVED", "unknown"},
		{"approval", true, false, false, "APPROVED", "APPROVED"},
		{"late-changes", true, true, false, "CHANGES_REQUESTED", "APPROVED"},
		{"hidden-approval", true, false, true, "CHANGES_REQUESTED", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, Branch: "feature", SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			d := reviewDestination{hub: h, keyed: true}
			marker := func(n int) string { return fmt.Sprintf("demo/orbit/7/%s/item8/plan1/R%d.1/fixture", campaignHead, n) }
			deliver := func(n int) {
				t.Helper()
				event := "REQUEST_CHANGES"
				if (n == 9) == tc.approve9 {
					event = "APPROVE"
				}
				raw := []byte(fmt.Sprintf(`{"event":%q,"commit_id":%q,"body":%q}`, event, campaignHead, marker(n)))
				w := httptest.NewRecorder()
				d.commit(w, fixturePull+"/reviews", raw)
				if w.Code/100 != 2 {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			if tc.late {
				deliver(9)
				deliver(8)
			} else {
				deliver(8)
				if tc.held {
					if err := h.Apply(simhub.Step{Op: "hold"}); err != nil {
						t.Fatal(err)
					}
				}
				deliver(9)
			}
			deliver(8)
			if len(h.Snapshot().Truth.Reviews[7]) != 2 || d.replays != 1 {
				t.Fatal("keyed delivery failed")
			}
			observe := func() (string, string) {
				var reviews []simhub.Review
				forgeRead(t, h, "pulls/7/reviews", &reviews)
				latest, current := "unknown", "unknown"
				var highest int64
				if len(reviews) == 2 {
					// The whole marker-free stream can match despite opposite R9 verdicts.
					if reviews[0].ID != 1 || reviews[1].ID != 2 || reviews[0].State == reviews[1].State || (!tc.held && reviews[1].State != tc.latest) {
						t.Fatal(reviews)
					}
				} else if !tc.held || len(reviews) != 1 || reviews[0].ID != 1 {
					t.Fatal(reviews)
				}
				for _, r := range reviews {
					if r.Commit != campaignHead || r.User["login"] != "fixture" {
						t.Fatal(r)
					}
					if r.ID > highest {
						highest, latest = r.ID, r.State
					}
					if r.Body == marker(9) {
						current = r.State
					}
				}
				return latest, current
			}
			latest, current := observe()
			if latest != tc.latest || current != tc.current {
				t.Fatal(latest, current)
			}
			if tc.held {
				if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
					t.Fatal(err)
				}
			}
			_, synced := observe()
			want := "CHANGES_REQUESTED"
			if tc.approve9 {
				want = "APPROVED"
			}
			if synced != want {
				t.Fatal(synced)
			}
			t.Logf("highest=%s R9=%s synced R9=%s", latest, current, synced)
		})
	}
}
