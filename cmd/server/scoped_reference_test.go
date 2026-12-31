package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/protobuf/proto"
)

// frozen is immutable worker code for preload. Only the fetch activity
// consults an external source in the activity variant.
func scopedReader(mode string, frozen json.RawMessage) any {
	return func(ctx workflow.Context, r runtime.RunV2, pin string) (ir.Result, error) {
		switch mode {
		case "preload":
			r.Definition = frozen
		case "activity":
			ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{ScheduleToCloseTimeout: 10 * time.Second})
			if err := workflow.ExecuteActivity(ctx, "Fetch", pin).Get(ctx, &r.Definition); err != nil {
				return ir.Result{}, err
			}
		}
		rev, _, err := ir.Revision(r.Definition)
		if err != nil || rev != pin {
			return ir.Result{}, errors.New("unavailable pinned definition")
		}
		return runtime.Scoped(ctx, r, "normalize")
	}
}

func TestScopedReference(t *testing.T) {
	ctx, c := historyServer(t)
	raw, err := os.ReadFile("../../examples/batch.json")
	if err != nil {
		t.Fatal(err)
	}
	pin, def, err := ir.Revision(raw)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(def, []byte("* 2"), []byte("* 3"), 1)
	if _, err := (runtime.Operations{}).Compile(changed); err != nil {
		t.Fatal(err)
	}
	opts := workflow.RegisterOptions{Name: "ReadScope"}
	for _, mode := range []string{"inline", "preload", "activity"} {
		t.Run(mode, func(t *testing.T) {
			var saved historypb.History
			for _, src := range []struct {
				name string
				data json.RawMessage
			}{{"ready", def}, {"missing", nil}, {"changed", changed}} {
				t.Log(src.name)
				fn := scopedReader(mode, src.data)
				bad := src.name != "ready"
				id := mode + "-" + src.name
				w := worker.New(c, id, worker.Options{})
				w.RegisterWorkflowWithOptions(fn, opts)
				w.RegisterActivityWithOptions(func(_ context.Context, key string) (json.RawMessage, error) {
					if key != pin {
						return nil, errors.New("unexpected revision")
					}
					return src.data, nil
				}, activity.RegisterOptions{Name: "Fetch"})
				w.RegisterActivityWithOptions((&runtime.Store{}).InvokeV2, activity.RegisterOptions{Name: "InvokeV2"})
				if err := w.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(w.Stop)
				r := runtime.RunV2{ID: "scope", Input: ir.Value{Tag: "Job", Data: map[string]any{"score": 7}}}
				if mode == "inline" {
					r.Definition = def
				}
				run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, opts.Name, r, pin)
				if err != nil {
					t.Fatal(err)
				}
				var out ir.Result
				err = run.Get(ctx, &out)
				blocked := bad && mode != "inline"
				if blocked {
					if err == nil || !strings.Contains(err.Error(), "unavailable pinned definition") {
						t.Fatal(err)
					}
				} else if err != nil || out.Value.Data["score"] != float64(14) {
					t.Fatal(out, err)
				}
				it := c.GetWorkflowHistory(ctx, id, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
				var h historypb.History
				var scheduled []string
				for it.HasNext() {
					e, err := it.Next()
					if err != nil {
						t.Fatal(err)
					}
					h.Events = append(h.Events, e)
					if a := e.GetActivityTaskScheduledEventAttributes(); a != nil {
						scheduled = append(scheduled, a.ActivityType.Name)
					}
				}
				var want []string
				if mode == "activity" {
					want = append(want, "Fetch")
				}
				if !blocked {
					want = append(want, "InvokeV2")
				}
				if !slices.Equal(scheduled, want) {
					t.Fatalf("scheduled %v, want %v", scheduled, want)
				}
				if !bad {
					saved.Events = h.Events
					t.Logf("start=%d events=%d history=%d", proto.Size(h.Events[0].GetWorkflowExecutionStartedEventAttributes().Input), len(h.Events), proto.Size(&h))
				}
				rp := worker.NewWorkflowReplayer()
				rp.RegisterWorkflowWithOptions(fn, opts)
				err = rp.ReplayWorkflowHistory(nil, proto.Clone(&saved).(*historypb.History))
				if bad && mode == "preload" {
					if err == nil || !strings.Contains(err.Error(), "TMPRL1100") {
						t.Fatalf("expected schedule mismatch, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}

			}
		})
	}
}
