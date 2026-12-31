package hierarchy

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

func planScores(t *testing.T, count int, edit func(*ir.Tree)) (Job, error) {
	t.Helper()
	raw, err := os.ReadFile("../../examples/tree.json")
	if err != nil {
		t.Fatal(err)
	}
	var g ir.Graph
	if err = ir.Decode(raw, &g); err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(g.Nodes[0].Tree)
	}
	raw, err = json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ir.Compile(raw, ir.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	items := make([]any, count)
	for i := range items {
		items[i] = map[string]any{"score": i % 5}
	}
	s, err := p.Start(ir.Value{Tag: "Batch", Data: map[string]any{"items": items}}, "test", 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Current(s)
	if err != nil {
		t.Fatal(err)
	}
	return Plan(p, c, "scores")
}

func TestPlanBounds(t *testing.T) {
	for name, change := range map[string]func(*ir.Tree){
		"total": func(s *ir.Tree) { s.MaxChildren = 14 },
		"depth": func(s *ir.Tree) { s.MaxDepth = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := planScores(t, 17, change); err == nil {
				t.Fatal("oversize tree accepted")
			}
		})
	}
	if _, err := planScores(t, 4097, func(s *ir.Tree) { s.Fanout = 8; s.LeafSize = 64; s.MaxChildren = 1024 }); err == nil {
		t.Fatal("record cap ignored")
	}
}

func TestUnevenTree(t *testing.T) {
	for _, count := range []int{0, 1, 17, 1024} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			j, err := planScores(t, count, func(s *ir.Tree) { s.Fanout = 4; s.LeafSize = 4; s.Concurrency = 3; s.MaxChildren = 341 })
			if err != nil {
				t.Fatal(err)
			}
			v, rows, cause, err := Simulate(t.Context(), j, nil)
			if err != nil || cause != "" {
				t.Fatalf("%v %s", err, cause)
			}
			total, offset := 0, 0
			for _, r := range rows {
				if r.Role != "map" {
					continue
				}
				if r.Start != offset || r.Count > 4 {
					t.Fatal(r)
				}
				offset += r.Count
			}
			for i := range count {
				total += i % 5
			}
			got := v.Data["value"].(map[string]any)
			if offset != count || fmt.Sprint(got["total"]) != fmt.Sprint(total) || fmt.Sprint(got["count"]) != fmt.Sprint(count) {
				t.Fatalf("offset %d, result %v", offset, v)
			}
			if count == 1024 && len(rows) != 341 {
				t.Fatal(len(rows))
			}
		})
	}
}

func TestPartitionFaults(t *testing.T) {
	j, err := planScores(t, 17, nil)
	if err != nil {
		t.Fatal(err)
	}
	leaf := "0.1.1.1"
	if _, _, _, err := Simulate(t.Context(), j, &Fault{Path: "0.8", Kind: "fail"}); err == nil {
		t.Fatal("unreachable fault accepted")
	}
	for kind, key := range map[string]string{"fail": "failed", "primary": "recovered"} {
		v, _, cause, err := Simulate(t.Context(), j, &Fault{Path: leaf, Kind: kind})
		if err != nil || cause != "" || !slices.Equal(v.Data[key].([]int), []int{14, 15, 16}) {
			t.Fatal(v, cause, err)
		}
	}
	for _, path := range []string{"0.1", "0", leaf} {
		if path == leaf {
			j.Spec.Tree.Partial = false
		}
		_, rows, cause, err := Simulate(t.Context(), j, &Fault{Path: path, Kind: "fail"})
		if err != nil || cause == "" || rows[0].Status != "failed" {
			t.Fatal(path, cause, err)
		}
	}
}
