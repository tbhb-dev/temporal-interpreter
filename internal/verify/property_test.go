package verify

import (
	"context"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

// Independent oracle for the example. Generate CI/review thresholds and
// failure tapes. The Go fuzz driver minimizes any failing tape and input.
func loopProperty(t testing.TB) func(*testing.T, uint8, uint8, []byte) {
	r := fixture(t, "fix-loop")
	p, err := engine.Compile(r.Definition)
	if err != nil {
		t.Fatal(err)
	}
	return func(t *testing.T, ci, review uint8, tape []byte) {
		s := r.Scenario
		s.Limit = 128
		s.Effects = maps.Clone(s.Effects)
		s.Effects["fix"] = slices.Clone(s.Effects["fix"])
		s.Effects["fix"][0].Events = nil
		failures := 0
		seen := map[string]bool{}
		for i, b := range tape {
			if i >= 32 {
				break
			}
			e := Event{Kind: "fail", ID: string(rune('A' + b%16)), After: int(b % 8), Lost: b&16 != 0}
			if b&32 != 0 {
				e.Kind = "restart"
			}
			if !e.Lost && !seen[e.ID] && e.Kind == "fail" {
				failures++
			}
			if !e.Lost {
				seen[e.ID] = true
			}
			s.Effects["fix"][0].Events = append(s.Effects["fix"][0].Events, e)
		}
		v := engine.Value{Tag: "Change", Data: map[string]any{"revision": 0, "ciPassAt": int(ci), "reviewPassAt": int(review)}}
		start, err := p.Start(v)
		if err != nil {
			t.Fatal(err)
		}
		w := world{State: *start, Facts: Facts{Version: 1}, Delivered: map[string]bool{}}
		m := workflow{program: p, scenario: s}
		report, err := explore(context.Background(), s, w, m.expand)
		if err != nil {
			t.Fatal(err)
		}
		end := "merge"
		if max(ci, review) > 2 {
			end = "abandoned"
		}
		if max(ci, review) > 0 && failures >= 3 {
			end = "@failed"
		}
		if !reflect.DeepEqual(report.Outcomes, map[string]int{end: 1}) {
			t.Fatalf("want %s, got %+v", end, report)
		}
	}
}
func TestGeneratedLoops(t *testing.T) {
	check := loopProperty(t)
	rng := rand.New(rand.NewPCG(7, 8))
	for range 2048 {
		tape := make([]byte, rng.IntN(18))
		for i := range tape {
			tape[i] = uint8(rng.Uint32())
		}
		check(t, uint8(rng.IntN(5)), uint8(rng.IntN(5)), tape)
	}
}
func FuzzLoop(f *testing.F) {
	check := loopProperty(f)
	f.Add(uint8(1), uint8(2), []byte{0, 32, 0, 1})
	f.Add(uint8(4), uint8(1), []byte{1, 2, 3})
	f.Fuzz(check)
}
