package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
)

// Compare an overwritable status per review with remembering dismissals.
// Both collect publication IDs separately. One trusted request and actor.
func TestReviewObservation(t *testing.T) {
	for _, tc := range []struct {
		mode                          string
		orders, overwritten, retained int
	}{
		{"complete", 24, 16, 0},
		{"missed", 6, 6, 6},
		{"refresh", 120, 60, 0},
		{"refresh-only", 24, 16, 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			const key = "R8.1/fixture"
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
				{Op: "open", Number: 7, SHA: campaignHead},
				{Op: "review", Number: 7, ID: 1, Actor: "fixture", State: "approved", Text: key},
			}})
			if err != nil {
				t.Fatal(err)
			}
			var page []simhub.Review
			forgeRead(t, h, "pulls/7/reviews", &page)
			if err := h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1, Drop: tc.mode == "missed" || tc.mode == "refresh-only"}); err != nil {
				t.Fatal(err)
			}
			if err := h.Apply(simhub.Step{Op: "review", Number: 7, ID: 2, Actor: "fixture", State: "approved", Text: key}); err != nil {
				t.Fatal(err)
			}
			var now []simhub.Review
			forgeRead(t, h, "pulls/7/reviews", &now)
			if len(now) != 2 || now[0].State != "DISMISSED" || now[1].State != "APPROVED" {
				t.Fatal(now)
			}
			observations := []simhub.Review{page[0]}
			if strings.HasPrefix(tc.mode, "refresh") {
				observations = append(observations, now[0])
			}
			secret := []byte("local fixture")
			for _, d := range h.Drain() {
				if d.Event != "pull_request_review" {
					continue
				}
				req, err := d.Request("http://fixture.invalid/", secret)
				if err != nil {
					t.Fatal(err)
				}
				body, err := github.ValidatePayload(req, secret)
				req.Body.Close()
				var e struct{ Review simhub.Review }
				if err != nil || json.Unmarshal(body, &e) != nil {
					t.Fatal(err)
				}
				e.Review.State = strings.ToUpper(e.Review.State)
				observations = append(observations, e.Review)
			}
			for _, r := range observations {
				if r.Body != key || r.Commit != campaignHead || r.User["login"] != "fixture" {
					t.Fatal(r)
				}
			}
			var orders, overwritten, retained int
			var visit func(int)
			visit = func(i int) {
				if i < len(observations) {
					for j := i; j < len(observations); j++ {
						observations[i], observations[j] = observations[j], observations[i]
						visit(i + 1)
						observations[i], observations[j] = observations[j], observations[i]
					}
					return
				}
				orders++
				seen, latest, dismissed := map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
				for _, r := range observations {
					seen[r.ID] = true
					latest[r.ID] = r.State == "APPROVED"
					dismissed[r.ID] = dismissed[r.ID] || r.State == "DISMISSED"
				}
				if len(seen) != 2 || !latest[2] || dismissed[2] {
					t.Fatal(seen, latest, dismissed)
				}
				if latest[1] {
					overwritten++
				}
				if latest[1] && !dismissed[1] {
					retained++
				}
			}
			visit(0)
			t.Logf("orders=%d false active overwrite=%d retain dismissal=%d", orders, overwritten, retained)
			if orders != tc.orders || overwritten != tc.overwritten || retained != tc.retained {
				t.Fatal(orders, overwritten, retained)
			}
		})
	}
}

// Both reviews were already displayed as active when the operator acted.
// Vary the arrival of that command and the evidence of a later dismissal.
func TestReviewStatusAck(t *testing.T) {
	const key = "R8.1/fixture"
	h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
		{Op: "open", Number: 7, SHA: campaignHead},
		{Op: "review", Number: 7, ID: 1, Actor: "fixture", State: "approved", Text: key},
		{Op: "review", Number: 7, ID: 2, Actor: "fixture", State: "approved", Text: key},
	}})
	if err != nil {
		t.Fatal(err)
	}
	type view struct{ ids, active [2]int64 }
	read := func() view {
		t.Helper()
		var v view
		var page []simhub.Review
		forgeRead(t, h, "pulls/7/reviews", &page)
		for i, r := range page {
			v.ids[i] = r.ID
			if r.State == "APPROVED" {
				v.active[i] = r.ID
			}
		}
		return v
	}
	seen := read()
	h.Drain()
	if err := h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}); err != nil {
		t.Fatal(err)
	}
	fresh := read()
	if seen.ids != [2]int64{1, 2} || seen.active != seen.ids || fresh.ids != seen.ids || fresh.active != [2]int64{0, 2} {
		t.Fatal(seen, fresh)
	}
	events := h.Drain()
	if len(events) != 1 {
		t.Fatal(events)
	}
	var event struct{ Review simhub.Review }
	if err := json.Unmarshal(events[0].Body, &event); err != nil || event.Review.ID != 1 || event.Review.State != "dismissed" {
		t.Fatal(event, err)
	}
	// Insert the command at every cut in all six evidence orders.
	for _, tc := range []struct {
		rule             string
		accepted, hidden int
	}{
		{"ids", 24, 24}, {"last", 12, 4}, {"remember", 8, 0},
	} {
		rule := tc.rule
		accepted, hidden, unknown := 0, 0, 0
		for _, order := range []string{"SFH", "SHF", "FSH", "FHS", "HSF", "HFS"} {
			for cut := 0; cut <= len(order); cut++ {
				current := seen
				observed, ack := false, false
				matches := func() bool { return current.ids == seen.ids && (rule == "ids" || current.active == seen.active) }
				for _, op := range order[:cut] + "A" + order[cut:] {
					switch op {
					case 'S':
						current = seen
					case 'F':
						current = fresh
						observed = true
					case 'H':
						current.active[event.Review.ID-1] = 0
						observed = true
					case 'A':
						ack = matches()
						if ack {
							accepted++
							if !observed {
								unknown++
							}
						}
					}
					if observed && rule == "remember" {
						current.active[0] = 0
					}
				}
				// A command records what was seen. Recompute coverage after all deliveries.
				if ack && matches() {
					hidden++
				}
			}
		}
		t.Logf("rule=%s accepted=%d beforeEvidence=%d hidden=%d", rule, accepted, unknown, hidden)
		if unknown != 8 || accepted != tc.accepted || hidden != tc.hidden {
			t.Fatal(rule, accepted, unknown, hidden)
		}
	}
}
