package ir

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

type slot struct {
	step  int
	value any
}
type State struct {
	scope, next   string
	root, input   Value
	offset, steps int
	visits        map[string]int
	history       map[string]slot
}
type Call struct {
	selected []int
	Exit     string `json:"exit,omitempty"`
	engine.Invocation
	Token                         string
	Kind, Activity, Code, Returns string
	Contract                      Contract `json:"-"`
	Until                         int64
	Timeout                       int `json:"timeoutSeconds,omitempty"`
}
type Transition struct {
	Route   string         `json:"route,omitempty"`
	Sources map[string]int `json:"sources,omitempty"`
	Next    string         `json:"next,omitempty"`
}

func (p *Program) Start(input Value, scope string, offset int) (*State, error) {
	ts := p.graph.Types
	root, err := ts.snapshot(p.graph.Input, input)
	if err != nil {
		return nil, err
	}
	s := &State{scope: scope, root: root, next: p.entry.to, offset: offset, visits: map[string]int{}, history: map[string]slot{}}
	s.input, err = p.send(p.entry, p.frame(s))
	if err != nil {
		return nil, err
	}
	return s, nil
}
func (s *State) Done() bool { return s.next == "" }
func (p *Program) frame(s *State) frame {
	return frame{map[string]any{"root": p.graph.Types.unpack(p.graph.Input, s.root)}, s.history, map[string]int{}, s.offset + s.steps + 1, nil}
}
func (p *Program) send(e edge, f frame) (Value, error) {
	ts := p.graph.Types
	x, err := e.send(f)
	if err != nil {
		return Value{}, fmt.Errorf("%s: %w", e.path, err)
	}
	target := p.nodes[e.to].Input
	if err := ts.check(target, x); err != nil {
		return Value{}, fmt.Errorf("%s: %w", e.path, err)
	}
	return ts.wrap(target, x), nil
}

func (p *Program) Current(s *State) (Call, error) {
	return p.current(s, true)
}

func (p *Program) current(s *State, dispatch bool) (Call, error) {
	n := p.nodes[s.next]
	if n == nil {
		return Call{}, fmt.Errorf("pass ended")
	}
	if s.steps >= p.graph.Budget {
		return Call{}, fmt.Errorf("budget exhausted at %s", s.next)
	}
	step := s.offset + s.steps + 1
	visit := s.visits[n.ID] + 1
	exhausted := n.MaxVisits > 0 && visit > n.MaxVisits
	if exhausted {
		visit--
	}
	input, err := p.graph.Types.snapshot(n.Input, s.input)
	if err != nil {
		return Call{}, err
	}
	c := Call{Invocation: engine.Invocation{Step: step, ID: n.ID, Visit: visit, Exhausted: exhausted, Input: input}, Token: fmt.Sprintf("%s/%d", s.scope, step), Kind: n.Kind, Activity: n.Activity, Code: n.Code, Returns: string(n.result), Contract: n.contract, Timeout: n.Timeout}
	c.Exit = n.Exit
	if dispatch && n.parallel() {
		f := p.frame(s)
		f.vars["input"] = p.graph.Types.unpack(n.Input, input)
		f.vars["visits"] = int64(c.Visit)
		c.selected, _, err = n.choose(f, Value{}, p.graph.Types)
		if err != nil {
			return Call{}, err
		}

	}
	if n.Kind == "wait" {
		c.Until, _ = input.Data[n.Until].(json.Number).Int64()
	}
	return c, nil
}

// Complete validates the selected edge and successor before publishing any
// history. An activity's final failure may use a separate typed input route.
func (p *Program) Complete(s *State, token string, out Value, failed bool) (Transition, error) {
	return p.Step(s, token, out, failed, nil)
}

func (p *Program) Step(s *State, token string, out Value, failed bool, debug *Inspection) (Transition, error) {
	return p.StepExit(s, token, out, failed, "", debug)
}

// StepExit consumes a scoped child's control outcome at the parent boundary.
// The same budget, accumulator validation and bindings apply on both routes.
func (p *Program) StepExit(s *State, token string, out Value, failed bool, exit string, debug *Inspection) (Transition, error) {
	c, err := p.current(s, false)
	if err != nil {
		return Transition{}, err
	}
	if token != c.Token {
		return Transition{}, fmt.Errorf("stale completion %s", token)
	}
	n := p.nodes[c.ID]
	if exit != "" && (failed || c.Exhausted || n.Kind != "loop" || !slices.ContainsFunc(n.Body.Nodes, func(child Node) bool { return child.Exit == exit })) {
		return Transition{}, fmt.Errorf("invalid loop exit %q", exit)
	}

	ts := p.graph.Types
	f := p.frame(s)
	if debug != nil {
		debug.Exit = exit
		debug.Bindings = map[string]any{}
		f.debug = debug
	}
	f.vars["input"] = ts.unpack(n.Input, s.input)
	f.vars["visits"] = int64(c.Visit)
	var selected edge
	var result Value
	switch {
	case c.Exhausted:
		if n.Exhausted == nil {
			return Transition{}, fmt.Errorf("%s exhausted", n.ID)
		}
		f.vars["limit"] = map[string]any{"node": n.ID, "visits": json.Number(strconv.Itoa(c.Visit)), "maxVisits": json.Number(strconv.Itoa(n.MaxVisits)), "attempted": ts.unpack(n.Input, s.input)}
		selected = n.limit
	case failed:
		if n.Failure == nil {
			return Transition{}, fmt.Errorf("%s failed", n.ID)
		}
		selected = n.failure
	default:
		if n.Returns == "" && n.Kind != "activity" {
			out = s.input
		}
		result, err = ts.snapshot(n.result, out)
		if err != nil {
			return Transition{}, fmt.Errorf("%s: %w", n.ID, err)
		}
		f.vars["out"] = ts.unpack(n.result, result)
		switch {
		case n.parallel():
			selected = n.join
			matches, reasons, err := n.choose(f, Value{}, ts)
			if err != nil {
				return Transition{}, err
			}
			if err = n.checkSelection(ts, result, matches); err != nil {
				return Transition{}, err
			}
			if debug != nil {
				debug.Decisions = reasons
			}
		case exit != "":
			if exit == "break" {
				selected = n.choices[1]
			} else {
				selected = n.choices[0]
			}
		case len(n.choices) > 0:
			matches, reasons, err := n.choose(f, result, ts)
			if err != nil {
				return Transition{}, err
			}
			if len(matches) != 1 {
				return Transition{}, fmt.Errorf("%s: no matching route", n.ID)
			}
			if debug != nil && len(n.choices) > 1 {
				debug.Decisions = reasons
			}
			selected = n.choices[matches[0]]
			if selected.variant != "" {
				f.vars["out"] = result.Data
			}
		}
	}
	next := result
	if selected.to != "" {
		next, err = p.send(selected, f)
		if err != nil {
			return Transition{}, err
		}
	}
	if !c.Exhausted {
		s.visits[n.ID] = c.Visit
		if !failed && p.keep[n.ID] {
			s.history[n.ID] = slot{c.Step, ts.unpack(n.result, result)}
		}
	}
	if debug != nil && selected.to != "" {
		debug.Sent = &next
	}
	s.next, s.input = selected.to, next
	s.steps++
	return Transition{selected.path, f.sources, selected.to}, nil
}

func (p *Program) EntryActivity() string { return p.nodes[p.entry.to].Activity }
func (p *Program) Name() string          { return p.graph.Name }

// Fork copies only mutable accounting. Values and slots are frozen at ingress.
func (s *State) Fork() *State {
	other := *s
	other.visits = maps.Clone(s.visits)
	other.history = maps.Clone(s.history)
	return &other
}

// MarshalJSON gives the explorer a lossless state key. History needs both
// the producer step and value, since a later binding can inspect either.
func (s State) MarshalJSON() ([]byte, error) {
	history := map[string]any{}
	for id, slot := range s.history {
		history[id] = []any{slot.step, slot.value}
	}
	return json.Marshal([]any{s.scope, s.next, s.offset, s.steps, s.visits, s.input, s.root, history})
}
