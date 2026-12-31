package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"maps"
	"slices"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

type passCase struct {
	Prefix   []int               `json:"prefix,omitempty"`
	Inject   map[int]injection   `json:"inject,omitempty"`
	Limit    int                 `json:"limit,omitempty"`
	Path     []int               `json:"path,omitempty"`
	Simulate bool                `json:"simulate,omitempty"`
	Expect   []string            `json:"expect,omitempty"`
	Forbid   []string            `json:"forbid,omitempty"`
	Prior    string              `json:"prior,omitempty"`
	Wakes    [][]question.Event  `json:"wakes,omitempty"`
	Effects  map[string][]effect `json:"effects,omitempty"`
}
type injection struct {
	Fault     *hierarchy.Fault `json:"fault,omitempty"`
	Interrupt string           `json:"interrupt,omitempty"`
	After     int64            `json:"after,omitempty"`
	Version   int              `json:"version,omitempty"`
	Signal    string           `json:"signal,omitempty"`
	Cancel    bool             `json:"cancel,omitempty"`
	Fail      bool             `json:"fail,omitempty"`
	Command   *question.Event  `json:"command,omitempty"`
}
type effect struct {
	Fault *hierarchy.Fault `json:"fault,omitempty"`
	// A recorded child boundary can be replayed without fabricating the
	// child's internal fixtures. StepExit checks both the value and exit.
	ChildExit *string             `json:"childExit,omitempty"`
	Body      map[string]ir.Value `json:"body,omitempty"`
	Fetch     string              `json:"fetch,omitempty"`
	Passed    *bool               `json:"passed,omitempty"`
	Reply     *review.Reply       `json:"reply,omitempty"`
	Version   int                 `json:"version,omitempty"`
	Signal    string              `json:"signal,omitempty"`
	Winner    string              `json:"winner,omitempty"`
	Visit     int                 `json:"visit,omitempty"`
	Output    *ir.Value           `json:"output,omitempty"`
	Branches  map[string]ir.Value `json:"branches,omitempty"`
	Fail      bool                `json:"fail,omitempty"`
	Reject    bool                `json:"reject,omitempty"`
}
type passWorld struct {
	State    *ir.State
	Review   review.Record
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
	p, err := ir.Compile(r.Definition, review.Registry())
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
	if len(s.Prefix) > 0 && !s.Simulate {
		return Report{}, fmt.Errorf("prefix requires simulation")
	}
	if model != nil && (s.Simulate || s.Path != nil) {
		return Report{}, fmt.Errorf("generation needs a full exploration")
	}
	kinds := map[string]string{}
	nodes := map[string]ir.Node{}
	for _, n := range g.Nodes {
		kinds[n.ID] = n.Kind
		nodes[n.ID] = n
		switch n.Kind {
		case "call", "mapreduce", "script", "fork", "approval", "wait", "join", "branch", "end", "activity", "stage", "loop", "try", "foreach", "race", "select":
		default:
			return Report{Status: "incomplete", Incomplete: "no verification semantics for " + n.Kind}, nil
		}
	}
	for _, id := range s.Expect {
		if kinds[id] != "end" && id != "@waiting" && id != "@rejected" && id != "@canceled" && id != "@failed" {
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
		if !slices.Contains([]string{"call", "mapreduce", "activity", "script", "fork", "approval", "stage", "loop", "try", "foreach", "race", "select"}, k) || len(alts) == 0 || len(alts) > 64 {
			return Report{}, fmt.Errorf("invalid effect contract at %s", id)
		}
		for _, o := range alts {
			if k == "race" && o.Winner != "" && !slices.ContainsFunc(nodes[id].Routes, func(r ir.Route) bool { return r.To == o.Winner }) {
				return Report{}, fmt.Errorf("unknown race branch %s", o.Winner)
			}
			for branch := range o.Branches {
				if !slices.ContainsFunc(nodes[id].Routes, func(r ir.Route) bool { return r.To == branch }) {
					return Report{}, fmt.Errorf("unknown branch %s", branch)
				}
			}
			if o.ChildExit != nil && (k != "loop" || o.Output == nil || o.Body != nil || (!s.Simulate && s.Path == nil)) {
				return Report{}, fmt.Errorf("recorded child exit needs a loop output and simulation or replay")
			}
			if o.Fault != nil && k != "call" && k != "mapreduce" {
				return Report{}, fmt.Errorf("partition fault requires a child")
			}
			if !o.validFor(k) {
				return Report{}, fmt.Errorf("wrong effect for %s", id)
			}
		}
	}
	start, err := p.Start(r.Input, "offline", 0)
	if err != nil {
		return Report{}, err
	}
	initial := passWorld{State: start, Now: 1, Seen: map[string]question.Event{}}
	isReview := review.IsRead(p.EntryActivity())
	if isReview {
		initial.Review, err = review.New(r.Input, "fixture")
		if initial.Review.Factory != nil {
			initial.Review.Factory.References = p.FieldType("FactoryState", "patch") == "optional:artifact:string"
		}
		if err != nil {
			return Report{}, err
		}
	}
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
		var active []string
		if c.Kind == "fork" || c.Kind == "race" {
			calls, err := p.Branches(c)
			if err != nil {
				return err
			}
			for _, b := range calls {
				active = append(active, b.ID)
			}
			if len(active) == 0 {
				opts = []effect{{}}
			}
		}
		eligible := func(o effect) bool {
			return (o.Visit == 0 || o.Visit == c.Visit) && (o.Winner == "" || slices.Contains(active, o.Winner))
		}
		var wakes []question.Event
		if (c.Kind == "wait" || c.Kind == "end" && isQuestion) && w.Wake < len(s.Wakes) {
			wakes = s.Wakes[w.Wake]
			if len(wakes) == 0 || len(wakes) > 64 {
				return fmt.Errorf("invalid wake alternatives")
			}
			opts = make([]effect, len(wakes))
		}
		var choices []int
		for i, o := range opts {
			if eligible(o) {
				choices = append(choices, i)
			}
		}
		if c.Kind == "wait" && s.Inject[c.Step].After > 0 {
			wakes = []question.Event{{Kind: "wake"}}
			if w.Now+s.Inject[c.Step].After >= c.Until {
				wakes[0].Kind = "timer"
			}
			opts = []effect{{}}
			choices = []int{0}
		}
		matched := false
		for i, o := range opts {
			if !eligible(o) {
				continue
			}
			if c.Step <= len(s.Prefix) && s.Prefix[c.Step-1] != i {
				continue
			}
			matched = true
			next := w
			if w.Review.Factory != nil {
				factory := *w.Review.Factory
				factory.Rounds = slices.Clone(factory.Rounds)
				next.Review.Factory = &factory
			}
			next.State = w.State.Fork()
			inj := s.Inject[c.Step]
			if inj.Fault != nil && c.Kind != "call" && c.Kind != "mapreduce" {
				return fmt.Errorf("partition fault requires a child")
			}
			if inj.After < 0 || inj.After > 31536000 ||
				inj.Signal != "" && c.Kind != "select" ||
				inj.Command != nil && !isQuestion ||
				(inj.Version != 0 || o.Version != 0 || o.Reply != nil) && !isReview ||
				o.Reply != nil && c.Activity != "Judge" || o.Passed != nil && c.Activity != "TestPatch" ||
				o.Fetch != "" && c.Activity != "FetchIssue" {
				return fmt.Errorf("invalid injection or effect at %s", c.ID)
			}
			next.Now += inj.After
			f := Frame{Invocation: c.Invocation, Choice: i, Choices: choices, At: int(next.Now), Phase: "advanced"}
			if inj.Interrupt != "" {
				terminal, err := p.Interrupt(c, inj.Interrupt)
				if err != nil {
					return err
				}
				f.Phase = "interrupted"
				f.Events = []string{inj.Interrupt}
				f.Next = terminal.ID
				f.Output = &terminal.Input
				why := ""
				if slices.Contains(s.Forbid, terminal.ID) {
					why = "forbidden interrupt outcome " + terminal.ID
				}
				if !emit(next, f, terminal.ID, why) {
					break
				}
				continue
			}
			if inj.Cancel {
				f.Phase = "canceled"
				if !emit(next, f, "@canceled", "") {
					break
				}
				continue
			}
			if inj.Fail {
				o.Fail = true
			}
			if inj.Signal != "" {
				o.Signal = inj.Signal
			}
			if inj.Version != 0 {
				o.Version = inj.Version
			}
			superseded := false
			if o.Version != 0 {
				if err := next.Review.Advance(o.Version); err != nil {
					return err
				}
				f.Events = append(f.Events, fmt.Sprintf("new version %d", o.Version))
				superseded = c.Activity != "Judge" && !review.IsRead(c.Activity)
			}
			if inj.Command != nil {
				fresh, err := next.receive(*inj.Command, &f)
				if err != nil {
					return err
				}
				superseded = fresh && c.Activity != "ReadQuestion"
			}
			if superseded {
				next.State, err = p.Start(r.Input, "offline", c.Step)
				if err != nil {
					return err
				}
				f.Phase = "superseded"
				f.Next = g.Entry.To
				if !emit(next, f, "", "") {
					break
				}
				continue
			}
			end, why := "", ""
			out := c.Input
			if c.Exhausted {
				f.Phase = "exhausted"
			} else if slices.Contains(s.Forbid, c.ID) {
				why = "forbidden node " + c.ID
			} else if !o.Fail {
				if c.Kind == "call" || c.Kind == "mapreduce" {
					job, e := hierarchy.Plan(p, c, "offline")
					if e != nil {
						return e
					}
					if inj.Fault != nil {
						o.Fault = inj.Fault
					}
					var cause string
					out, f.Children, cause, err = hierarchy.Simulate(ctx, job, o.Fault)
					if err != nil {
						return err
					}
					if cause == "canceled" {
						end = "@canceled"
						f.Phase = "canceled"
					} else if cause != "" {
						o.Fail = true
						f.Events = append(f.Events, cause)
						if nodes[c.ID].Failure == nil {
							end = "@failed"
							f.Phase = "failed"
						}
					}
				} else {
					out, end, why, err = s.resolve(p, c, &next, &f, o, w.Now)
					if err != nil {
						return err
					}
				}
			}
			if end == "" && why == "" {
				tr, err := p.StepExit(next.State, c.Token, out, o.Fail, f.Exit, &f.Inspection)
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
						if isReview && c.Kind == "end" && (!next.Review.Final() || next.Review.Counted && next.Review.Current != next.Review.Input.Version) {
							why = "invalid review completion"
						}
						if isQuestion && c.Kind == "end" && !next.Question.Final() {
							why = "ended before resolution"
						}
						if len(wakes) > 0 && why == "" {
							e := wakes[i]
							if w.Wake < len(s.Wakes) {
								next.Wake++
							}
							if err := next.wake(p.EntryActivity(), c, e, &f); err != nil {
								return err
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

func (o effect) validFor(k string) bool {
	if o.Visit < 0 || o.Fail && (o.Output != nil || o.Reply != nil || o.Passed != nil || o.Fetch != "") {
		return false
	}
	if o.Output != nil && !slices.Contains([]string{"stage", "try", "loop", "foreach", "script", "race"}, k) {
		return false
	}
	if o.Fail && k != "activity" && k != "try" {
		return false
	}
	return (!o.Reject || k == "approval") &&
		(o.Branches == nil || k == "fork") &&
		(o.Body == nil || k == "loop" && o.Output == nil) &&
		(o.Signal == "" || k == "select") &&
		(o.Winner == "" || k == "race") &&
		((o.Fetch == "" && o.Passed == nil && o.Reply == nil && o.Version == 0) || k == "activity")
}

func (w *passWorld) receive(e question.Event, f *Frame) (bool, error) {
	if old, ok := w.Seen[e.ID]; ok {
		if old != e {
			return false, fmt.Errorf("delivery ID collision")
		}
		f.Events = append(f.Events, "duplicate")
		return false, nil
	}
	if err := w.Question.Receive(e); err != nil {
		return false, err
	}
	w.Seen = maps.Clone(w.Seen)
	w.Seen[e.ID] = e
	f.Events = append(f.Events, e.Kind)
	return true, nil
}

func (w *passWorld) wake(entry string, c ir.Call, e question.Event, f *Frame) error {
	switch {
	case e.Kind == "timer":
		if c.Kind != "wait" {
			return fmt.Errorf("timer after end")
		}
		w.Now = max(w.Now, c.Until)
	case e.Kind == "wake":
	case review.IsRead(entry) && (e.Kind == "answer" || e.Kind == "withdraw"):
		if err := w.Review.Answer(e.Text, e.Kind == "withdraw"); err != nil {
			return err
		}
	case entry == "ReadQuestion":
		_, err := w.receive(e, f)
		return err
	default:
		return fmt.Errorf("no event model for %s", e.Kind)
	}
	f.Events = append(f.Events, e.Kind)
	return nil
}

// Resolve one declared result without invoking a worker or external service.
// Domain violations produce a witness. Missing contracts stop exploration.
func (s passCase) resolve(p *ir.Program, c ir.Call, next *passWorld, f *Frame, o effect, start int64) (out ir.Value, end, why string, err error) {
	out = c.Input
	if c.Kind == "fork" || c.Kind == "race" {
		branches, err := p.Branches(c)
		if err != nil {
			return out, "", "", err
		}
		if len(branches) == 0 {
			out, err = p.EmptyParallel(c)
			return out, "", "", err
		}
		results := map[string]ir.Value{}
		for _, b := range branches {
			f.Branches = append(f.Branches, b.ID)
			if slices.Contains(s.Forbid, b.ID) {
				why = "forbidden branch " + b.ID
			}
			if c.Kind == "fork" {
				if v, ok := o.Branches[b.ID]; ok {
					results[b.ID] = v
				}
				f.Events = append(f.Events, "joined "+b.ID)
			}
		}
		if o.Branches != nil {
			o.Branches = results
		}
	}
	switch c.Kind {
	case "select":
		if o.Signal == "" || next.Now-start >= int64(c.Timeout) {
			o.Signal = "timeout"
		}
		if o.Signal == "timeout" {
			next.Now = start + int64(c.Timeout)
		}
		f.At = int(next.Now)
		f.Events = append(f.Events, o.Signal)
		out, err = p.Selection(c, o.Signal)
		if err != nil {
			return out, "", "", err
		}
	case "race":
		if o.Output == nil || o.Winner == "" {
			return out, "", "", fmt.Errorf("missing winner at %s", c.ID)
		}
		group, err := p.Group(c)
		if err != nil {
			return out, "", "", err
		}
		v, won, err := group.Complete(o.Winner, *o.Output, false)
		if err != nil || !won {
			return out, "", "", fmt.Errorf("invalid winning result for %s", o.Winner)
		}
		f.Winner = o.Winner

		out = v
	case "script", "stage", "foreach", "loop", "try":
		if c.Kind == "loop" {
			sub, _ := p.Body(c.ID)
			if o.ChildExit != nil {
				f.Exit = *o.ChildExit
				f.Events = append(f.Events, "Recorded child result")
			} else if o.Body != nil || sub.HasExits() {
				out, err = simulateBody(sub, c.Input, o.Body, f)
				return out, "", "", err
			}
		}
		if o.Output == nil {
			return out, "", "", fmt.Errorf("missing output for %s visit %d", c.ID, c.Visit)
		}
		out = *o.Output
		if c.Kind == "foreach" {
			inputs, _, err := p.Items(c)
			if err != nil {
				return out, "", "", err
			}
			items, ok := out.Data["items"].([]any)
			if !ok || len(inputs) != len(items) {
				return out, "", "", fmt.Errorf("wrong foreach result length")
			}
		}
	case "fork":
		if o.Branches == nil {
			return out, "", "", fmt.Errorf("missing branch outputs for %s", c.ID)
		}
		out, err = p.Join(c, o.Branches)
		if err != nil {
			return out, "", "", err
		}
		if (p.EntryActivity() == "ReadPanel" || p.EntryActivity() == "ReadFactory") && out.Tag == "Ballot" {
			next.Review.Votes, err = review.Ballot(out)
			if err != nil {
				return out, "", "", err
			}
		}

	case "activity":
		if review.IsRead(p.EntryActivity()) {
			var reply review.Reply
			if c.Activity == "Judge" {
				if o.Reply == nil {
					return out, "", "", fmt.Errorf("missing review reply")
				}
				reply = *o.Reply
			}
			switch c.Activity {
			case "TallyPanel", "DecidePatch":
				err = next.Review.Tally(c.Input)
			case "FetchIssue":
				ev := review.Evidence{Title: "Simulated issue", Attempts: 1}
				var cause error
				switch o.Fetch {
				case "":
				case "recovered":
					ev.Attempts = review.IssueAttempts
				case "exhausted":
					ev.Attempts = review.IssueAttempts
					cause = fmt.Errorf("temporary issue read failure")
				case "denied":
					cause = fmt.Errorf("issue broker HTTP 403")
				default:
					return out, "", "", fmt.Errorf("unknown fetch outcome %q", o.Fetch)
				}
				err = next.Review.ApplyPatch(c.Activity, ev, cause)
			case "BuildPatch", "FixPatch", "TestPatch":
				var ev review.Evidence
				if c.Activity == "TestPatch" {
					if o.Passed == nil {
						return out, "", "", fmt.Errorf("missing test outcome")
					}
					ev.Digest, _ = c.Input.Data["digest"].(string)
					ev.Passed, ev.Tests = *o.Passed, "Simulated acceptance checks"
				} else {
					ev.Source, ev.Patch, ev.Digest = "module", "diff", fmt.Sprintf("candidate-%d", c.Step)
					if next.Review.Factory.References {
						ev.Patch = ev.Digest
						ev.Digest = review.EvidenceAddress("patch", ev.Patch).Digest
					}
				}
				err = next.Review.ApplyPatch(c.Activity, ev, nil)
			default:
				err = next.Review.Apply(c.Activity, reply, next.Now)
			}
			if err != nil {
				why = err.Error()
				err = nil
			}
			out = next.Review.Snapshot()
			break
		}
		if p.EntryActivity() != "ReadQuestion" {
			return out, "", "", fmt.Errorf("no activity model for %s", c.Activity)
		}
		if err := next.Question.Apply(c.Activity, next.Now, "prior", s.Prior); err != nil {
			why = err.Error()
		}
		out = next.Question.SnapshotAt(next.Now)
	case "approval":
		if o.Reject {
			end = "@rejected"
			f.Phase = "rejected"
		} else if s.Effects[c.ID] == nil {
			end = "@waiting"
			f.Phase = "waiting"
		}
	}
	return out, end, why, nil
}

// Resolve child routes with the same evaluator as Scoped. Fixtures supply
// script results, never a fabricated break or continue decision.
func simulateBody(p *ir.Program, input ir.Value, effects map[string]ir.Value, f *Frame) (ir.Value, error) {
	state, err := p.Start(input, "body", 0)
	if err != nil {
		return ir.Value{}, err
	}
	for {
		call, err := p.Current(state)
		if err != nil {
			return ir.Value{}, err
		}
		out := call.Input
		if call.Kind == "script" && !call.Exhausted {
			v, ok := effects[call.ID]
			if !ok {
				return ir.Value{}, fmt.Errorf("missing loop body output for %s", call.ID)
			}
			out = v
		}
		f.Events = append(f.Events, "body "+call.ID)
		if _, err = p.Step(state, call.Token, out, false, &f.Inspection); err != nil {
			return ir.Value{}, err
		}
		if state.Done() {
			f.Exit = call.Exit
			return out, nil
		}
	}
}
