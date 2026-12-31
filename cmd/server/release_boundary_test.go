package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/api/serviceerror"
)

func TestReleaseOwnership(t *testing.T) {
	for _, fault := range []string{"lost-start", "before-start", "drop"} {
		t.Run(fault, func(t *testing.T) { releaseRecovery(t, fault) })
	}
}

func releaseRecovery(t *testing.T, fault string) {
	l := newLab(t)
	// A single destination and one build in this disposable schema. A write
	// with an unknown outcome keeps the obligation alive across a clean read.
	l.exec(`CREATE TABLE release_fixture(
 goal text, outstanding bool, present bool, withdrawn bool DEFAULT false,
 build text, stopped bool DEFAULT false, stop_target text, stops int DEFAULT 0,
 removes int DEFAULT 0, starts int DEFAULT 0, pub_run text)`)
	switch fault {
	case "drop":
		l.exec("INSERT INTO release_fixture(goal,build) VALUES('dropped','build-1')")
	case "before-start":
		l.exec("INSERT INTO release_fixture(goal,outstanding,present) VALUES('withdrawn',false,true)")
	default:
		l.exec("INSERT INTO release_fixture(goal,outstanding,present) VALUES('publish',true,false)")
	}
	types := ir.Types{"Key": {Record: ir.Fields{"id": "string"}}, "State": {Record: ir.Fields{"phase": "Phase", "due": "int"}}, "Phase": {Enum: []string{"ensure", "stop", "waiting", "withdrawn", "dropped"}}}
	result := func(phase string, err error) (ir.Result, error) {
		return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": phase, "due": time.Now().Add(time.Minute).Unix()}}}, err
	}
	checked := make(chan struct{}, 1)
	l.register("ReconcileDestination", types, "Key", ir.ExternalEffect, func(sid *runtime.Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
		// The destination is a fixture. Only one transaction can observe and
		// retract the late arrival. No workflow shutdown can settle this record.
		var done, pending bool
		err := sid.DB.QueryRowContext(ctx, `UPDATE release_fixture SET
   removes=removes+CASE WHEN goal='withdrawn' AND present THEN 1 ELSE 0 END,
   present=present AND goal<>'withdrawn',
   withdrawn=goal='withdrawn' AND NOT outstanding
   RETURNING withdrawn,goal='withdrawn' AND outstanding AND NOT present`).Scan(&done, &pending)
		if pending {
			select {
			case checked <- struct{}{}:
			default:
			}
		}
		if done {
			return result("withdrawn", err)
		}
		return result("waiting", err)
	})
	pub := l.graph("publication", "publication/"+l.queue)
	l.register("ReadRelease", types, "Key", ir.RecordEffect, func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
		var phase string
		err := l.DB.QueryRowContext(ctx, `SELECT CASE WHEN goal='dropped' THEN CASE WHEN stopped THEN 'dropped' ELSE 'stop' END
   WHEN withdrawn THEN 'withdrawn' ELSE 'ensure' END FROM release_fixture`).Scan(&phase)
		return result(phase, err)
	})
	l.register("EnsurePublication", types, "State", ir.ExternalEffect, func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
		run, err := l.signal(ctx, pub)
		if err != nil {
			return ir.Result{}, err
		}
		// Independent observations of the Temporal start response. The
		// parent does not see the first ID if that acknowledgement is lost.
		var same bool
		var count int
		err = l.DB.QueryRowContext(ctx, `UPDATE release_fixture SET starts=starts+1,pub_run=coalesce(pub_run,$1)
            RETURNING pub_run=$1,starts`, run.GetRunID()).Scan(&same, &count)
		if err == nil && !same {
			return ir.Result{}, fmt.Errorf("duplicate publication execution")
		}
		if fault == "lost-start" && count == 1 {
			return ir.Result{}, errors.New("injected lost start acknowledgement")
		}
		return result("waiting", err)
	})
	l.register("StopBuild", types, "State", ir.ExternalEffect, func(_ *runtime.Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
		_, err := l.DB.ExecContext(ctx, "UPDATE release_fixture SET stop_target=build,stops=stops+1 WHERE NOT stopped")
		return result("waiting", err)
	})
	parent := l.graph("release", l.queue)
	l.start()
	// One sweep of durable obligations. A dropped record alone is insufficient.
	sweep := func() string {
		var unfinished bool
		if err := l.DB.QueryRowContext(l.ctx, "SELECT CASE WHEN goal='dropped' THEN NOT stopped ELSE NOT withdrawn END FROM release_fixture").Scan(&unfinished); err != nil || !unfinished {
			t.Fatal("lost recovery obligation", err)
		}
		return l.wake(parent).GetRunID()
	}
	if fault != "before-start" {
		first := sweep()
		step := waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", 0)
		if fault == "lost-start" {
			waitForPhase(t, l.ctx, l.server, pub.ID, "sleeping", 0)
		}
		if err := l.temporal.TerminateWorkflow(l.ctx, parent.ID, first, "fixture owner lost"); err != nil {
			t.Fatal(err)
		}
		if fault == "lost-start" {
			l.exec("UPDATE release_fixture SET goal='withdrawn'")
		}
		if sweep() == first {
			t.Fatal("expected a replacement parent")
		}
		waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
	} else {
		sweep()
	}
	switch fault {
	case "drop":
		var stops int
		var target string
		if err := l.DB.QueryRowContext(l.ctx, "SELECT stops,stop_target FROM release_fixture").Scan(&stops, &target); err != nil || target != "build-1" || stops != 2 {
			t.Fatal(target, stops, err)
		}
		l.exec("UPDATE release_fixture SET stopped=true WHERE build=stop_target")
		l.finish(l.wake(parent), "dropped")
		t.Logf("stop requests=%d target=%s confirmed", stops, target)
		return
	case "lost-start":
		select {
		case <-checked:
		case <-l.ctx.Done():
			t.Fatal("no clean read during withdrawal")
		}
		// A queued wake can let Publication remove the late write before
		// Release reads again. Exercise the fourth ensure while still pending.
		step := waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", 0)
		l.wake(parent)
		waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", step)
	}
	var run string
	// Wait for the start receipt before looking up the independent execution.
	waitForPhase(t, l.ctx, l.server, parent.ID, "sleeping", 0)
	if err := l.DB.QueryRowContext(l.ctx, "SELECT pub_run FROM release_fixture").Scan(&run); err != nil {
		t.Fatal(err)
	}
	if fault == "lost-start" {
		l.exec("UPDATE release_fixture SET present=true,outstanding=false")
		// Only wake the original execution. It may already have observed the write.
		if err := l.temporal.SignalWorkflow(l.ctx, pub.ID, run, "wake", true); err != nil {
			var closed *serviceerror.NotFound
			if !errors.As(err, &closed) {
				t.Fatal(err)
			}
		}
	}
	l.finish(l.temporal.GetWorkflow(l.ctx, pub.ID, run), "withdrawn")
	l.finish(l.wake(parent), "withdrawn")
	var removes, starts int
	var present bool
	if err := l.DB.QueryRowContext(l.ctx, "SELECT starts,removes,present FROM release_fixture").Scan(&starts, &removes, &present); err != nil || present || removes != 1 || fault == "lost-start" && starts < 4 {
		t.Fatal(starts, removes, present, err)
	}
	t.Logf("start or wake calls=%d removals=%d present=%t", starts, removes, present)
}
