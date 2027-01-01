package runtime

import (
	"fmt"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// Two batches share a queue and workflow. Each starts with a stale receipt.
// Repeat the first scan in a new scope and then request a genuinely new scan.
func TestRaceReadVisit(t *testing.T) {
	p, err := ir.Compile([]byte(`{
 "version":2,"name":"Scan two receipts","input":"Reply","entry":{"to":"read"},"budget":5,
 "types":{"Reply":{"record":{"name":"string"}}},
 "nodes":[
 {"id":"read","kind":"activity","activity":"ReadNext","input":"Reply","maxVisits":2,
 "exhausted":{"to":"limit"},"routes":[
 {"when":"out.name == 'A' || out.name == 'C'","to":"read","send":{"ref":"root"}},
 {"to":"done"}]},
 {"id":"limit","kind":"end","input":{"exhausted":"Reply"}},
 {"id":"done","kind":"end","input":"Reply"}]}`), raceRegistry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ key, same, shifted string }{
		{"node", "limit/limit/limit:BCD", "limit/limit/limit:BCD"},
		{"token", "B/D/empty:", "B/D/empty:"},
		{"step", "B/B/D:", "B/D/D:"},
		{"visit", "B/B/B:CD", "B/B/B:CD"},
		{"request", "B/B/D:", "B/B/D:"},
	} {
		for _, shift := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s/offset%d", tc.key, shift), func(t *testing.T) {
				queue := "ABCD"
				receipts := map[string]string{}
				scan := func(request, scope string, offset int) string {
					t.Helper()
					state, err := p.Start(raceReply(""), scope, offset)
					if err != nil {
						t.Fatal(err)
					}
					for {
						call, err := p.Current(state)
						if err != nil {
							t.Fatal(err)
						}
						if call.ID == "done" {
							return call.Input.Data["name"].(string)
						}
						if call.Exhausted {
							return "limit"
						}
						if call.ID != "read" || call.Input.Data["name"] != "" {
							t.Fatal(call)
						}
						key := call.ID
						switch tc.key {
						case "token":
							key = call.Token
						case "step":
							key = fmt.Sprint(call.Step)
						case "visit":
							key = fmt.Sprint(call.Visit)
						case "request":
							key = fmt.Sprintf("%s/%d", request, call.Visit)
						}
						item, ok := receipts[key]
						if !ok {
							if queue == "" {
								return "empty"
							}
							item, queue = queue[:1], queue[1:]
							receipts[key] = item
						}
						if _, err := p.Complete(state, call.Token, raceReply(item), false); err != nil {
							t.Fatal(err)
						}
					}
				}
				first := scan("1", "original", 0)
				again := scan("1", "replacement", shift)
				next := scan("2", "next", 2)
				got := first + "/" + again + "/" + next + ":" + queue
				want := tc.same
				if shift != 0 {
					want = tc.shifted
				}
				if got != want {
					t.Fatal(got, want)
				}
				t.Log(got)
			})
		}
	}
}
