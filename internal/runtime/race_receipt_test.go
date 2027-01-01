package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	common "go.temporal.io/api/common/v1"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// A and B both succeed, in that order. Lose a reply from the external FIFO
// or stop service. The graph is identical for all delivery policies.
func TestRaceReceipt(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal")
	}
	tc, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	for _, target := range []string{"ReadNext", "StopB"} {
		policies := []string{"once", "retry", "receipt", "reset", "bound"}
		if target == "ReadNext" {
			policies = append(policies, "earlier-same", "earlier-blind", "earlier-split", "earlier-check")
		}
		for _, policy := range policies {
			t.Run(target+"/"+policy, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
				defer cancel()
				r := raceGraph(t, "expanded")
				r.ID = fmt.Sprintf("receipt-%d", time.Now().UnixNano())
				var reg ir.Registry
				original := raceRegistry()
				for _, op := range []string{"StartA", "StartB", "ReadNext", "StopA", "StopB"} {
					c, _ := original.Lookup(op)
					if op == target && (policy == "retry" || policy == "receipt") {
						c.InfraAttempts = 2
					}
					if _, err := reg.Register(op, c); err != nil {
						t.Fatal(err)
					}
				}
				var mu sync.Mutex
				var queue, stops, originalToken, activityID string
				var changed bool
				var attempts int
				earlier := strings.HasPrefix(policy, "earlier-")
				var starts int
				var savedStream, inputs string
				other := "BA"
				receipts := map[string]ir.Result{}
				invoke := func(ctx context.Context, _ string, c ir.Call) (ir.Result, error) {
					mu.Lock()
					defer mu.Unlock()
					out := ir.Result{Value: c.Input}
					stream, _ := c.Input.Data["name"].(string)
					key := c.Token
					if policy == "bound" || earlier {
						key = r.ID + "/" + c.ID
					}
					if c.Activity == target {
						attempts++
						if earlier {
							inputs += stream
							if policy == "earlier-split" {
								key += "/" + stream
							}
						}
						if attempts == 1 {
							originalToken = c.Token
							if !earlier {
								activityID = activity.GetInfo(ctx).ActivityID
							}
						} else {
							changed = c.Token != originalToken
						}
						if saved, ok := receipts[key]; ok {
							if policy == "earlier-check" && stream != savedStream {
								return out, errors.New("fixture stream changed")
							}
							return saved, nil
						}
					}
					switch c.Activity {
					case "StartA", "StartB":
						if earlier && c.Activity == "StartB" {
							// Idempotent start, mutable stream selection. Reset before
							// this call so the new scope reads the selection again.
							starts++
							if starts == 1 {
								activityID = activity.GetInfo(ctx).ActivityID
							}
							out.Value = raceReply("X")
							if starts > 1 {
								if policy != "earlier-same" {
									out.Value = raceReply("Y")
								}
								break
							}
						}
						queue += c.ID
					case "ReadNext":
						if stream == "Y" {
							out.Value = raceReply(other[:1])
							other = other[1:]
							break
						}
						if queue == "" {
							return out, errors.New("empty fixture queue")
						}
						out.Value = raceReply(queue[:1])
						queue = queue[1:]
					case "StopA", "StopB":
						stops += c.Activity[4:]
					default:
						return out, fmt.Errorf("unexpected operation %s", c.Activity)
					}
					if c.Activity == target && attempts == 1 {
						if policy == "receipt" || policy == "reset" || policy == "bound" || earlier {
							receipts[key] = out
							savedStream = stream
						}
						return ir.Result{}, errors.New("fixture reply lost")
					}
					return out, nil
				}
				w := worker.New(tc, r.ID, worker.Options{})
				w.RegisterWorkflowWithOptions(Operations{contracts: reg}.InterpretV2, workflow.RegisterOptions{Name: "InterpretV2"})
				w.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
				w.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
				w.RegisterActivityWithOptions(invoke, activity.RegisterOptions{Name: "InvokeV2"})
				if err := w.Start(); err != nil {
					t.Fatal(err)
				}
				defer w.Stop()
				run, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: r.ID, TaskQueue: r.ID, WorkflowExecutionTimeout: 30 * time.Second}, "InterpretV2", r)
				if err != nil {
					t.Fatal(err)
				}
				var result ir.Value
				err = run.Get(ctx, &result)
				reset := policy == "reset" || policy == "bound" || earlier
				if reset {
					if err == nil || !strings.Contains(err.Error(), "fixture reply lost") {
						t.Fatal(err)
					}
					mu.Lock()
					id := activityID
					mu.Unlock()
					it := tc.GetWorkflowHistory(ctx, r.ID, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
					var point int64
					for it.HasNext() {
						e, err := it.Next()
						if err != nil {
							t.Fatal(err)
						}
						if a := e.GetActivityTaskScheduledEventAttributes(); a != nil && a.ActivityId == id && a.ActivityType.Name == "InvokeV2" {
							point = a.WorkflowTaskCompletedEventId
							break
						}
					}
					if point == 0 {
						t.Fatal("missing fixture reset point")
					}
					next, e := tc.ResetWorkflowExecution(ctx, &workflowservice.ResetWorkflowExecutionRequest{
						Namespace: "default", WorkflowExecution: &common.WorkflowExecution{WorkflowId: r.ID, RunId: run.GetRunID()},
						WorkflowTaskFinishEventId: point, RequestId: r.ID + "-reset", Reason: "disposable FIFO experiment"})
					if e != nil || next.RunId == "" || next.RunId == run.GetRunID() {
						t.Fatal(next, e)
					}
					err = tc.GetWorkflow(ctx, r.ID, next.RunId).Get(ctx, &result)
				}
				mu.Lock()
				defer mu.Unlock()
				t.Logf("attempts=%d changed=%t winner=%v queue=%q stops=%q err=%v", attempts, changed, result.Data["name"], queue, stops, err)
				if earlier {
					t.Logf("starts=%d streams=%s other=%s", starts, inputs, other)
					wantInputs, wantOther := "XY", "BA"
					if policy == "earlier-same" {
						wantInputs = "XX"
					}
					if policy == "earlier-split" {
						wantOther = "A"
					}
					if starts != 2 || inputs != wantInputs || other != wantOther || !changed || attempts != 2 || queue != "B" {
						t.Fatal("unexpected stream trace")
					}
					if policy == "earlier-check" {
						if err == nil || !strings.Contains(err.Error(), "fixture stream changed") || stops != "" {
							t.Fatal(err, stops)
						}
						return
					}
				}
				if policy == "once" {
					if err == nil || !strings.Contains(err.Error(), "fixture reply lost") || attempts != 1 || queue != "B" || stops != map[string]string{"ReadNext": "", "StopB": "B"}[target] {
						t.Fatal("unexpected single attempt")
					}
					return
				}
				winner, left, writes := "A", "B", "B"
				if policy == "earlier-split" {
					winner, writes = "B", "A"
				}
				if policy == "retry" || policy == "reset" {
					if target == "ReadNext" {
						winner, left, writes = "B", "", "A"
					} else {
						writes = "BB"
					}
				}
				if err != nil || changed != reset || attempts != 2 || result.Data["name"] != winner || queue != left || stops != writes {
					t.Fatal(result, err)
				}
			})
		}
	}
}
