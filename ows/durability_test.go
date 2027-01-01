package ows

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	enum "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

func replayRun(t *testing.T, c client.Client, key, id string, want *result) int {
	t.Helper()
	return replayDefinition(t, c, key, id, want, nil)
}

func replayDefinition(t *testing.T, c client.Client, key, id string, want *result, override object) int {
	t.Helper()
	it := c.GetWorkflowHistory(t.Context(), key, id, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
	var h historypb.History
	var scheduled, signals int
	for it.HasNext() {
		e, err := it.Next()
		if err != nil {
			t.Fatal(err)
		}
		h.Events = append(h.Events, e)
		if e.GetActivityTaskScheduledEventAttributes() != nil {
			scheduled++
		}
		if e.GetWorkflowExecutionSignaledEventAttributes() != nil {
			signals++
		}
	}
	rp := worker.NewWorkflowReplayer()
	var got result
	rp.RegisterWorkflowWithOptions(func(ctx workflow.Context, in request) (result, error) {
		if override != nil {
			in.Def = override
		}
		v, err := interpret(ctx, in)
		got = v
		return v, err
	}, workflow.RegisterOptions{Name: "interpret"})
	err := rp.ReplayWorkflowHistoryWithOptions(nil, &h, worker.ReplayWorkflowHistoryOptions{OriginalExecution: workflow.Execution{ID: key, RunID: id}})
	if err != nil {
		t.Fatal(err)
	}
	if want != nil && encoded(*want) != encoded(got) {
		t.Fatalf("result drift %s vs %s", encoded(*want), encoded(got))
	}
	t.Logf("replay events=%d activity schedules=%d signals=%d", len(h.Events), scheduled, signals)
	return signals
}

func startHost(t *testing.T, c client.Client, key string, op any) func() {
	w := worker.New(c, key, worker.Options{})
	w.RegisterWorkflow(interpret)
	w.RegisterActivityWithOptions(op, activity.RegisterOptions{Name: "service"})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(w.Stop)
	t.Cleanup(stop)
	return stop
}

func startProbe(t *testing.T, c client.Client, key string, in request) client.WorkflowRun {
	r, err := c.ExecuteWorkflow(t.Context(), client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: 50 * time.Second}, interpret, in)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

const listenDef = header + `  - skipped:
      if: '${ false }'
      set: {unreachable: true}
  - announce:
      emit:
        event:
          with: {source: 'urn:fixture', type: ready, data: '${ . }'}
  - receive:
      input: {from: '${ .data }'}
      listen:
        to:
          one:
            with: {type: answer}
  - finish:
      set: {value: '${ .[0] }'}
`

func TestRestartListen(t *testing.T) {
	if os.Getenv("OWS_LIVE") != "1" {
		t.Skip("requires local Temporal")
	}
	for _, policy := range []string{"carry", "omit"} {
		t.Run(policy, func(t *testing.T) {
			c, key := localClient(t)
			var writes atomic.Int32
			op := func(in call) (response, error) { writes.Add(1); return service(in) }
			stop := startHost(t, c, key, op)
			r := startProbe(t, c, key, request{Def: decode(t, listenDef).(object), Input: object{"bound": "A"}})
			first := r.GetRunID()
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
			defer cancel()
			wait := func(id string) {
				for ctx.Err() == nil {
					q, err := c.QueryWorkflow(ctx, key, id, "waiting")
					var ready bool
					if err == nil && q.Get(&ready) == nil && ready {
						return
					}
					time.Sleep(50 * time.Millisecond)
				}
				t.Fatal(ctx.Err())
			}
			wait(first)
			stop()
			signal := func(name string, v any) {
				if err := c.SignalWorkflow(ctx, key, "", name, v); err != nil {
					t.Fatal(err)
				}
			}
			event := func(value string) object {
				return object{"id": value, "source": "urn:fixture", "specversion": "1.0", "type": "answer", "data": value}
			}
			signal("roll", policy)
			signal("event", event("original"))
			startHost(t, c, key, op)
			want := "original"
			if policy == "omit" {
				var next string
				for ctx.Err() == nil {
					d, err := c.DescribeWorkflowExecution(ctx, key, "")
					if err != nil {
						t.Fatal(err)
					}
					next = d.WorkflowExecutionInfo.Execution.RunId
					if next != first {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
				wait(next)
				signal("event", event("replacement"))
				want = "replacement"
			}
			var got result
			if err := r.Get(ctx, &got); err != nil {
				t.Fatal(err)
			}
			if r.GetRunID() == first || writes.Load() != 1 || len(got.Visits) != 4 || !got.Visits[0].Skipped || got.Visits[0].Attempts != 0 || got.Visits[2].Attempts != 1 || encoded(got.Visits[2].Bound) != `{"bound":"A"}` || encoded(got.Output) != encoded(object{"value": want}) {
				t.Fatal(encoded(got), writes.Load())
			}
			oldSignals := replayRun(t, c, key, first, nil)
			newSignals := replayRun(t, c, key, r.GetRunID(), &got)
			if oldSignals != 2 || newSignals != map[string]int{"carry": 0, "omit": 1}[policy] {
				t.Fatal("unexpected delivery across runs", oldSignals, newSignals)
			}
			t.Logf("worker replacement, output=%s writes=%d visits=%d", want, writes.Load(), len(got.Visits))
		})
	}
}

const emitDef = header + `  - publish:
      emit:
        event:
          with: {source: 'urn:fixture', type: update, data: '${ . }'}
`

func TestLostCommitReply(t *testing.T) {
	if os.Getenv("OWS_LIVE") != "1" {
		t.Skip("requires local Temporal")
	}
	for _, policy := range []string{"once", "blind", "keyed"} {
		t.Run(policy, func(t *testing.T) {
			c, key := localClient(t)
			var mu sync.Mutex
			var attempts []int32
			var commits []string
			startHost(t, c, key, func(ctx context.Context, in call) (response, error) {
				mu.Lock()
				defer mu.Unlock()
				attempts = append(attempts, activity.GetInfo(ctx).Attempt)
				if policy != "keyed" || !slices.Contains(commits, in.ID) {
					commits = append(commits, in.ID)
				}
				if len(attempts) == 1 {
					return response{}, errors.New("committed, reply lost")
				}
				return service(in)
			})
			r := startProbe(t, c, key, request{Def: decode(t, emitDef).(object), Input: "payload", RetryDelivery: policy != "once"})
			var got result
			if err := r.Get(t.Context(), &got); err != nil {
				t.Fatal(err)
			}
			replayRun(t, c, key, r.GetRunID(), &got)
			mu.Lock()
			defer mu.Unlock()
			expected := []int32{1, 2}
			if policy == "once" {
				expected = expected[:1]
			}
			if !slices.Equal(attempts, expected) || len(commits) != map[string]int{"once": 1, "blind": 2, "keyed": 1}[policy] || (got.Fault != nil) != (policy == "once") || len(got.Visits) != 1 || got.Visits[0].Attempts != 1 {
				t.Fatal(attempts, commits, got)
			}
			t.Logf("visit=1 logical attempt=1 deliveries=%v commits=%d fault=%v", attempts, len(commits), got.Fault != nil)
		})
	}
}

const raceDef = header + `  - race:
      fork:
        compete: true
        branches:
          - slow:
              emit:
                event:
                  with: {source: 'urn:fixture', type: slow}
          - fast:
              emit:
                event:
                  with: {source: 'urn:fixture', type: fast}
`

func TestLateEffect(t *testing.T) {
	if os.Getenv("OWS_LIVE") != "1" {
		t.Skip("requires local Temporal")
	}
	c, key := localClient(t)
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	commits := make(chan call, 2)
	startHost(t, c, key, func(in call) (response, error) {
		kind := in.Args["type"].(string)
		if kind == "slow" {
			close(started)
			<-release
		} else {
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				return response{}, fmt.Errorf("no overlap")
			}
		}
		resp, err := service(in)
		commits <- in
		return resp, err
	})
	r := startProbe(t, c, key, request{Def: decode(t, raceDef).(object)})
	var got result
	if err := r.Get(t.Context(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Visits) != 3 || len(commits) != 1 || got.Output.(object)["type"] != "fast" {
		t.Fatal(got)
	}
	winner := <-commits
	for _, v := range got.Visits {
		if v.Attempts != 1 {
			t.Fatal(v)
		}
	}
	unblock()
	select {
	case late := <-commits:
		if winner.Args["type"] != "fast" || late.Args["type"] != "slow" || winner.ID == late.ID {
			t.Fatal(winner, late)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no late commit")
	}
	replayRun(t, c, key, r.GetRunID(), &got)
	t.Log("winner fast, commits at close=1 after release=2")
}

// A changed projection can keep the same activity type, order and terminal
// trace. Only a fresh destination sees what the new version would send.
func TestProjectionDrift(t *testing.T) {
	if os.Getenv("OWS_LIVE") != "1" {
		t.Skip("requires local Temporal")
	}
	def := func(field string) object {
		return decode(t, header+fmt.Sprintf(`  - publish:
      if: '${ .enabled and (.state == "ok") }'
      emit:
        event:
          with: {source: 'urn:fixture', type: update, data: '${ .%s }'}
      output: {as: '${ true }'}
`, field)).(object)
	}
	raw := object{"enabled": true, "state": "ok", "other": "different"}
	var writes []string
	var mu sync.Mutex
	var original result
	for _, field := range []string{"state", "other"} {
		c, key := localClient(t)
		startHost(t, c, key, func(in call) (response, error) {
			mu.Lock()
			writes = append(writes, in.Args["data"].(string))
			mu.Unlock()
			return service(in)
		})
		r := startProbe(t, c, key, request{Def: def(field), Input: raw})
		var got result
		if err := r.Get(t.Context(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Output != true || got.Fault != nil || len(got.Visits) != 1 || got.Visits[0].Attempts != 1 {
			t.Fatal(got)
		}
		replayRun(t, c, key, r.GetRunID(), &got)
		if field == "state" {
			original = got
			replayDefinition(t, c, key, r.GetRunID(), &got, def("other"))
		} else if encoded(original) != encoded(got) {
			t.Fatal("expected identical terminal traces")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(writes, []string{"ok", "different"}) {
		t.Fatal(writes)
	}
	t.Log("same trace, fresh destination writes", writes)
}
