package eventmodel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// Interleave an open read, merge and merged read with two local commits.
// With frozen reads the open reply can also follow the merge.
func TestMergeWindow(t *testing.T) {
	type evidence struct {
		openAt, closedAt       int
		open, closed, delivery string
	}
	const head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	eligible := []bool{true, false, true} // plan 7 approved, edit to 8, approve 8
	for _, lag := range []bool{false, true} {
		possible := map[evidence]map[bool]bool{}
		runs, wrong := 0, 0
		for openAt := range eligible {
			for closedAt := openAt; closedAt < len(eligible); closedAt++ {
				for mergedAt := 0; mergedAt <= closedAt; mergedAt++ {
					if !lag && mergedAt < openAt {
						continue
					}
					h, err := simhub.Run(simhub.Scenario{Repo: "org/repo", RepoID: 1, Installation: 1})
					if err != nil {
						t.Fatal(err)
					}
					apply := func(step simhub.Step) {
						t.Helper()
						if err := h.Apply(step); err != nil {
							t.Fatal(err)
						}
					}
					read := func(merged bool) string {
						t.Helper()
						w := httptest.NewRecorder()
						h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/repos/org/repo/pulls/1", nil))
						var p simhub.Pull
						if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Merged != merged || p.Head.SHA != head {
							t.Fatal(w.Code, w.Body.String())
						}
						return w.Body.String()
					}
					apply(simhub.Step{Op: "open", Number: 1, SHA: head})
					h.Drain()
					if lag {
						apply(simhub.Step{Op: "hold"})
					}
					e := evidence{openAt: openAt, closedAt: closedAt}
					for i := range eligible {
						if i == openAt {
							e.open = read(false)
						}
						if i == mergedAt {
							apply(simhub.Step{Op: "merge", Number: 1, SHA: head, Delay: 1})
						}
						if i == closedAt {
							if lag {
								apply(simhub.Step{Op: "sync"})
							}
							e.closed = read(true)
						}
					}
					apply(simhub.Step{Op: "advance", MS: 1})
					ds := h.Drain()
					if len(ds) != 1 {
						t.Fatal(ds)
					}
					e.delivery = string(ds[0].Body)
					if possible[e] == nil {
						possible[e] = map[bool]bool{}
					}
					possible[e][eligible[mergedAt]] = true
					runs++
					// Negative control: treat an open response as a lower
					// bound and infer certainty if no local commit intervened.
					if openAt == closedAt && eligible[openAt] != eligible[mergedAt] {
						wrong++
					}
				}
			}
		}
		ambiguous := 0
		for e, outcomes := range possible {
			if len(outcomes) > 1 {
				ambiguous++
			}
			if e.openAt == 0 && e.closedAt == 2 && len(outcomes) != 2 {
				t.Fatal("matching green endpoints hid no gap")
			}
		}
		t.Logf("lag=%t runs=%d observations=%d ambiguous=%d wrong narrow windows=%d", lag, runs, len(possible), ambiguous, wrong)
		if len(possible) != 6 || (!lag && (runs != 10 || ambiguous != 3 || wrong != 0)) || (lag && (runs != 14 || ambiguous != 5 || wrong != 2)) {
			t.Fatal("unexpected evidence partition")
		}
	}
}
