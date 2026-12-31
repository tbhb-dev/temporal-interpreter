package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	commonpb "go.temporal.io/api/common/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/worker"
	"google.golang.org/protobuf/proto"
)

// A test-only driver for the SDK's serialized envelopes. Use the same
// conditional RustFS writes as explicit evidence, in a per-test prefix.
type sampleDriver struct {
	store         *Store
	prefix        string
	writes, reads atomic.Int32
	objects       sync.Map
}

func (d *sampleDriver) Name() string { return "fixture" }
func (d *sampleDriver) Type() string { return "rustfs-test" }

func (d *sampleDriver) Store(ctx converter.StorageDriverStoreContext, ps []*commonpb.Payload) ([]converter.StorageDriverClaim, error) {
	out := make([]converter.StorageDriverClaim, len(ps))
	for i, p := range ps {
		err := ctx.GetLimiter().Permit(ctx.Context, p, func() error {
			raw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(p)
			if err != nil {
				return err
			}
			if err = d.store.writeEvidence(ctx.Context, d.prefix, string(raw)); err != nil {
				return err
			}
			ref := review.EvidenceAddress(d.prefix, string(raw))
			d.objects.Store(ref.ID, true)
			d.writes.Add(1)
			b, err := json.Marshal(ref)
			out[i].ClaimData = map[string]string{"ref": string(b)}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (d *sampleDriver) Retrieve(ctx converter.StorageDriverRetrieveContext, claims []converter.StorageDriverClaim) ([]*commonpb.Payload, error) {
	out := make([]*commonpb.Payload, len(claims))
	for i, c := range claims {
		err := ctx.GetLimiter().Permit(ctx.Context, c, func() error {
			var ref review.EvidenceRef
			if err := json.Unmarshal([]byte(c.ClaimData["ref"]), &ref); err != nil {
				return err
			}
			body, err := d.store.readEvidence(ctx.Context, d.prefix, &ref)
			if err != nil {
				return err
			}
			d.reads.Add(1)
			out[i] = new(commonpb.Payload)
			return proto.Unmarshal([]byte(body), out[i])
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func TestSDKStorage(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal and RustFS")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	s, err := Open(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	defer s.NATS.Close()
	key := fmt.Sprintf("sdk%d", time.Now().UnixNano())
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
	storage := converter.ExternalStorage{Drivers: []converter.StorageDriver{d}, PayloadSizeThreshold: 4096}
	tc, err := client.Dial(client.Options{ExternalStorage: storage})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	w := worker.New(tc, key, worker.Options{})
	w.RegisterWorkflow(inspectSample)
	w.RegisterActivityWithOptions(func(sample patchSample) (string, error) {
		return review.EvidenceAddress("patch", sample.Body).Digest, nil
	}, activity.RegisterOptions{Name: "InspectPatch"})
	if err = w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	body := key + strings.Repeat("x", 32768-len(key))
	r, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: 30 * time.Second}, inspectSample, patchSample{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	var results []string
	if err = r.Get(ctx, &results); err != nil || len(results) != 4 {
		t.Fatal(results, err)
	}
	for _, digest := range results {
		if digest != review.EvidenceAddress("patch", body).Digest {
			t.Fatal("wrong domain digest")
		}
	}
	// Query the raw service with an independent client to avoid hydrating claims.
	plain, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	response, err := plain.WorkflowService().GetWorkflowExecutionHistory(ctx, &workflowservice.GetWorkflowExecutionHistoryRequest{Namespace: "default", Execution: &commonpb.WorkflowExecution{WorkflowId: key, RunId: r.GetRunID()}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Marshal(response.History)
	if err != nil || len(response.NextPageToken) != 0 || bytes.Contains(raw, []byte(body)) || d.writes.Load() == 0 {
		t.Fatal("expected one history page with external claims", err)
	}
	count := 0
	d.objects.Range(func(k, v any) bool { count++; return true })
	if count != 1 || d.reads.Load() == 0 {
		t.Fatal("expected a single shared envelope", count)
	}
	t.Logf("history=%d stores=%d unique=%d retrieves=%d", len(raw), d.writes.Load(), count, d.reads.Load())
	replay := func() error {
		rp, err := worker.NewWorkflowReplayerWithOptions(worker.WorkflowReplayerOptions{ExternalStorage: storage})
		if err != nil {
			t.Fatal(err)
		}
		rp.RegisterWorkflow(inspectSample)
		return rp.ReplayWorkflowHistory(nil, proto.Clone(response.History).(*historypb.History))
	}
	before := d.reads.Load()
	if err = replay(); err != nil {
		t.Fatal(err)
	}
	if d.reads.Load() == before {
		t.Fatal("expected replay to retrieve claims")
	}
	t.Logf("replay retrievals=%d", d.reads.Load()-before)
	cleanup()
	if err = replay(); err == nil || !strings.Contains(err.Error(), "retrieve failed") {
		t.Fatal("expected replay to fail retrieving deleted fixture", err)
	}
	t.Log("replay after removal", err)
}
