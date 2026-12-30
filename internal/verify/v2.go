package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

type passCase struct {
	Limit    int                 `json:"limit,omitempty"`
	Path     []int               `json:"path,omitempty"`
	Simulate bool                `json:"simulate,omitempty"`
	Expect   []string            `json:"expect,omitempty"`
	Forbid   []string            `json:"forbid,omitempty"`
	Prior    string              `json:"prior,omitempty"`
	Wakes    [][]question.Event  `json:"wakes,omitempty"`
	Effects  map[string][]effect `json:"effects,omitempty"`
}
type effect struct {
	Visit    int                 `json:"visit,omitempty"`
	Output   *ir.Value           `json:"output,omitempty"`
	Branches map[string]ir.Value `json:"branches,omitempty"`
	Fail     bool                `json:"fail,omitempty"`
	Reject   bool                `json:"reject,omitempty"`
}
type passWorld struct {
	State    *ir.State
	Question question.Record
	Seen     map[string]question.Event
	Wake     int
	Now      int64
}

// Decode the version before decoding the graph. No v2 coercion on v1.
func CheckJSON(ctx context.Context, raw []byte, model *Model) (Report, error) {
	var header struct{ Definition struct{ Version int } }
	if err := json.Unmarshal(raw, &header); err != nil {
		return Report{}, err
	}
	if header.Definition.Version != 2 {
		if model != nil {
			return Report{}, fmt.Errorf("generation requires v2")
		}
		var r Request
		if err := engine.Decode(raw, &r); err != nil {
			return Report{}, err
		}
		return Run(ctx, r)
	}
	var r struct {
		Definition json.RawMessage
		Input      ir.Value
		Scenario   passCase
	}
	if err := ir.Decode(raw, &r); err != nil {
		return Report{}, err
	}
	p, err := ir.Compile(r.Definition, question.Registry())
	if err != nil {
		return Report{}, err
	}
	var g ir.Graph
	if err = ir.Decode(r.Definition, &g); err != nil {
		return Report{}, err
	}
	s := r.Scenario
	if s.Limit == 0 {
		s.Limit = 4096
	}
	if s.Limit < 1 || s.Limit > 20000 || s.Path != nil && s.Simulate {
		return Report{}, fmt.Errorf("invalid limit or replay options")
	}
	if model != nil && (s.Simulate || s.Path != nil) {
		return Report{}, fmt.Errorf("generation needs a full exploration")
	}
	kinds := map[string]string{}
	for _, n := range g.Nodes {
		kinds[n.ID] = n.Kind
		switch n.Kind {
		case "script", "fork", "approval", "wait", "join", "branch", "end", "activity":
		default:
			return Report{Status: "incomplete", Incomplete: "no verification semantics for " + n.Kind}, nil
		}
	}
	for _, id := range s.Expect {
		if kinds[id] != "end" && id != "@waiting" && id != "@rejected" {
			return Report{}, fmt.Errorf("unknown outcome %q", id)
		}
	}
	for _, id := range s.Forbid {
		if kinds[id] == "" {
			return Report{}, fmt.Errorf("unknown forbidden node %s", id)
		}
	}
	for id, alts := range s.Effects {
		k := kinds[id]
		if !slices.Contains([]string{"activity", "script", "fork", "approval"}, k) || len(alts) == 0 || len(alts) > 64 {
			return Report{}, fmt.Errorf("invalid effect contract at %s", id)
		}
		for _, o := range alts {
			if o.Visit < 0 || o.Reject && k != "approval" || o.Fail && k != "activity" || o.Branches != nil && k != "fork" || o.Output != nil && k != "script" {
				return Report{}, fmt.Errorf("wrong effect for %s", id)
			}
		}
	}
	start, err := p.Start(r.Input, "offline", 0)
	if err != nil {
		return Report{}, err
	}
	initial := passWorld{State: start, Now: 1, Seen: map[string]question.Event{}}
	isQuestion := p.EntryActivity() == "ReadQuestion"
	if isQuestion {
		initial.Question, err = question.New(r.Input)
		if err != nil {
			return Report{}, err
		}
	}
	expand := func(w passWorld, emit func(passWorld, Frame, string, string) bool) error {
		c, err := p.Current(w.State)
		if err != nil {
			emit(w, Frame{Phase: "failed"}, "@error", err.Error())
			return nil
		}
		opts := s.Effects[c.ID]
		if opts == nil || c.Exhausted {
			opts = []effect{{}}
		}
		var wakes []question.Event
		if (c.Kind == "wait" || c.Kind == "end" && isQuestion) && w.Wake < len(s.Wakes) {
			wakes = s.Wakes[w.Wake]
			if len(wakes) == 0 || len(wakes) > 64 {
				return fmt.Errorf("invalid wake alternatives")
			}
			opts = make([]effect, len(wakes))
		}
		matched := false
		for i, o := range opts {
			if o.Visit != 0 && o.Visit != c.Visit {
				continue
			}
			matched = true
			next := w
			next.State = w.State.Fork()
			f := Frame{Invocation: c.Invocation, Choice: i, At: int(w.Now), Phase: "advanced"}
			end, why := "", ""
			out := c.Input
			if c.Exhausted {
				f.Phase = "exhausted"
			} else if slices.Contains(s.Forbid, c.ID) {
				why = "forbidden node " + c.ID
			} else if !o.Fail {
				switch c.Kind {
				case "script":
					if o.Output == nil {
						return fmt.Errorf("missing output for %s visit %d", c.ID, c.Visit)
					}
					out = *o.Output
				case "fork":
					if o.Branches == nil {
						return fmt.Errorf("missing branch outputs for %s", c.ID)
					}
					out, err = p.Join(c, o.Branches)
					if err != nil {
						return err
					}
					for _, name := range slices.Sorted(maps.Keys(o.Branches)) {
						f.Branches = append(f.Branches, name)
						f.Events = append(f.Events, "joined "+name)
						if slices.Contains(s.Forbid, name) {
							why = "forbidden branch " + name
						}
					}
				case "activity":
					if !isQuestion {
						return fmt.Errorf("no activity model for %s", c.Activity)
					}
					if err := next.Question.Apply(c.Activity, w.Now, "prior", s.Prior); err != nil {
						why = err.Error()
					}
					out = next.Question.SnapshotAt(w.Now)
				case "approval":
					if o.Reject {
						end = "@rejected"
						f.Phase = "rejected"
					} else if s.Effects[c.ID] == nil {
						end = "@waiting"
						f.Phase = "waiting"
					}
				}
			}
			if end == "" && why == "" {
				tr, err := p.Complete(next.State, c.Token, out, o.Fail)
				if err != nil {
					why = err.Error()
				} else {
					f.Next = tr.Next
					f.Sources = tr.Sources
					f.Route = tr.Route
					if !o.Fail {
						f.Output = &out
					}
					if next.State.Done() {
						end = c.ID
						f.Phase = "completed"
						if c.Kind == "wait" {
							end = "@waiting"
							f.Phase = "sleeping"
						}
						if isQuestion && c.Kind == "end" && !next.Question.Final() {
							why = "ended before resolution"
						}
						if len(wakes) > 0 {
							e := wakes[i]
							next.Wake++
							f.Events = append(f.Events, e.Kind)
							if e.Kind == "timer" {
								if c.Kind != "wait" {
									return fmt.Errorf("timer after end")
								}
								next.Now = max(w.Now, c.Until)
							} else if e.Kind != "wake" {
								if !isQuestion {
									return fmt.Errorf("no event model for %s", e.Kind)
								}
								if old, ok := w.Seen[e.ID]; ok {
									if old != e {
										return fmt.Errorf("delivery ID collision")
									}
									f.Events = append(f.Events, "duplicate")
								} else {
									next.Seen = maps.Clone(w.Seen)
									next.Seen[e.ID] = e
									if err := next.Question.Receive(e); err != nil {
										return err
									}
								}
							}
							next.State, err = p.Start(r.Input, "offline", c.Step)
							if err != nil {
								return err
							}
							f.Phase = "resumed"
							f.Next = g.Entry.To
							end = ""
						}
					}
				}
			}
			if why != "" {
				end = "@unsafe"
				f.Phase = "unsafe"
			}
			if !emit(next, f, end, why) {
				break
			}
		}
		if !matched {
			return fmt.Errorf("no contract for %s visit %d", c.ID, c.Visit)
		}
		return nil
	}
	return explore(ctx, Scenario{Limit: s.Limit, Simulate: s.Simulate, Path: s.Path, Expect: s.Expect, collect: model}, initial, expand)
}
