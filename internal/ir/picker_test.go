package ir

import (
	"os"
	"slices"
	"testing"
)

func TestRouteBindingOptions(t *testing.T) {
	raw, err := os.ReadFile("../../examples/fix-loop.v2.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Compile(raw, Registry{})
	if err != nil {
		t.Fatal(err)
	}
	fields, err := p.BindingOptions("review", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(fields["change"].Choices, "out") || slices.Contains(fields["change"].Choices, "nodes.review.output") || !slices.Contains(fields["priorReviewed"].Choices, "nodes.review.previous.output") || slices.Contains(fields["comment"].Choices, "visits") {
		t.Fatalf("incorrect choices %#v / %#v / %#v", fields["change"], fields["priorReviewed"], fields["comment"])
	}
	if _, err = p.BindingOptions("missing", 1); err == nil {
		t.Fatal("unknown route")
	}
}
