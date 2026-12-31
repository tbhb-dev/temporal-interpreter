package runtime

import (
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// Replay normalized observations 5..9 from the public repair trial. The
// ticks, delivery IDs and installation are synthetic. Associations are known.
func TestPullDebounce(t *testing.T) {
	steps := []simhub.Step{
		{Op: "open", Number: 2, SHA: "e3b7180970c2963b452b64190b831e20d54949eb"},
		{Op: "job", Number: 2, ID: 163731797996, Run: 52887685842, Name: "slugify", State: "failure"},
		{Op: "open", Number: 3, SHA: "f4f294e672237e29d4ae670d9b6ae94d225e135e"},
		{Op: "job", Number: 3, ID: 163744611026, Run: 52891578928, Name: "slugify", State: "success"},
		{Op: "close", Number: 2},
	}
	raw, err := os.ReadFile("../../examples/pull-events.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ir.Compile(raw, ir.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		mode         string
		reads, stale int
		closed       bool
	}{
		{"eager", 5, 0, true}, {"batch", 3, 0, true}, {"late", 3, 2, true}, {"last-only", 3, 0, true},
		{"missed", 2, 6, false}, {"sweep", 4, 3, true}, {"lagging", 6, 5, true},
	} {
		t.Run(test.mode, func(t *testing.T) {
			h, err := simhub.Run(simhub.Scenario{Repo: pull.Repository, RepoID: 1518658757, Installation: 1})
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
			type view struct {
				pending       []pull.Observation
				due           int
				valid, closed bool
				routes        []string
			}
			views := map[int]*view{2: {}, 3: {}}
			apply := func(s simhub.Step) {
				t.Helper()
				if err := h.Apply(s); err != nil {
					t.Fatal(err)
				}
			}
			refresh := func(n int) {
				v := views[n]
				pr, _, err := gh.PullRequests.Get(t.Context(), owner, repo, n)
				if err != nil {
					t.Fatal(err)
				}
				snapshot := pull.Snapshot{Number: n, Head: pr.GetHead().GetSHA(), Closed: pr.GetState() == "closed"}
				for _, o := range v.pending {
					trace, err := routePull(p, PullTurn{ID: o.Owner(n), Input: o.Input(snapshot, o.Job == "slugify")})
					if err != nil {
						t.Fatal(err)
					}
					v.routes = append(v.routes, trace[len(trace)-1].Call.ID)
				}
				v.pending = nil
				v.valid, v.closed = true, snapshot.Closed
			}
			drop := test.mode == "missed" || test.mode == "sweep" || test.mode == "lagging"
			stale := 0
			for tick := 0; tick <= 12; tick++ {
				for i, at := range []int{0, 1, 5, 6, 7} {
					if tick != at {
						continue
					}
					step := steps[i]
					if i == 4 {
						step.Drop = drop
						if test.mode == "lagging" {
							apply(simhub.Step{Op: "hold"})
						}
					}
					apply(step)
					ds := h.Drain()
					if step.Drop {
						if len(ds) != 0 || !views[2].valid || views[2].closed {
							t.Fatal("missing close should leave previous view")
						}
						continue
					}
					if len(ds) != 1 {
						t.Fatal(len(ds))
					}
					o, err := pull.Parse(ds[0].Event, ds[0].ID, ds[0].Body)
					if err != nil {
						t.Fatal(err)
					}
					v := views[step.Number]
					if test.mode != "late" {
						v.valid = false
					}
					if test.mode == "last-only" {
						v.pending = nil
					}
					v.pending = append(v.pending, o)
					v.due = tick + 2
					if test.mode == "eager" {
						refresh(step.Number)
					}
				}
				for _, n := range []int{2, 3} {
					v := views[n]
					if len(v.pending) > 0 && tick >= v.due {
						refresh(n)
					}
					if test.mode != "late" && v.valid && len(v.pending) > 0 {
						t.Fatal("stale view exposed")
					}
				}
				if tick == 10 && (test.mode == "sweep" || test.mode == "lagging") {
					refresh(2)
					refresh(3)
					if test.mode == "lagging" {
						if views[2].closed {
							t.Fatal("held read unexpectedly current")
						}
						apply(simhub.Step{Op: "sync"})
					}
				}
				if tick == 12 && test.mode == "lagging" {
					refresh(2)
					refresh(3)
				}
				if tick >= 7 && views[2].valid && !views[2].closed {
					stale++
				}
			}
			if stale != test.stale {
				t.Fatal("stale ticks", stale)
			}
			a, b := views[2], views[3]
			wantA, wantB := []string{"refreshHead", "startFix"}, []string{"refreshHead", "reconcile"}
			if test.mode == "last-only" {
				wantA, wantB = wantA[1:], wantB[1:]
			}
			if !drop {
				wantA = append(wantA, "confirmClosure")
			}
			snap := h.Snapshot()
			if len(snap.Calls) != test.reads || a.closed != test.closed || b.closed || !a.valid || !b.valid || !slices.Equal(a.routes, wantA) || !slices.Equal(b.routes, wantB) || snap.Truth.Pulls[2].State != "closed" {
				t.Fatal(len(snap.Calls), a, b)
			}
			t.Logf("reads=%d stale=%d two=%v closed=%t three=%v", len(snap.Calls), stale, a.routes, a.closed, b.routes)
		})
	}
}
