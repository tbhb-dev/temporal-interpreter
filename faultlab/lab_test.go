package faultlab_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	lab "github.com/tbhb-dev/faultlab"
)

var before = lab.Point{Step: "publish/1", Edge: "before"}
var after = lab.Point{Step: "publish/1", Edge: "after"}

func TestDiscovery(t *testing.T) {
	trial, _ := lab.New(lab.Schedule{})
	for _, p := range []lab.Point{before, after} {
		if err := trial.Hit(context.Background(), p, 1); err != nil {
			t.Fatal(err)
		}
	}
	base := trial.Report(nil)
	plans, err := lab.Singles(base, 42, lab.Crash, lab.LostReply, lab.Delay)
	if err != nil || len(plans) != 5 {
		t.Fatal(plans, err)
	}
	again, _ := lab.Singles(base, 42, lab.Crash, lab.LostReply, lab.Delay)
	if !reflect.DeepEqual(plans, again) {
		t.Fatal("seed drift")
	}
	for _, p := range plans {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var s lab.Schedule
		if err = json.Unmarshal(raw, &s); err != nil || !reflect.DeepEqual(p, s) {
			t.Fatal(err)
		}
		trial, err := lab.New(s)
		if err != nil {
			t.Fatal(err)
		}
		f := s.Faults[0]
		if trial.Report(nil).Passed() {
			t.Fatal("missed fault passed")
		}
		err = trial.Hit(context.Background(), f.Point, 1)
		want := map[lab.Kind]error{lab.Crash: lab.ErrCrash, lab.LostReply: lab.ErrLostReply}[f.Kind]
		if err != want || !trial.Report(nil).Passed() || trial.Hit(context.Background(), f.Point, 2) != nil {
			t.Fatal(f, err)
		}
	}
	base.Trace = append(base.Trace, base.Trace[0])
	if _, err = lab.Singles(base, 42, lab.Crash); err == nil {
		t.Fatal("duplicate label")
	}
}

func TestOneShot(t *testing.T) {
	trial, _ := lab.New(lab.Schedule{Faults: []lab.Fault{{Point: before, Kind: lab.Crash}}})
	var wg sync.WaitGroup
	var count atomic.Int32
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if errors.Is(trial.Hit(context.Background(), before, 1), lab.ErrCrash) {
				count.Add(1)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 || len(trial.Report(nil).Trace) != 32 {
		t.Fatal(count.Load())
	}
}

func TestRejectAndCancel(t *testing.T) {
	for _, fs := range [][]lab.Fault{
		{{Point: before, Kind: lab.LostReply}},
		{{Point: before, Kind: lab.Crash}, {Point: before, Kind: lab.Delay, Millis: 1}},
		{{Point: before, Kind: lab.Delay}},
		{{Point: after, Kind: "unknown"}},
		{{Kind: lab.Crash}},
	} {
		if _, err := lab.New(lab.Schedule{Faults: fs}); err == nil {
			t.Fatal(fs)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	trial, _ := lab.New(lab.Schedule{Faults: []lab.Fault{{Point: before, Kind: lab.Delay, Millis: 5000}}})
	if trial.Hit(ctx, before, 1) != context.Canceled {
		t.Fatal("ignored cancellation")
	}
}

func TestShrink(t *testing.T) {
	replay := func(s lab.Schedule) lab.Report {
		trial, _ := lab.New(s)
		_ = trial.Hit(context.Background(), before, 1)
		if trial.Hit(context.Background(), after, 1) == lab.ErrLostReply {
			return trial.Report(nil, "duplicate")
		}
		return trial.Report(nil, "different")
	}
	plan := lab.Schedule{Seed: 7, Faults: []lab.Fault{{Point: before, Kind: lab.Delay, Millis: 1}, {Point: after, Kind: lab.LostReply}}}
	small, err := lab.Shrink(replay(plan), "duplicate", replay)
	if err != nil || len(small.Schedule.Faults) != 1 || small.Schedule.Faults[0] != plan.Faults[1] {
		t.Fatal(small, err)
	}
}
