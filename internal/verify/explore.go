package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

func Run(ctx context.Context, r Request) (Report, error) {
	s := r.Scenario
	if s.Simulate && s.Path != nil {
		return Report{}, fmt.Errorf("choose simulate or path")
	}
	if s.Limit == 0 {
		s.Limit = 4096
	}
	if s.Limit < 1 || s.Limit > 20000 {
		return Report{}, fmt.Errorf("limit must be 1..20000")
	}
	if s.Model != "" {
		if s.Model != "atomic" && s.Model != "withdrawal" {
			return Report{}, fmt.Errorf("unknown model %q", s.Model)
		}
		if len(s.Effects)+len(s.Assert)+len(s.Requires)+len(s.Fresh)+len(s.Forbid)+len(s.Expect)+len(s.PolicyCases) > 0 {
			return Report{}, fmt.Errorf("merge models have fixed rules")
		}
		return explore(ctx, s, merge{Plan: 7}, mergeSteps(s.Model))
	}
	p, sets, err := Check(r.Definition)
	if err != nil {
		return Report{}, err
	}
	initial, err := p.Start(r.Input)
	if err != nil {
		return Report{}, err
	}
	predicates, err := s.validate(r.Definition, p)
	if err != nil {
		return Report{}, err
	}
	err = checkCases(sets, s.PolicyCases)
	if err != nil {
		return Report{}, err
	}
	m := workflow{p, s, predicates, sets}
	w := world{State: *initial, Facts: Facts{Version: 1}, Delivered: map[string]bool{}}
	report, err := explore(ctx, s, w, m.expand)
	report.Policies = len(sets)
	report.PolicyCases = len(s.PolicyCases)
	report.Warnings = Analyze(r.Definition, s.Requires)
	return report, err
}

// Retain only the first parent. Breadth first traversal yields a shortest
// witness by invocation count, regardless of elapsed virtual time.
type path struct {
	prior *path
	frame Frame
	depth int
}

func (p *path) trace() []Frame {
	var frames []Frame
	for ; p != nil; p = p.prior {
		frames = append(frames, p.frame)
	}
	slices.Reverse(frames)
	return frames
}

func explore[T any](ctx context.Context, s Scenario, initial T, expand func(T, func(T, Frame, string, string) bool) error) (Report, error) {
	type entry struct {
		state T
		id    int
		via   *path
	}
	queue := []entry{{state: initial, id: 1}}
	// Include terminal identity. Two histories can end at different nodes
	// even when the environment and the interpreter's final value coincide.
	key := func(state T, end, violation string) string {
		b, err := json.Marshal([]any{state, end, violation})
		if err != nil {
			panic(err)
		}
		return string(b)
	}
	seen := map[string]int{key(initial, "", ""): 1}
	covered := map[string]bool{}
	report := Report{Limit: s.Limit, Outcomes: map[string]int{}}
	var sample, bad *path
	size := 0
	for len(queue) > 0 && report.Incomplete == "" {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		current := queue[0]
		queue = queue[1:]
		depth := 0
		if current.via != nil {
			depth = current.via.depth
		}
		if s.Path != nil && depth >= len(s.Path) {
			return Report{}, fmt.Errorf("replay stops before terminal at step %d", depth+1)
		}
		selected := false
		err := expand(current.state, func(next T, f Frame, end, why string) bool {
			if s.Path != nil && s.Path[depth] != f.Choice {
				return true
			}
			selected = true
			if s.Model != "" {
				f.Step = depth + 1
				f.Visit = 1
			}
			report.Transitions++
			if report.Transitions > 100000 {
				report.Incomplete = "transition limit"
				return false
			}
			k := key(next, end, why)
			for _, id := range append([]string{f.ID}, f.Branches...) {
				if !covered[id] {
					covered[id] = true
					report.Covered = append(report.Covered, id)
				}
			}
			if seen[k] != 0 {
				if s.collect != nil {
					s.collect.edge(current.id, seen[k], f, false, false)
				}
				return true
			}
			size += len(k)
			if len(seen) >= s.Limit || size > 16<<20 {
				report.Incomplete = "state or memory limit"
				sample = current.via
				return false
			}
			seen[k] = len(seen) + 1
			if end != "" && why == "" && len(s.Expect) > 0 && !slices.Contains(s.Expect, end) {
				why = "unexpected outcome " + end
			}
			if s.collect != nil {
				s.collect.edge(current.id, seen[k], f, end != "", why != "")
			}
			via := &path{current.via, f, depth + 1}
			if end == "" {
				queue = append(queue, entry{next, seen[k], via})
			} else {
				report.Outcomes[end]++
				if sample == nil {
					sample = via
				}
				if why != "" {
					report.Violations++
					if bad == nil {
						bad = via
						report.Reason = why
					}
				}
			}
			return s.Path == nil && !s.Simulate
		})
		if err != nil {
			if s.Path != nil {
				return Report{}, err
			}
			report.Incomplete = err.Error()
			sample = current.via
		} else if !selected {
			return Report{}, fmt.Errorf("invalid choice at step %d", depth+1)
		}
	}
	report.States = len(seen)
	if bad != nil {
		sample = bad
	}
	report.Trace = sample.trace()
	switch {
	case report.Incomplete != "":
		report.Status = "incomplete"
	case s.Path != nil && len(s.Path) != len(report.Trace):
		return Report{}, fmt.Errorf("replay has extra choices")
	case bad != nil:
		report.Status = "counterexample"
	case s.Path != nil || s.Simulate:
		report.Status = "simulated"
	default:
		report.Status = "exhaustive"
	}
	return report, nil
}
