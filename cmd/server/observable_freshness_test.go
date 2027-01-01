package main

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
)

// Compare what an HTTP and webhook consumer actually sees. Snapshot is
// used only after the observation window to check the hidden state.
func TestObservableFreshness(t *testing.T) {
	type sample struct {
		Status        int
		Headers, Body string
		Events        []simhub.Delivery
	}
	observe := func(mode string) []sample {
		h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
			{Op: "open", Number: 7, SHA: campaignHead},
			{Op: "review", Number: 7, ID: 1, Actor: "fixture", State: "approved", SHA: campaignHead, Delay: 20000},
		}})
		if err != nil {
			t.Fatal(err)
		}
		apply := func(s simhub.Step) {
			if err := h.Apply(s); err != nil {
				t.Fatal(err)
			}
		}
		h.Drain()
		if mode != "valid" {
			apply(simhub.Step{Op: "hold"})
			dismiss := simhub.Step{Op: "dismiss", Number: 7, ID: 1, Drop: true}
			if mode == "event" {
				dismiss.Drop = false
				dismiss.Delay = 10000
			}
			apply(dismiss)
		}
		var trace []sample
		for sec := 0; sec < 60; sec += 5 {
			if sec > 0 {
				apply(simhub.Step{Op: "advance", MS: 5000})
			}
			if sec == 30 && mode == "sync" {
				apply(simhub.Step{Op: "sync"})
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", fixturePull+"/reviews", nil))
			headers, err := json.Marshal(w.Header())
			if err != nil || w.Code != 200 {
				t.Fatal(err, w.Code)
			}
			trace = append(trace, sample{w.Code, string(headers), w.Body.String(), h.Drain()})
		}
		if (h.Snapshot().Truth.Reviews[7][0].State == "APPROVED") != (mode == "valid") {
			t.Fatal(mode)
		}
		return trace
	}
	baseline := observe("valid")
	for _, tc := range []struct {
		mode                      string
		divergence, naive, sticky int
	}{
		{"valid", 60, 0, 0}, {"silent", 60, 60, 60}, {"event", 10, 60, 10}, {"sync", 30, 30, 30},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			trace := observe(tc.mode)
			first, naive, sticky := 60, 0, 0
			veto := false
			for i, s := range trace {
				if first == 60 && !reflect.DeepEqual(s, baseline[i]) {
					first = i * 5
				}
				var rs []simhub.Review
				if json.Unmarshal([]byte(s.Body), &rs) != nil || len(rs) != 1 || rs[0].ID != 1 {
					t.Fatal(s)
				}
				green := rs[0].State == "APPROVED"
				veto = veto || rs[0].State == "DISMISSED"
				for _, d := range s.Events {
					secret := []byte("fixture")
					req, err := d.Request("http://fixture.invalid", secret)
					if err != nil {
						t.Fatal(err)
					}
					raw, err := github.ValidatePayload(req, secret)
					req.Body.Close()
					var event github.PullRequestReviewEvent
					if err != nil || json.Unmarshal(raw, &event) != nil || event.GetReview().GetID() != 1 {
						t.Fatal(err, event)
					}
					veto = veto || event.GetAction() == "dismissed"
				}
				// Listing wins in the polling control. The veto survives old
				// approvals from either channel and applies only to this review ID.
				valid := tc.mode == "valid"
				if green != valid {
					naive += 5
				}
				if (green && !veto) != valid {
					sticky += 5
				}
			}
			if first != tc.divergence || naive != tc.naive || sticky != tc.sticky || len(trace[4].Events) != 1 {
				t.Fatal(first, naive, sticky)
			}
			t.Logf("identical seconds=%d listing errors=%ds veto errors=%ds", first, naive, sticky)
		})
	}
}
