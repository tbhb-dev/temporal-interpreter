package verify

import (
	"fmt"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

type merge struct{ Plan, Approval, Check, Merged int }

// The forge observes a published check independently of the pull owner.
func mergeSteps(model string) func(merge, func(merge, Frame, string, string) bool) error {
	return func(m merge, emit func(merge, Frame, string, string) bool) error {
		add := func(choice int, id string, next merge) bool {
			end, why := "", ""
			if next.Merged != 0 {
				end = "merged"
				if next.Merged != next.Plan {
					why = fmt.Sprintf("forge merged under plan %d after edit to %d", next.Merged, next.Plan)
				}
			}
			f := Frame{Invocation: engine.Invocation{ID: id, Input: plan(m)}, Choice: choice, Phase: "advanced"}
			out := plan(next)
			f.Output = &out
			if why != "" {
				f.Phase = "unsafe"
			}
			return emit(next, f, end, why)
		}
		if m.Approval != m.Plan {
			n := m
			n.Approval = m.Plan
			if !add(0, "approve", n) {
				return nil
			}
		}
		if m.Approval == m.Plan && m.Check != m.Plan {
			n := m
			n.Check = m.Plan
			if !add(1, "publish", n) {
				return nil
			}
		}
		if m.Plan == 7 {
			n := m
			n.Plan = 8
			if !add(2, "edit", n) {
				return nil
			}
		}
		if m.Check != 0 && m.Check != m.Plan {
			n := m
			n.Check = 0
			if !add(3, "withdraw", n) {
				return nil
			}
		}
		if m.Check != 0 && (model == "withdrawal" || m.Check == m.Plan) {
			n := m
			n.Merged = m.Check
			add(4, "merge", n)
		}
		return nil
	}
}
func plan(m merge) engine.Value {
	return engine.Value{Tag: "Plan", Data: map[string]any{"plan": m.Plan, "approval": m.Approval, "check": m.Check, "merged": m.Merged}}
}
