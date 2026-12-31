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
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	enum "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/protobuf/proto"
)

func TestEvidenceIntegrity(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Compose")
	}
	ctx := t.Context()
	s, err := Open(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	defer s.NATS.Close()
	body := fmt.Sprintf("fixture-%d", time.Now().UnixNano())
	ref := review.EvidenceAddress("patch", body)
	if _, err = s.readEvidence(ctx, "patch", ref); err == nil {
		t.Fatal("accepted missing object")
	}
	if err = s.writeEvidence(ctx, "patch", body); err != nil {
		t.Fatal(err)
	}
	defer s.Objects.RemoveObject(ctx, bucket, ref.ID, minio.RemoveObjectOptions{})
	if err = s.writeEvidence(ctx, "patch", body); err != nil {
		t.Fatal("duplicate", err)
	}
	if got, err := s.readEvidence(ctx, "patch", ref); err != nil || body != got {
		t.Fatal(got, err)
	}
	// Damage only this fixture's object. Length alone cannot catch this.
	if _, err = s.Objects.PutObject(ctx, bucket, ref.ID, strings.NewReader(strings.Repeat("x", len(body))), int64(len(body)), minio.PutObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.readEvidence(ctx, "patch", ref); err == nil {
		t.Fatal("accepted corrupted evidence")
	}
	if err = s.writeEvidence(ctx, "patch", body); err == nil {
		t.Fatal("overwrote corrupted evidence")
	}
}

func retainedPatch(ctx workflow.Context, ref review.EvidenceRef) (string, error) {
	if workflow.GetInfo(ctx).ContinuedExecutionRunID == "" {
		return "", workflow.NewContinueAsNewError(ctx, retainedPatch, ref)
	}
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second})
	var digest string
	err := workflow.ExecuteActivity(ctx, "CheckPatch", ref).Get(ctx, &digest)
	return digest, err
}

func TestEvidenceRollover(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal and RustFS")
	}
	ctx, stop := context.WithTimeout(t.Context(), 45*time.Second)
	defer stop()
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
	key := fmt.Sprintf("patch%d", time.Now().UnixNano())
	body := key + strings.Repeat("X", 32000)
	ref := review.EvidenceAddress("patch", body)
	if err = s.writeEvidence(ctx, "patch", body); err != nil {
		t.Fatal(err)
	}
	defer s.Objects.RemoveObject(ctx, bucket, ref.ID, minio.RemoveObjectOptions{})
	w := worker.New(tc, key, worker.Options{})
	w.RegisterWorkflow(retainedPatch)
	w.RegisterActivityWithOptions(func(ctx context.Context, ref review.EvidenceRef) (string, error) {
		_, err := s.readEvidence(ctx, "patch", &ref)
		return ref.Digest, err
	}, activity.RegisterOptions{Name: "CheckPatch"})
	if err = w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	r, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: 30 * time.Second}, retainedPatch, *ref)
	if err != nil {
		t.Fatal(err)
	}
	first := r.GetRunID()
	var got string
	if err = r.Get(ctx, &got); err != nil || got != ref.Digest || r.GetRunID() == first {
		t.Fatal(err, got)
	}
	// Replay with no activity implementation and no object. A history must
	// carry enough evidence to replay the already completed decision.
	if err = s.Objects.RemoveObject(ctx, bucket, ref.ID, minio.RemoveObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, r.GetRunID()} {
		it := tc.GetWorkflowHistory(ctx, key, id, false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		var h historypb.History
		for it.HasNext() {
			e, err := it.Next()
			if err != nil {
				t.Fatal(err)
			}
			h.Events = append(h.Events, e)
		}
		raw, err := proto.Marshal(&h)
		if err != nil || bytes.Contains(raw, []byte(body)) {
			t.Fatal("body leaked or marshal failed", err)
		}
		replay := worker.NewWorkflowReplayer()
		replay.RegisterWorkflow(retainedPatch)
		if err = replay.ReplayWorkflowHistory(nil, &h); err != nil {
			t.Fatal(err)
		}
		t.Logf("run %s replayed, %d history bytes", id, len(raw))
	}
}
