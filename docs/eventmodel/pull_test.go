// Package eventmodel is a test-only sketch for Proposal 02. It has one
// simulated pull, one agent, one required check and one approval per attempt.
package eventmodel

import "testing"

// The source issuing snapshots assigns a new generation even on a return
// to an old head. A generation also changes on an intent edit or drop.
type snapshot struct {
	Generation int
	Head       string
	Intent     int
	Dropped    bool
}

type event struct {
	Kind    string
	Subject snapshot
	Step    int
}

type attempt struct {
	Current                    snapshot
	AgentDone, Green, Approved bool
}

// Inputs here have already been authenticated and correlated. "refresh" is
// an authoritative observation, never a raw webhook claiming a new head.
func (a *attempt) apply(e event) {
	if a.Current.Dropped {
		return
	}
	if e.Kind == "refresh" {
		if e.Subject.Generation > a.Current.Generation {
			*a = attempt{Current: e.Subject}
		}
		return
	}
	if e.Subject != a.Current {
		return
	}
	switch e.Kind {
	case "agent":
		if e.Step == 1 {
			a.AgentDone = true
		}
	case "green":
		// Evidence can arrive before the agent finishes.
		a.Green = true
	case "approve":
		if e.Step == 3 && a.AgentDone && a.Green {
			a.Approved = true
		}
	}
}

var (
	first  = snapshot{Generation: 1, Head: "A", Intent: 1}
	second = snapshot{Generation: 2, Head: "B", Intent: 1}
)

// Model a service checking trusted records and committing in one operation.
// It has no access to the workflow's Approved flag.
type service struct {
	Current, Check, Review snapshot
	Allowed                bool
	Mutations              int
}

func (s *service) merge(request snapshot) {
	if s.Mutations == 0 && s.Allowed && !s.Current.Dropped && request == s.Current && s.Check == request && s.Review == request {
		s.Mutations++
	}
}

func TestGuardedMerge(t *testing.T) {
	a := attempt{Current: first}
	a.apply(event{"agent", first, 1})
	a.apply(event{"green", first, 0})
	a.apply(event{"approve", first, 3})
	if !a.Approved {
		t.Fatal("expected an outstanding merge request")
	}
	for _, next := range []snapshot{second, {3, "A", 1, false}, {2, "A", 2, false}, {2, "A", 1, true}} {
		// The service knows about the change before the workflow receives it.
		s := service{Current: next, Check: first, Review: first, Allowed: true}
		s.merge(a.Current)
		if s.Mutations != 0 {
			t.Fatalf("stale request merged against %+v", next)
		}
		s.merge(next)
		if s.Mutations != 0 {
			t.Fatalf("current request reused old evidence against %+v", next)
		}
		retired := a
		retired.apply(event{"refresh", next, 0})
		retired.apply(event{"approve", first, 3})
		if retired != (attempt{Current: next}) {
			t.Fatalf("old state crossed generation: %+v", retired)
		}
	}
	// Even an author who bypasses the entire graph must satisfy the service.
	s := service{Current: second, Allowed: true}
	s.merge(second)
	s.Check = second
	s.merge(second)
	s.Review = second
	s.Allowed = false
	s.merge(second)
	if s.Mutations != 0 {
		t.Fatal("missing evidence or permission accepted")
	}
	s.Allowed = true
	s.merge(second)
	s.merge(second)
	if s.Mutations != 1 {
		t.Fatalf("got %d mutations", s.Mutations)
	}
}

func TestReturnToSameHeadAndDrop(t *testing.T) {
	a := attempt{Current: first}
	again := snapshot{3, "A", 1, false}
	a.apply(event{"refresh", second, 0})
	a.apply(event{"refresh", again, 0})
	a.apply(event{"agent", again, 1})
	a.apply(event{"green", again, 0})
	a.apply(event{"approve", first, 3})
	if a.Approved || !a.Green || !a.AgentDone {
		t.Fatalf("old approval reused when head returned to A: %+v", a)
	}
	drop := snapshot{4, "A", 1, true}
	a.apply(event{"refresh", drop, 0})
	a.apply(event{"refresh", snapshot{5, "C", 2, false}, 0})
	if a != (attempt{Current: drop}) {
		t.Fatalf("dropped item resumed: %+v", a)
	}
	s := service{Current: drop, Check: drop, Review: drop, Allowed: true}
	s.merge(drop)
	if s.Mutations != 0 {
		t.Fatal("dropped item merged")
	}
}

func TestOrderings(t *testing.T) {
	events := []event{
		{"refresh", first, 0}, {"agent", first, 1}, {"green", first, 0},
		{"approve", first, 3}, {"green", second, 0}, {"agent", second, 1},
	}
	count := 0
	trace := []event{{"refresh", second, 0}}
	var visit func(int)
	visit = func(i int) {
		if i < len(events) {
			for j := i; j < len(events); j++ {
				events[i], events[j] = events[j], events[i]
				visit(i + 1)
				events[i], events[j] = events[j], events[i]
			}
			return
		}
		count++
		// Rebuild from the accepted prefix at every possible cut. The second
		// delivery of each event must be harmless even across the cut.
		history := append(trace, events...)
		for cut := 1; cut <= len(history); cut++ {
			a := attempt{Current: first}
			for _, e := range history[:cut] {
				a.apply(e)
			}
			for _, e := range history[cut-1:] {
				before := a
				a.apply(e)
				once := a
				a.apply(e)
				if a != once || a.Current != second || a.Approved || (e.Subject == first && a != before) {
					t.Fatalf("unexpected transition at cut %d: %+v under %+v", cut, a, history)
				}
			}
			if !a.AgentDone || !a.Green {
				t.Fatal("lost current evidence")
			}
			a.apply(event{"approve", second, 2})
			if a.Approved {
				t.Fatal("wrong approval step accepted")
			}
			a.apply(event{"approve", second, 3})
			if !a.Approved {
				t.Fatal("fresh decision lost")
			}
		}
	}
	visit(0)
	if count != 720 {
		t.Fatalf("only %d permutations", count)
	}
}
