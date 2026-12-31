package main

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/examples"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
)

func historyServer(t *testing.T) (context.Context, client.Client) {
	t.Helper()
	if os.Getenv("VISIBILITY_INTEGRATION") != "1" {
		t.Skip("starts isolated Temporal CLI server")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	path, err := exec.LookPath("temporal")
	if err != nil {
		t.Fatal(err)
	}
	server, err := testsuite.StartDevServer(ctx, testsuite.DevServerOptions{ExistingPath: path, ExtraArgs: []string{"--dynamic-config-value", "limit.historyCount.suggestContinueAsNew=55"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Stop(); err != nil {
			t.Error(err)
		}
	})
	c := server.Client()
	t.Cleanup(c.Close)
	return ctx, c
}

// Model a short pass (read, wait) and a longer one (read, find, choose,
// send, wait). The expired timer keeps the measurement independent of wakes.
func TestHistorySuggestion(t *testing.T) {
	ctx, c := historyServer(t)
	for _, tc := range []struct {
		name  string
		limit int
		long  bool
		want  []int
	}{
		{"short", 40, false, []int{2, 2, 1}},
		{"long", 40, true, []int{1, 1, 1, 1, 1}},
		{"legacy", 0, false, []int{5}},
		{"host", 1, false, []int{1, 1, 1, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			w := worker.New(c, tc.name, worker.Options{})
			w.RegisterWorkflow(runtime.InterpretV2)
			w.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
			w.RegisterActivityWithOptions(func(context.Context, runtime.Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
			w.RegisterActivityWithOptions(func(_ context.Context, _ string, call ir.Call) (ir.Result, error) {
				q := question.Record{Snapshot: question.Snapshot{Stage: "Open", Version: 1, Due: 1}}
				switch call.Activity {
				case "ReadQuestion":
					if reads.Add(1) >= 5 {
						q.Stage = "Answered"
					} else if tc.long {
						q.Stage = "Searching"
					}
				case "FindAnswers":
					q.Stage = "Found"
				case "SendQuestion":
				default:
					return ir.Result{}, temporal.NewNonRetryableApplicationError("unexpected operation", call.Activity, nil)
				}
				return ir.Result{Value: q.SnapshotAt(0)}, nil
			}, activity.RegisterOptions{Name: "InvokeV2"})
			if err := w.Start(); err != nil {
				t.Fatal(err)
			}
			defer w.Stop()
			r := runtime.RunV2{ID: tc.name, Definition: examples.Question, PassLimit: tc.limit, Input: ir.Value{Tag: "Ask", Data: map[string]any{"assignee": "operator", "subject": "fixture", "text": "fixture", "launch": false, "reserved": true}}}
			run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: tc.name, TaskQueue: tc.name, WorkflowExecutionTimeout: time.Minute}, runtime.InterpretV2, r)
			if err != nil {
				t.Fatal(err)
			}
			id := run.GetRunID()
			var result ir.Value
			if err := run.Get(ctx, &result); err != nil || result.Data["stage"] != "Answered" || reads.Load() != 5 {
				t.Fatal(result, reads.Load(), err)
			}
			var chain []int
			for id != "" {
				it := c.GetWorkflowHistory(ctx, tc.name, id, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
				var next string
				var events, suggest int64
				var passes int
				for it.HasNext() {
					e, err := it.Next()
					if err != nil {
						t.Fatal(err)
					}
					events++
					if e.GetWorkflowTaskStartedEventAttributes().GetSuggestContinueAsNew() && suggest == 0 {
						suggest = e.EventId
					}
					if a := e.GetActivityTaskScheduledEventAttributes(); a.GetActivityType().GetName() == "InvokeV2" {
						var runID string
						var call ir.Call
						if err := converter.GetDefaultDataConverter().FromPayloads(a.Input, &runID, &call); err != nil || runID != tc.name {
							t.Fatal(runID, err)
						}
						if call.Activity == "ReadQuestion" {
							passes++
						}
					}
					if a := e.GetWorkflowExecutionContinuedAsNewEventAttributes(); a != nil {
						next = a.NewExecutionRunId
					}
				}
				chain = append(chain, passes)
				expectSuggestion := tc.limit == 0 || (tc.limit == 40 && next != "")
				if (suggest > 0) != expectSuggestion {
					t.Fatal(chain, suggest, next)
				}
				t.Logf("passes=%d events=%d first suggestion=%d rollover=%t", passes, events, suggest, next != "")
				id = next
			}
			if !slices.Equal(chain, tc.want) {
				t.Fatal(chain, tc.want)
			}
		})
	}
}
