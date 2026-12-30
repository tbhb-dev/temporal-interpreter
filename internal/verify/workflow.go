package verify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

// Facts belong to the simulated environment, independent of the graph's data.
type Facts struct {
	Version  int  `json:"version"`
	Green    int  `json:"green"`
	Approval int  `json:"approval"`
	Denied   bool `json:"denied"`
}
type world struct {
	State     engine.State
	Facts     Facts
	Clock     int
	Delivered map[string]bool
}

// Deliver in virtual time, breaking ties by file order. A failure consumes
// an activity attempt, never a workflow visit. The result follows the tape.
func (w *world) deliver(events []Event, n engine.Node, f *Frame) string {
	events = slices.Clone(events)
	slices.SortStableFunc(events, func(a, b Event) int { return cmp.Compare(a.After, b.After) })
	start := w.Clock
	attempts := 3
	if n.Kind == "agent" {
		attempts = 1
	}
	approved := false
	for _, e := range events {
		w.Clock = start + e.After
		note := func(msg string) { f.Events = append(f.Events, fmt.Sprintf("%ds · %s %s", w.Clock, e.Kind, msg)) }
		if e.Lost {
			note("lost")
			continue
		}
		if e.ID != "" {
			if w.Delivered[e.ID] {
				note("duplicate " + e.ID)
				continue
			}
			w.Delivered[e.ID] = true
		}
		version := e.Version
		if version == 0 {
			version = w.Facts.Version
		}
		switch e.Kind {
		case "restart":
			// Restore into a fresh continuation, so no maps survive by alias.
			data, err := json.Marshal(w)
			if err != nil {
				panic(err)
			}
			var restored world
			if err := json.Unmarshal(data, &restored); err != nil {
				panic(err)
			}
			*w = restored
			note("restored")
		case "fail":
			attempts--
			note(fmt.Sprintf("· %d attempts left", attempts))
			if attempts == 0 {
				return "@failed"
			}
		case "cancel", "timeout":
			note("")
			if e.Kind == "cancel" {
				return "@canceled"
			}
			return "@timeout"
		case "deny", "allow":
			w.Facts.Denied = e.Kind == "deny"
			note("")
		case "push":
			if version > w.Facts.Version {
				w.Facts.Version = version
				note(fmt.Sprint(version))
			} else {
				note("stale")
			}
		case "green":
			if version == w.Facts.Version {
				w.Facts.Green = version
				note(fmt.Sprint(version))
			} else {
				note("stale")
			}
		case "withdraw":
			if version == w.Facts.Approval {
				w.Facts.Approval = 0
			}
			note(fmt.Sprint(version))
		case "approve", "reject":
			if approved || (e.Step != 0 && e.Step != f.Step) {
				note("ignored")
				continue
			}
			if e.Kind == "reject" {
				note("")
				return "@rejected"
			}
			approved = true
			w.Facts.Approval = version
			note(fmt.Sprint(version))
		}
	}
	if n.Kind == "approval" && !approved {
		return "@waiting"
	}
	if n.Kind == "policy" && w.Facts.Denied {
		return "@denied"
	}
	return ""
}

type workflow struct {
	program    *engine.Program
	scenario   Scenario
	assertions map[string]engine.Predicate
	sets       map[string]*cedar.PolicySet
}

func (m workflow) expand(w world, emit func(world, Frame, string, string) bool) error {
	call, n, err := m.program.Current(&w.State)
	if err != nil {
		emit(w, Frame{Invocation: engine.Invocation{ID: w.State.Next, Step: w.State.Steps + 1, Input: w.State.Input}, At: w.Clock, Phase: "failed"}, "@error", err.Error())
		return nil
	}
	alternatives := m.scenario.Effects[n.ID]
	if alternatives == nil || call.Exhausted {
		alternatives = []Outcome{{}}
	}
	matched := false
	for i, o := range alternatives {
		if o.Visit != 0 && o.Visit != call.Visit {
			continue
		}
		if m.scenario.Path != nil && m.scenario.Path[w.State.Steps] != i {
			continue
		}
		matched = true
		next := w
		next.State.Visits = maps.Clone(w.State.Visits)
		next.Delivered = maps.Clone(w.Delivered)
		f := Frame{Invocation: call, Choice: i}
		outcome, violation, err := m.advance(&next, n, o, &f)
		if err != nil {
			return err
		}
		facts := next.Facts
		f.Facts = &facts
		f.At = next.Clock
		if !emit(next, f, outcome, violation) {
			break
		}
	}
	if !matched {
		return fmt.Errorf("no contract for %s visit %d", call.ID, call.Visit)
	}
	return nil
}

func (m workflow) advance(w *world, n engine.Node, o Outcome, f *Frame) (outcome, violation string, err error) {
	out := f.Input
	f.Phase = "advanced"
	if f.Exhausted {
		f.Phase = "exhausted"
	} else {
		outcome = w.deliver(o.Events, n, f)
		if outcome != "" {
			f.Phase = outcome[1:]
			return outcome, "", nil
		}
		if n.Kind == "policy" {
			repo, _ := out.Data["repo"].(string)
			result, err := decision(m.sets[n.ID], repo)
			if err != nil {
				return "", "", err
			}
			f.Events = append(f.Events, "Cedar "+result+" · "+repo)
			if result == "deny" {
				f.Phase = "denied"
				return "@denied", "", nil
			}
		}
		violation = m.check(*w, *f)
		if violation != "" {
			f.Phase = "unsafe"
			return "@unsafe", violation, nil
		}
		switch n.Kind {
		case "script":
			if o.Copy {
				out = engine.Value{Tag: n.Returns, Data: maps.Clone(out.Data)}
				maps.Copy(out.Data, o.Set)
			} else if o.Output != nil {
				out = *o.Output
			} else {
				return "", "", fmt.Errorf("missing script output for %s", n.ID)
			}
		case "agent":
			if o.Research == nil {
				return "", "", fmt.Errorf("missing agent response for %s", n.ID)
			}
			out.Data = maps.Clone(out.Data)
			out.Data["research"] = *o.Research
		}
	}
	if err := m.program.Advance(&w.State, out); err != nil {
		f.Phase = "failed"
		return "@error", err.Error(), nil
	}
	f.Output = &out
	f.Next = w.State.Next
	if f.Next == "" {
		f.Phase = "completed"
		return n.ID, "", nil
	}
	return "", "", nil
}

func (m workflow) check(w world, f Frame) string {
	s := m.scenario
	if slices.Contains(s.Forbid, f.ID) {
		return "forbidden node " + f.ID
	}
	for _, pre := range s.Requires[f.ID] {
		if w.State.Visits[pre] == 0 {
			return f.ID + " reached without " + pre
		}
	}
	if slices.Contains(s.Fresh, f.ID) {
		a := w.Facts
		if a.Denied || a.Approval != a.Version || a.Green != a.Version {
			return f.ID + " requires current approval, green CI and permission"
		}
	}
	if pred := m.assertions[f.ID]; pred != nil {
		ok, err := pred(f.Input, f.Visit)
		if err != nil {
			return fmt.Sprintf("%s: %v", f.ID, err)
		}
		if !ok {
			return f.ID + " violates " + s.Assert[f.ID]
		}
	}
	return ""
}
