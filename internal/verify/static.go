// Package verify explores finite environments around the v1 interpreter.
// It never starts a workflow or calls an activity.
package verify

import (
	"fmt"
	"slices"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

// Analyze takes a compiled definition. Treat all guards as possible, including
// exhaustion. An apparent bypass may be infeasible for concrete inputs.
func Analyze(d engine.Definition, requires map[string][]string) []string {
	forward, backward := map[string][]string{}, map[string][]string{}
	var exits []string
	for _, n := range d.Nodes {
		if n.Kind == "end" || n.Kind == "approval" {
			exits = append(exits, n.ID)
		}
		link := func(to string) {
			forward[n.ID] = append(forward[n.ID], to)
			backward[to] = append(backward[to], n.ID)
		}
		for _, r := range n.Routes {
			link(r.To)
		}
		if n.Exhausted != "" {
			link(n.Exhausted)
		}
	}
	walk := func(edges map[string][]string, starts []string, skip string) map[string]bool {
		todo := slices.Clone(starts)
		seen := map[string]bool{}
		for len(todo) > 0 {
			id := todo[0]
			todo = todo[1:]
			if seen[id] || id == skip {
				continue
			}
			seen[id] = true
			todo = append(todo, edges[id]...)
		}
		return seen
	}
	fromEntry, toExit := walk(forward, []string{d.Entry}, ""), walk(backward, exits, "")
	var notes []string
	for _, n := range d.Nodes {
		if !fromEntry[n.ID] {
			notes = append(notes, n.ID+" is unreachable")
		} else if !toExit[n.ID] {
			notes = append(notes, n.ID+" has no path to an end or approval")
		}
		for _, pre := range requires[n.ID] {
			if walk(forward, []string{d.Entry}, pre)[n.ID] {
				notes = append(notes, fmt.Sprintf("a structural path to %s bypasses %s", n.ID, pre))
			}
		}
	}
	return notes
}
