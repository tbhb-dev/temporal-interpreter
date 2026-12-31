package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// Force each possible serialization of two conflicting writers. The
// destination decides atomically within d.mu in the corresponding HTTP fixture.
func TestReviewKey(t *testing.T) {
	for _, rule := range []string{"verdict-key", "request-key", "compare"} {
		for _, first := range []string{"APPROVE", "REQUEST_CHANGES"} {
			t.Run(rule+"/"+first, func(t *testing.T) {
				h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, Branch: "feature", SHA: campaignHead}}})
				if err != nil {
					t.Fatal(err)
				}
				d := reviewDestination{hub: h, keyed: true}
				// Compare only the varying field. Actor, commit and subject are fixed.
				admitted := map[int]string{}
				post := func(request int, event string) (int, simhub.Review) {
					t.Helper()
					d.mu.Lock()
					defer d.mu.Unlock()
					key := fmt.Sprintf("demo/orbit/7/%s/item8/plan1/R%d.1/fixture", campaignHead, request)
					switch rule {
					case "verdict-key":
						key += "/" + event
					case "compare":
						if prior := admitted[request]; prior != "" && prior != event {
							return 409, simhub.Review{}
						}
					}
					raw := []byte(fmt.Sprintf(`{"event":%q,"commit_id":%q,"body":%q}`, event, campaignHead, key))
					w := httptest.NewRecorder()
					d.commit(w, fixturePull+"/reviews", raw)
					var r simhub.Review
					if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
						t.Fatal(w.Code, err)
					}
					admitted[request] = event
					return w.Code, r
				}
				other := "REQUEST_CHANGES"
				if first == other {
					other = "APPROVE"
				}
				states := map[string]string{"APPROVE": "APPROVED", "REQUEST_CHANGES": "CHANGES_REQUESTED"}
				code, a := post(8, first)
				if code != 201 || a.State != states[first] {
					t.Fatal(code, a)
				}
				code, b := post(8, other)
				n := len(h.Snapshot().Truth.Reviews[7])
				t.Logf("second=%s response=%d state=%q commits=%d", other, code, b.State, n)
				switch rule {
				case "verdict-key":
					if code != 201 || a.ID == b.ID || b.State != states[other] || n != 2 {
						t.Fatal(code, b, n)
					}
				case "request-key":
					if code != 200 || b.ID != a.ID || b.State != a.State || n != 1 {
						t.Fatal(code, b, n)
					}
				case "compare":
					if code != 409 || b.ID != 0 || n != 1 {
						t.Fatal(code, b, n)
					}
				}
				code, retry := post(8, first)
				if code != 200 || retry.ID != a.ID || retry.State != a.State {
					t.Fatal(code, retry)
				}
				code, next := post(9, other)
				if code != 201 || next.State != states[other] || len(h.Snapshot().Truth.Reviews[7]) != n+1 {
					t.Fatal(code, next)
				}
			})
		}
	}
}
