package review

import (
	"errors"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

func loadedFactory(t *testing.T) Record {
	t.Helper()
	r, err := New(ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err = r.ApplyPatch("FetchIssue", Evidence{Title: "Issue", Body: "Requirements", Attempts: 2}, nil); err != nil {
		t.Fatal(err)
	}
	return r
}

func testedRound(t *testing.T, r *Record, op string) {
	t.Helper()
	if err := r.ApplyPatch(op, Evidence{Round: Round{Patch: "patch", Source: "code", Digest: op}}, nil); err != nil {
		t.Fatal(err)
	}
	if r.Votes != nil || r.Factory.Latest().Passed {
		t.Fatal("candidate inherited prior evidence")
	}
	if err := r.ApplyPatch("TestPatch", Evidence{Round: Round{Digest: op, Passed: true, Tests: "pass"}}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestFactoryIndependentVotes(t *testing.T) {
	for _, tc := range []struct{ codex, claude, agy, stage string }{
		{"changes", "approve", "approve", "Finished"},
		{"unavailable", "approve", "approve", "Finished"},
		{"approve", "changes", "approve", "Fixing"},
		{"approve", "approve", "changes", "Fixing"},
		{"approve", "unavailable", "approve", "Asking"},
	} {
		r := loadedFactory(t)
		testedRound(t, &r, "BuildPatch")
		panel, ballot := testPanel(t, "majority", tc.codex, tc.claude, tc.agy)
		r.Votes = panel.Votes
		if err := r.Tally(ballot); err != nil || r.Stage != tc.stage || r.Counted != (tc.stage == "Finished") {
			t.Fatal(tc, r, err)
		}
	}
}

func TestFactoryRepairBudget(t *testing.T) {
	r := loadedFactory(t)
	panel, ballot := testPanel(t, "majority", "approve", "changes", "approve")
	for _, op := range []string{"BuildPatch", "FixPatch"} {
		testedRound(t, &r, op)
		r.Votes = panel.Votes
		if err := r.Tally(ballot); err != nil || r.Stage != "Fixing" {
			t.Fatal(err, r)
		}
	}
	if r.CanRun("FixPatch") || r.CanRun("BuildPatch") || r.Factory.Rounds[0].Votes["claude"].Verdict != "changes" {
		t.Fatal("lost repair limit or feedback")
	}
	if err := r.Apply("AskFactory", Reply{}, 1); err != nil || !strings.Contains(r.questionText(), "claude evidence") {
		t.Fatal(err, r)
	}
	if err := r.Answer("approve", false); err != nil || r.Counted || !r.Final() {
		t.Fatal("operator bypassed review", err, r)
	}
}

func TestFactoryRejectsDetachedEvidence(t *testing.T) {
	r := loadedFactory(t)
	if err := r.ApplyPatch("BuildPatch", Evidence{Round: Round{Patch: "patch", Source: "code", Digest: "new"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyPatch("TestPatch", Evidence{Round: Round{Digest: "old", Tests: "pass", Passed: true}}, nil); err == nil || r.Factory.Latest().Passed {
		t.Fatal("stale tests counted")
	}
	if err := r.Advance(2); err != nil || r.CanRun("TestPatch") {
		t.Fatal("retired patch eligible", err)
	}
}

func TestFactoryBrokerFailureAsks(t *testing.T) {
	r, err := New(ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}, "factory-acp")
	if err != nil {
		t.Fatal(err)
	}
	if err = r.ApplyPatch("FetchIssue", Evidence{Attempts: 3}, errors.New("unavailable")); err != nil || r.Stage != "Asking" || r.Factory.FetchAttempts != 3 || r.CanRun("BuildPatch") {
		t.Fatal(err, r)
	}
	for op, attempts := range map[string]int{"FetchIssue": 1, "TestPatch": 1, "BuildPatch": 2, "FixPatch": 2, "ReviewPatch": 2, "PanelVote": 2} {
		if Registry().Activities[op].InfraAttempts != attempts {
			t.Fatalf("unexpected Temporal delivery limit for %s", op)
		}
	}
}
