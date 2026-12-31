// Package faultlab enumerates and checks faults at named boundaries.
// The adapter owns process isolation, retries and the observation of effects.
package faultlab

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

type Point struct {
	Step string `json:"step"` // stable, unique invocation, including visit if repeated
	Edge string `json:"edge"` // before or after
}

type Kind string

const (
	Crash     Kind = "crash"
	LostReply Kind = "lost-reply"
	Delay     Kind = "delay"
)

var ErrCrash = errors.New("injected worker crash")
var ErrLostReply = errors.New("injected lost reply")

type Fault struct {
	Point
	Kind   Kind `json:"kind"`
	Millis int  `json:"millis,omitempty"`
}

type Schedule struct {
	Seed   uint64  `json:"seed"`
	Faults []Fault `json:"faults"`
}

type Event struct {
	Point
	Attempt  int  `json:"attempt"`
	Injected Kind `json:"injected,omitempty"`
}

type Report struct {
	Schedule Schedule       `json:"schedule"`
	Trace    []Event        `json:"trace"`
	Counts   map[string]int `json:"counts"`
	Missed   []Point        `json:"missed,omitempty"`
	Failures []string       `json:"failures,omitempty"`
}

func (r Report) Passed() bool { return len(r.Missed) == 0 && len(r.Failures) == 0 }

type Trial struct {
	mu       sync.Mutex
	schedule Schedule
	pending  map[Point]Fault
	trace    []Event
}

func New(s Schedule) (*Trial, error) {
	s.Faults = slices.Clone(s.Faults)
	t := &Trial{schedule: s, pending: make(map[Point]Fault)}
	for _, f := range s.Faults {
		if f.Step == "" || (f.Edge != "before" && f.Edge != "after") {
			return nil, fmt.Errorf("invalid boundary %+v", f.Point)
		}
		if _, ok := t.pending[f.Point]; ok {
			return nil, fmt.Errorf("multiple faults at %+v", f.Point)
		}
		switch f.Kind {
		case Delay:
			if f.Millis < 1 || f.Millis > 60000 {
				return nil, fmt.Errorf("delay must be 1..60000 ms")
			}
		case LostReply:
			if f.Edge != "after" {
				return nil, fmt.Errorf("lost reply needs an after boundary")
			}
		case Crash:
		default:
			return nil, fmt.Errorf("unknown fault %q", f.Kind)
		}
		if f.Kind != Delay && f.Millis != 0 {
			return nil, fmt.Errorf("unexpected delay")
		}
		t.pending[f.Point] = f
	}
	return t, nil
}

// Hit records every attempt. Only the first delivery can trigger a scheduled
// fault, even when a replacement worker calls back into the same supervisor.
func (t *Trial) Hit(ctx context.Context, p Point, attempt int) error {
	t.mu.Lock()
	var f Fault
	if attempt == 1 {
		f = t.pending[p]
		delete(t.pending, p)
	}
	t.trace = append(t.trace, Event{p, attempt, f.Kind})
	t.mu.Unlock()
	switch f.Kind {
	case Crash:
		return ErrCrash
	case LostReply:
		return ErrLostReply
	case Delay:
		timer := time.NewTimer(time.Duration(f.Millis) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}

// Report takes independent observations and the names of violated invariants.
// A schedule that missed any requested point can never pass.
func (t *Trial) Report(counts map[string]int, failures ...string) Report {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := Report{Schedule: t.schedule, Trace: slices.Clone(t.trace), Counts: maps.Clone(counts), Failures: slices.Clone(failures)}
	for _, f := range t.schedule.Faults {
		if _, ok := t.pending[f.Point]; ok {
			r.Missed = append(r.Missed, f.Point)
		}
	}
	return r
}

// Singles discovers one case per eligible boundary and fault. The seed
// permutes case order only. Save each exact schedule for long-lived replay.
func Singles(base Report, seed uint64, kinds ...Kind) ([]Schedule, error) {
	if !base.Passed() || len(base.Schedule.Faults) > 0 || len(base.Trace) == 0 {
		return nil, errors.New("need a successful fault-free trace")
	}
	seen := make(map[Point]bool)
	var plans []Schedule
	for _, e := range base.Trace {
		if e.Attempt != 1 || seen[e.Point] {
			return nil, fmt.Errorf("ambiguous baseline at %+v", e.Point)
		}
		seen[e.Point] = true
		for _, k := range kinds {
			if k == LostReply && e.Edge == "before" {
				continue
			}
			f := Fault{Point: e.Point, Kind: k}
			if k == Delay {
				f.Millis = 25
			}
			s := Schedule{Seed: seed, Faults: []Fault{f}}
			if _, err := New(s); err != nil {
				return nil, err
			}
			plans = append(plans, s)
		}
	}
	if len(plans) == 0 {
		return nil, errors.New("no eligible injections")
	}
	rand.New(rand.NewPCG(seed, 0)).Shuffle(len(plans), func(i, j int) { plans[i], plans[j] = plans[j], plans[i] })
	return plans, nil
}

// Shrink removes one fault at a time. Replay must reset all application and
// external state. An unreachable point or an unrelated failure is not enough.
func Shrink(r Report, rule string, replay func(Schedule) Report) (Report, error) {
	if !slices.Contains(r.Failures, rule) || len(r.Missed) > 0 {
		return r, errors.New("need a fully exercised counterexample")
	}
	for i := 0; i < len(r.Schedule.Faults); {
		s := r.Schedule
		s.Faults = slices.Delete(slices.Clone(s.Faults), i, i+1)
		candidate := replay(s)
		if !slices.Equal(candidate.Schedule.Faults, s.Faults) || candidate.Schedule.Seed != s.Seed {
			return r, errors.New("replay returned a different schedule")
		}
		if len(candidate.Missed) == 0 && slices.Contains(candidate.Failures, rule) {
			r = candidate
			i = 0
		} else {
			i++
		}
	}
	return r, nil
}
