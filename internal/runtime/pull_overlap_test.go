package runtime

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// Delay application of completed HTTP responses on a logical clock. Ties
// process the new notification before the old response.
func TestBusyPull(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, tc := range []struct {
		name                    string
		replay, cap, dedup      bool
		reads, discarded, first int
	}{
		{"quiet", false, false, false, 1, 0, 15},
		{"capped", false, true, false, 3, 2, 13},
		{"distinct", false, true, true, 3, 2, 13},
		{"replayed", true, true, false, 3, 2, 13},
		{"filtered", true, true, true, 2, 1, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, err := simhub.Run(simhub.Scenario{Repo: pull.Repository, RepoID: 1, Installation: 1})
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(h)
			defer srv.Close()
			base := srv.URL + "/"
			gh, err := github.NewClient(github.WithHTTPClient(srv.Client()), github.WithURLs(&base, &base))
			if err != nil {
				t.Fatal(err)
			}
			owner, repo, _ := strings.Cut(pull.Repository, "/")
			seen := map[string]bool{}
			epoch, due, limit := 0, -1, -1
			reads, discarded, first := 0, 0, -1
			var latest string
			var pending *github.PullRequest
			ready, started := 0, 0
			for tick := 0; tick <= 15; tick++ {
				if tick < 12 {
					step := simhub.Step{Op: "job", Number: 1, Name: "ci", State: "success", ID: int64(tick + 1)}
					switch {
					case tick == 0:
						step = simhub.Step{Op: "open", Number: 1, SHA: a}
					case tick == 4:
						step = simhub.Step{Op: "push", Number: 1, SHA: b}
					case tc.replay:
						step = simhub.Step{Op: "replay", Delivery: latest}
					}
					if err := h.Apply(step); err != nil {
						t.Fatal(err)
					}
					ds := h.Drain()
					if len(ds) != 1 {
						t.Fatal(ds)
					}
					d := ds[0]
					latest = d.ID
					o, err := pull.Parse(d.Event, d.ID, d.Body)
					if err != nil || o.Key == "" {
						t.Fatal(o, err)
					}
					if !tc.dedup || !seen[o.Key] {
						seen[o.Key] = true
						epoch++
						if due < 0 {
							limit = tick + 3
						}
						due = tick + 2
						if tc.cap {
							due = min(limit, due)
						}
					}
				}
				if pending != nil && tick == ready {
					if started != epoch {
						discarded++
					} else {
						if pending.GetHead().GetSHA() != b {
							t.Fatal("installed stale head")
						}
						if first < 0 {
							first = tick
						}
					}
					pending = nil
				}
				if tick == due {
					if pending != nil {
						t.Fatal("overlap in single reader")
					}
					pending, _, err = gh.PullRequests.Get(t.Context(), owner, repo, 1)
					if err != nil {
						t.Fatal(err)
					}
					started, ready, due = epoch, tick+2, -1
					reads++
				}
			}
			t.Logf("reads=%d discarded=%d first usable=%d", reads, discarded, first)
			if reads != tc.reads || discarded != tc.discarded || first != tc.first || pending != nil || due != -1 {
				t.Fatal(tc)
			}
		})
	}
}

// Both GETs start before the unobserved push. The first request can reach
// the forge last. The latest request always returns to the owner first.
func TestOverlappingPullReads(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, tc := range []struct {
		name                 string
		processFirst, notify bool
		arrival, sequence    string
	}{
		{"ordered", true, false, a, b},
		{"reversed", false, false, b, a},
		{"ordered-wake", true, true, "", ""},
		{"reversed-wake", false, true, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, err := simhub.Run(simhub.Scenario{Repo: pull.Repository, RepoID: 1, Installation: 1, Steps: []simhub.Step{{Op: "open", Number: 1, SHA: a}}})
			if err != nil {
				t.Fatal(err)
			}
			h.Drain()
			read := func() string {
				t.Helper()
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("GET", "/repos/"+pull.Repository+"/pulls/1", nil))
				var p simhub.Pull
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil {
					t.Fatal(w.Code, w.Body.String())
				}
				return p.Head.SHA
			}
			// Issue two reads at epoch zero. Stage their server processing separately
			// from their delivery, then let a fresh sweep settle any disagreement.
			var replies [2]string
			before := 0
			if !tc.processFirst {
				before = 1
			}
			replies[before] = read()
			if err := h.Apply(simhub.Step{Op: "push", Number: 1, SHA: b, Drop: !tc.notify}); err != nil {
				t.Fatal(err)
			}
			epoch := len(h.Drain())
			replies[1-before] = read()
			arrival, sequence := "", ""
			for _, id := range []int{1, 0} {
				if epoch == 0 {
					arrival = replies[id]
					if id == 1 {
						sequence = replies[id]
					}
				}
			}
			if arrival != tc.arrival || sequence != tc.sequence || replies[0] == replies[1] {
				t.Fatal(arrival, sequence, replies)
			}
			if got := read(); got != b {
				t.Fatal("sweep", got)
			}
			t.Logf("arrival=%q sequence=%q sweep=B", arrival, sequence)
		})
	}
}
