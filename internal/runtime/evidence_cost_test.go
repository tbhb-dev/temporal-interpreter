package runtime

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	enum "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/protobuf/proto"
)

type patchSample struct {
	Body string              `json:"body,omitempty"`
	Ref  *review.EvidenceRef `json:"ref,omitempty"`
}

// Isolate the transport cost of a tester followed by three panel seats.
// No scripts, agent calls, decision rules or event projection in this probe.
func inspectSample(ctx workflow.Context, sample patchSample) ([]string, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 10 * time.Second})
	var results []string
	for _, n := range []int{1, 3} {
		fs := make([]workflow.Future, n)
		for i := range fs {
			fs[i] = workflow.ExecuteActivity(ctx, "InspectPatch", sample)
		}
		for _, f := range fs {
			var digest string
			if err := f.Get(ctx, &digest); err != nil {
				return nil, err
			}
			results = append(results, digest)
		}
	}
	return results, nil
}

func TestEvidenceCost(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal and RustFS")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	s, err := Open(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	defer s.NATS.Close()
	tc, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	key := fmt.Sprintf("cost%d", time.Now().UnixNano())
	w := worker.New(tc, key, worker.Options{})
	w.RegisterWorkflow(inspectSample)
	var reads atomic.Int32
	w.RegisterActivityWithOptions(func(ctx context.Context, sample patchSample) (string, error) {
		body := sample.Body
		if sample.Ref != nil {
			got, err := s.readEvidence(ctx, "patch", sample.Ref)
			if err != nil {
				return "", err
			}
			reads.Add(1)
			body = got
		}
		return review.EvidenceAddress("patch", body).Digest, nil
	}, activity.RegisterOptions{Name: "InspectPatch"})
	if err = w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	for _, n := range []int{64, 256, 1024, 8192, 32768} {
		body := key + strings.Repeat("x", n-len(key))
		ref := review.EvidenceAddress("patch", body)
		if err = s.writeEvidence(ctx, "patch", body); err != nil {
			t.Fatal(err)
		}
		defer s.Objects.RemoveObject(ctx, bucket, ref.ID, minio.RemoveObjectOptions{})
		for _, sample := range []patchSample{{Body: body}, {Ref: ref}} {
			external := sample.Ref != nil
			id := fmt.Sprintf("%s-%05d-%t", key, n, external)
			reads.Store(0)
			r, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: key, WorkflowExecutionTimeout: 30 * time.Second}, inspectSample, sample)
			if err != nil {
				t.Fatal(err)
			}
			var results []string
			if err = r.Get(ctx, &results); err != nil || len(results) != 4 {
				t.Fatal(results, err)
			}
			for _, d := range results {
				if d != ref.Digest {
					t.Fatal("wrong patch", d)
				}
			}
			it := tc.GetWorkflowHistory(ctx, id, r.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var h historypb.History
			for it.HasNext() {
				e, err := it.Next()
				if err != nil {
					t.Fatal(err)
				}
				h.Events = append(h.Events, e)
			}
			raw, err := proto.Marshal(&h)
			if err != nil {
				t.Fatal(err)
			}
			copies := bytes.Count(raw, []byte(body))
			gets := int(reads.Load())
			if external && (copies != 0 || gets != 4) || !external && (copies != 5 || gets != 0) {
				t.Fatal(n, external, copies, gets)
			}
			replay := worker.NewWorkflowReplayer()
			replay.RegisterWorkflow(inspectSample)
			// Exclude initialization, history cloning and object I/O.
			var samples [5]time.Duration
			for i := -1; i < len(samples); i++ {
				clone := proto.Clone(&h).(*historypb.History)
				started := time.Now()
				if err = replay.ReplayWorkflowHistory(nil, clone); err != nil {
					t.Fatal(err)
				}
				if i >= 0 {
					samples[i] = time.Since(started)
				}
			}
			slices.Sort(samples[:])
			t.Logf("patch=%d ref=%t history=%d copies=%d reads=%d fetched=%d median=%s", n, external, len(raw), copies, gets, gets*n, samples[2])
		}
	}
}
