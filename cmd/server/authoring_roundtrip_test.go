package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/examples"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// Compare the graph seen by a typed reader with the one stored under
// the canonical revision. Use the real Question graph, without starting it.
func TestAuthoringRoundTrip(t *testing.T) {
	l := newLab(t)
	budget := func(raw []byte) int {
		t.Helper()
		var g ir.Graph
		if err := ir.Decode(raw, &g); err != nil {
			t.Fatal(err)
		}
		return g.Budget
	}
	const original = `"budget":8`
	if bytes.Count(examples.Question, []byte(original)) != 1 {
		t.Fatal("unexpected Question budget")
	}
	const lowerFirst = `"budget":8,"Budget":9`
	pair, _, err := ir.Revision(bytes.Replace(examples.Question, []byte(original), []byte(lowerFirst), 1))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, fields  string
		input, stored int
	}{
		{"original", original, 8, 8},
		{"same", `"budget":8,"budget":8`, 0, 0},
		{"different", `"budget":8,"budget":9`, 0, 0},
		{"escaped", `"budget":8,"budg\u0065t":9`, 0, 0},
		{"capital", `"Budget":9`, 9, 9},
		{"lower-first", lowerFirst, 9, 8},
		{"upper-first", `"Budget":9,"budget":8`, 8, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := bytes.Replace(examples.Question, []byte(original), []byte(tc.fields), 1)
			rev, err := l.saveRaw(l.ctx, raw)
			if tc.input == 0 {
				if err == nil || !strings.Contains(err.Error(), `duplicate key "budget"`) || rev != "" {
					t.Fatal(rev, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var saved []byte
			if err := l.DB.QueryRowContext(l.ctx, "SELECT definition FROM revisions WHERE id=$1", rev).Scan(&saved); err != nil {
				t.Fatal(err)
			}
			key, canonical, err := ir.Revision(raw)
			if err != nil || key != rev {
				t.Fatal(err, key, rev)
			}
			a, b, c := budget(raw), budget(canonical), budget(saved)
			t.Logf("typed=%d canonical=%d stored=%d", a, b, c)
			if a != tc.input || b != tc.stored || c != tc.stored {
				t.Fatal(a, b, c)
			}
			if tc.name == "upper-first" && pair != rev {
				t.Fatal("different revisions for reordered keys")
			}
		})
	}
}
