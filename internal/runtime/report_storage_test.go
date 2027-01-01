package runtime

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	commonpb "go.temporal.io/api/common/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/protobuf/proto"
)

// Observe the argument on replay too. Matching command names alone would
// miss a change to a guard or to the value passed to the same activity.
func reportFlow(observe func(string)) func(workflow.Context, string) (string, error) {
	return func(ctx workflow.Context, report string) (string, error) {
		route := "reject"
		if strings.HasPrefix(report, "pass:") && strings.HasSuffix(report, ":end") {
			route = "release"
		}
		arg := route + "/" + report
		if observe != nil {
			observe(arg)
		}
		ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second})
		if err := workflow.ExecuteActivity(ctx, "ConsumeReport", arg).Get(ctx, nil); err != nil {
			return "", err
		}
		if workflow.GetInfo(ctx).ContinuedExecutionRunID == "" {
			return "", workflow.NewContinueAsNewError(ctx, "Report", report)
		}
		return route, nil
	}
}

func TestReportStorage(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("local Temporal and RustFS")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	s, err := Open(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	defer s.NATS.Close()
	plain, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	const low, high = 4096, 65536
	body := "pass:" + strings.Repeat("r", 32760) + ":end"
	for _, tc := range []struct {
		name          string
		start, worker int
	}{
		{"inline", high, high}, {"claim", low, low}, {"lower", high, low}, {"raise", low, high},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := fmt.Sprintf("report%d", time.Now().UnixNano())
			d := &sampleDriver{store: s, prefix: key}
			cleanup := func() {
				d.objects.Range(func(k, v any) bool {
					if err := s.Objects.RemoveObject(ctx, bucket, k.(string), minio.RemoveObjectOptions{}); err != nil {
						t.Error(err)
					} else {
						d.objects.Delete(k)
					}
					return true
				})
			}
			defer cleanup()
			storage := func(limit int) converter.ExternalStorage {
				return converter.ExternalStorage{Drivers: []converter.StorageDriver{d}, PayloadSizeThreshold: limit}
			}
			dial := func(limit int) client.Client {
				c, err := client.Dial(client.Options{ExternalStorage: storage(limit)})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(c.Close)
				return c
			}
			starter := dial(tc.start)
			w := worker.New(dial(tc.worker), key, worker.Options{})
			w.RegisterWorkflowWithOptions(reportFlow(nil), workflow.RegisterOptions{Name: "Report"})
			w.RegisterActivityWithOptions(func(arg string) error {
				if arg != "release/"+body {
					return fmt.Errorf("wrong outgoing argument")
				}
				return nil
			}, activity.RegisterOptions{Name: "ConsumeReport"})
			if err := w.Start(); err != nil {
				t.Fatal(err)
			}
			defer w.Stop()
			run, err := starter.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: 20 * time.Second}, "Report", body)
			if err != nil {
				t.Fatal(err)
			}
			first := run.GetRunID()
			var status string
			if err := run.Get(ctx, &status); err != nil || status != "release" || first == run.GetRunID() {
				t.Fatal(status, err)
			}
			t.Logf("live stores=%d fetches=%d", d.writes.Load(), d.reads.Load())
			var histories []*historypb.History
			for i, id := range []string{first, run.GetRunID()} {
				resp, err := plain.WorkflowService().GetWorkflowExecutionHistory(ctx, &workflowservice.GetWorkflowExecutionHistoryRequest{Namespace: "default", Execution: &commonpb.WorkflowExecution{WorkflowId: key, RunId: id}})
				if err != nil || len(resp.NextPageToken) != 0 {
					t.Fatal(err)
				}
				h := resp.History
				histories = append(histories, h)
				raw, err := proto.Marshal(h.Events[0])
				if err != nil || bytes.Contains(raw, []byte(body)) != ([]int{tc.start, tc.worker}[i] == high) {
					t.Fatal("unexpected input representation", i, err)
				}
			}
			replay := func(i int, deleted bool) {
				h := histories[i]
				limit := high
				if tc.worker == high {
					limit = low
				}
				rp, err := worker.NewWorkflowReplayerWithOptions(worker.WorkflowReplayerOptions{ExternalStorage: storage(limit)})
				if err != nil {
					t.Fatal(err)
				}
				var arg string
				rp.RegisterWorkflowWithOptions(reportFlow(func(value string) { arg = value }), workflow.RegisterOptions{Name: "Report"})
				reads := d.reads.Load()
				started := time.Now()
				err = rp.ReplayWorkflowHistory(nil, proto.Clone(h).(*historypb.History))
				elapsed := time.Since(started)
				claims := tc.worker == low || i == 0 && tc.start == low
				if deleted && claims {
					if err == nil || !strings.Contains(err.Error(), "retrieve failed") {
						t.Fatal("missing claim did not block replay", err)
					}
					return
				}
				if err != nil || arg != "release/"+body {
					t.Fatal("argument or replay drift", err)
				}
				fetched := d.reads.Load() - reads
				if (fetched > 0) != claims {
					t.Fatal(fetched, claims)
				}
				t.Logf("run=%d deleted=%v bytes=%d fetches=%d replay=%v", i+1, deleted, proto.Size(h), fetched, elapsed)
			}
			for i := range histories {
				replay(i, false)
			}
			cleanup()
			for i := range histories {
				replay(i, true)
			}
		})
	}
}
