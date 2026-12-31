package review

import (
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"testing"
)

func TestReviewerEligibility(t *testing.T) {
	for _, tc := range []struct{ maker, provider string }{
		{"codex", "codex-acp"}, {"Codex-ACP", "codex-acp"}, {"", "codex-acp"},
		{" Claude-ACP ", "claude-acp"}, {"AGY", "agy-acp"},
	} {
		r, err := New(ir.Value{Tag: "Subject", Data: map[string]any{"subject": "test", "version": 7, "maker": tc.maker}}, tc.provider)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Apply("ChooseReviewer", Reply{}, 1); err != nil || r.Stage != "Asking" {
			t.Fatal(r, err)
		}
		if err = r.Apply("Judge", Reply{Verdict: "approve"}, 2); err == nil || r.Counted {
			t.Fatal("ineligible reviewer")
		}
		if err = r.Answer("approve", false); err != nil || !r.Counted {
			t.Fatal(r, err)
		}
	}
}
func TestAdvanceDuringReview(t *testing.T) {
	for _, after := range []string{"ChooseReviewer", "Judge"} {
		r := Record{View: View{Current: 7, Stage: "Choosing"}, Input: Subject{Maker: "alice", Version: 7}, Provider: "fixture"}
		for _, op := range []string{"ChooseReviewer", "Judge"} {
			if err := r.Apply(op, Reply{Verdict: "changes"}, 1); err != nil {
				t.Fatal(err)
			}
			if op == after {
				if err := r.Advance(8); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := r.Apply("CheckVerdict", Reply{}, 1); err == nil || r.Counted || r.Verdict != "changes" || r.Stage != "Outdated" {
			t.Fatal(r)
		}
	}
}
