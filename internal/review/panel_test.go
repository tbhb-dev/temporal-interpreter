package review

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

func testPanel(t *testing.T, policy string, decisions ...string) (Record, ir.Value) {
	t.Helper()
	r, err := New(ir.Value{Tag: "PanelSubject", Data: map[string]any{"subject": "inspect", "maker": "builder", "version": 7, "policy": policy}}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	r.Votes = map[string]Reply{}
	ballot := ir.Value{Tag: "Ballot", Data: map[string]any{}}
	for i, seat := range seats {
		vote := Reply{Verdict: decisions[i], Note: seat + " evidence"}
		r.Votes[seat] = vote
		ballot.Data[seat] = vote.value().Data
	}
	return r, ballot
}

func TestPanelDecisions(t *testing.T) {
	for _, policy := range []string{"unanimous", "majority"} {
		for mask := 0; mask < 8; mask++ {
			decisions := []string{"changes", "changes", "changes"}
			approvals := 0
			for i := range decisions {
				if mask&(1<<i) != 0 {
					approvals++
					decisions[i] = "approve"
				}
			}
			r, ballot := testPanel(t, policy, decisions...)
			if err := r.Tally(ballot); err != nil {
				t.Fatal(err)
			}
			if policy == "unanimous" && mask != 0 && mask != 7 {
				if r.Stage != "Asking" || r.Counted || r.Verdict != "" {
					t.Fatal(r)
				}
				for _, seat := range seats {
					if !strings.Contains(r.questionText(), seat+" evidence") {
						t.Fatal("lost evidence")
					}
				}
				if err := r.Answer("approve", false); err != nil || !r.Counted || r.Reviewer != "operator" || len(r.Votes) != 3 {
					t.Fatal(r, err)
				}
			} else if r.Stage != "Finished" || !r.Counted || (r.Verdict == "approve") != (approvals >= 2) {
				t.Fatal(r)
			}
			if err := r.Tally(ballot); err == nil {
				t.Fatal("second tally")
			}
		}
	}
}
func TestPanelEligibility(t *testing.T) {
	r, v := testPanel(t, "majority", "approve", "approve", "unavailable")
	if err := r.Tally(v); err != nil || r.Counted || r.Stage != "Asking" {
		t.Fatal(r, err)
	}
	r, v = testPanel(t, "majority", "approve", "approve", "changes")
	r.Input.Maker = "claude-acp"
	if r.eligible("claude") {
		t.Fatal("maker dispatched")
	}
	if err := r.Tally(v); err != nil || r.Counted || r.Stage != "Asking" {
		t.Fatal(r, err)
	}
	r, v = testPanel(t, "unanimous", "approve", "approve", "approve")
	v.Data["agy"] = Reply{Verdict: "approve", Note: "edited note"}.value().Data
	if err := r.Tally(v); err == nil || r.Counted {
		t.Fatal("forged vote accepted")
	}
	v.Data["agy"] = r.Votes["agy"].value().Data
	if err := r.Advance(8); err != nil {
		t.Fatal(err)
	}
	if err := r.Tally(v); err == nil || r.Counted {
		t.Fatal("retired panel counted")
	}
}

func TestPanelRequiresNamedVotes(t *testing.T) {
	raw, err := os.ReadFile("../../examples/panel.json")
	if err != nil {
		t.Fatal(err)
	}
	var graph ir.Graph
	if err = ir.Decode(raw, &graph); err != nil {
		t.Fatal(err)
	}
	for i := range graph.Nodes {
		n := &graph.Nodes[i]
		if n.ID == "claude" {
			n.Activity = ""
			n.Kind = "script"
			n.Returns = "Vote"
			n.Code = "def run(tag,data):\n  return {'verdict':'approve','note':'skip'}"
		}
	}
	altered, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ir.Compile(altered, Registry()); err == nil || !strings.Contains(err.Error(), "fork activity") {
		t.Fatal("expected mixed branch rejection", err)
	}
}

func TestPanelKeepsLaunchOffWire(t *testing.T) {
	r, ballot := testPanel(t, "unanimous", "approve", "approve", "approve")
	seat := r.Votes["agy"]
	seat.AgentRun = "host"
	r.Votes["agy"] = seat
	if err := r.Tally(ballot); err != nil || r.Votes["agy"].AgentRun != "host" {
		t.Fatal(err)
	}
	r, ballot = testPanel(t, "unanimous", "approve", "approve", "approve")
	ballot.Data["agy"].(map[string]any)["agentRun"] = "forged"
	if err := r.Tally(ballot); err == nil {
		t.Fatal("accepted graph-supplied identity")
	}
}
