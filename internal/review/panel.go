package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

var seats = []string{"codex", "claude", "agy"}

func IsRead(op string) bool { return op == "ReadReview" || op == "ReadPanel" || op == "ReadFactory" }

func registerPanel(reg map[string]ir.Contract, base ir.Types) {
	types := maps.Clone(base)
	types["Policy"] = ir.Decl{Enum: []string{"unanimous", "majority"}}
	types["PanelSubject"] = ir.Decl{Record: ir.Fields{"subject": "string", "maker": "string", "version": "int", "policy": "Policy"}}
	types["Decision"] = ir.Decl{Enum: []string{"approve", "changes", "unavailable"}}
	types["Vote"] = ir.Decl{Record: ir.Fields{"verdict": "Decision", "note": "string"}}
	types["Ballot"] = ir.Decl{Record: ir.Fields{"codex": "Vote", "claude": "Vote", "agy": "Vote"}}
	registerFactory(reg, types)
	reg["ReadPanel"] = ir.Contract{Version: 1, Effect: ir.RecordEffect, Types: types, Input: "PanelSubject", Output: "Review", InfraAttempts: 3, TimeoutSeconds: 10}
	reg["PanelVote"] = ir.Contract{Version: 1, Effect: ir.AgentEffect, HeartbeatSeconds: 15, Types: types, Input: "Review", Output: "Vote", InfraAttempts: 2, TimeoutSeconds: 300, ForkResult: "Ballot"}
	reg["TallyPanel"] = ir.Contract{Version: 1, Effect: ir.RecordEffect, Types: types, Input: "Ballot", Output: "Review", InfraAttempts: 3, TimeoutSeconds: 10}
}

// The record owns provider selection. Graph edits cannot request a paid turn.
func (r Record) eligible(seat string) bool {
	return r.Policy != "" && slices.Contains(seats, seat) && r.independent(seat) && r.Current == r.Input.Version && r.Stage == "Judging"
}

func (v Reply) value() ir.Value {
	return ir.Value{Tag: "Vote", Data: map[string]any{"verdict": v.Verdict, "note": v.Note}}
}

func Ballot(v ir.Value) (map[string]Reply, error) {
	var votes map[string]Reply
	b, err := json.Marshal(v.Data)
	if err != nil {
		return nil, err
	}
	if err = ir.Decode(b, &votes); err != nil {
		return nil, err
	}
	return votes, nil
}

// Require a complete set of independent votes even for majority. The graph
// cannot replace evidence recorded by an activity with a fabricated ballot.
func (r *Record) Tally(v ir.Value) error {
	votes, err := Ballot(v)
	if err != nil {
		return err
	}
	if v.Tag != "Ballot" || r.Policy == "" || r.Stage != "Judging" || r.Input.Version != r.Current || len(votes) != len(seats) || !maps.EqualFunc(votes, r.Votes, func(wire, stored Reply) bool {
		return wire.AgentRun == "" && wire.Verdict == stored.Verdict && wire.Note == stored.Note
	}) {
		return fmt.Errorf("panel evidence mismatch")
	}
	if r.Factory != nil {
		return r.decidePatch()
	}
	approvals := 0
	complete := true
	for _, seat := range seats {
		vote, ok := votes[seat]
		if !ok || !r.eligible(seat) || !valid(vote.Verdict) {
			complete = false
		}
		if vote.Verdict == "approve" {
			approvals++
		}
	}
	r.Seq++
	if !complete || (r.Policy == "unanimous" && approvals != 0 && approvals != len(seats)) {
		r.Stage = "Asking"
		r.Reviewer = "operator"
		r.Note = "Panel split. Unanimity required."
		if !complete {
			r.Note = "Panel incomplete. Three independent votes required."
		}
		return nil
	}
	r.Stage = "Finished"
	r.Counted = true
	r.Verdict = "changes"
	if approvals >= 2 {
		r.Verdict = "approve"
	}
	r.Note = fmt.Sprintf("%d approve, %d request changes.", approvals, len(seats)-approvals)
	return nil
}

func (r Record) questionText() string {
	if r.Factory != nil {
		return r.factoryQuestion()
	}
	text := fmt.Sprintf("Review v%d. Reply approve or changes.", r.Input.Version)
	if r.Policy == "" {
		if r.PendingJudge != "" {
			return text + " " + r.Note
		}
		return text
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s Policy: %s.", text, r.Note, r.Policy)
	if r.Head != "" {
		fmt.Fprintf(&b, "\nCommit %s", r.Head)
	}
	for _, seat := range seats {
		v := r.Votes[seat]
		fmt.Fprintf(&b, "\n%s · %s — %s", seat, v.Verdict, v.Note)
	}
	return b.String()
}
