package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

func scorePartition(t *testing.T, l *lab, root string) hierarchy.Job {
	t.Helper()
	raw, err := os.ReadFile("../../examples/tree.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ir.Compile(raw, ir.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	rev, err := l.saveRaw(l.ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	input := ir.Value{Tag: "Batch", Data: map[string]any{"items": []any{map[string]any{"score": 7}}}}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	state, err := p.Start(input, "parent", 0)
	if err != nil {
		t.Fatal(err)
	}
	call, err := p.Current(state)
	if err != nil {
		t.Fatal(err)
	}
	l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", root, rev, data)
	job, err := hierarchy.Plan(p, call, root)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestPartitionReceipt(t *testing.T) {
	l := newLab(t)
	for _, tc := range []struct {
		name            string
		lost            int32
		after, failEval bool
		status          string
	}{
		{"retry-before", 1, false, false, "completed"},
		{"retry-after", 1, true, false, "completed"},
		{"before", 3, false, false, "running"},
		{"after", 3, true, false, "completed"},
		{"eval-before", 3, false, true, "running"},
		{"eval-after", 3, true, true, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := l.queue + "-" + tc.name
			job := scorePartition(t, l, root)
			leaf := job.Split()[0]
			var saves, evals atomic.Int32
			w := worker.New(l.temporal, root, worker.Options{})
			w.RegisterWorkflow(runtime.Partition)
			w.RegisterActivityWithOptions(func(ctx context.Context, child ir.Child, v ir.Value) (hierarchy.Attempt, error) {
				if evals.Add(1) == 1 && tc.failEval {
					return hierarchy.Attempt{}, temporal.NewNonRetryableApplicationError("evaluation stopped", "fixture", nil)
				}
				return hierarchy.Eval(ctx, child, v)
			}, activity.RegisterOptions{Name: "Eval"})
			w.RegisterActivityWithOptions(func(ctx context.Context, id string, r hierarchy.Record) error {
				lose := r.Status != "running" && saves.Add(1) <= tc.lost
				if !lose || tc.after {
					if err := l.RecordPartition(ctx, id, r); err != nil {
						return err
					}
				}
				if lose {
					return errors.New("final save unavailable")
				}
				return nil
			}, activity.RegisterOptions{Name: "RecordPartition"})
			if err := w.Start(); err != nil {
				t.Fatal(err)
			}
			defer w.Stop()
			opts := client.StartWorkflowOptions{ID: root + "/leaf", TaskQueue: root, WorkflowExecutionTimeout: time.Minute, WorkflowIDReusePolicy: enum.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE_FAILED_ONLY}
			var first string
			for i := range 2 {
				run, err := l.temporal.ExecuteWorkflow(l.ctx, opts, runtime.Partition, leaf)
				if err != nil {
					t.Fatal(err)
				}
				var result hierarchy.Result
				err = run.Get(l.ctx, &result)
				if i == 0 {
					first = run.GetRunID()
				}
				failed := i == 0 && tc.lost == 3
				if failed {
					cause := "final save unavailable"
					if tc.failEval {
						cause = "evaluation stopped"
					}
					if err == nil || !strings.Contains(err.Error(), cause) {
						t.Fatal(err)
					}
				} else if err != nil || result.Error != "" || result.Value.Data["total"] != float64(7) {
					t.Fatal(result, err)
				}
				req := httptest.NewRequestWithContext(l.ctx, "GET", "/", nil)
				req.SetPathValue("id", root)
				req.SetPathValue("step", strconv.Itoa(leaf.Step))
				res := httptest.NewRecorder()
				l.query(partitionQuery)(res, req)
				var rows []hierarchy.Record
				if err := json.Unmarshal(res.Body.Bytes(), &rows); err != nil || res.Code != 200 || len(rows) != 1 || rows[0].Path != leaf.Path {
					t.Fatal(res.Code, res.Body.String(), err)
				}
				status, owner := rows[0].Status, rows[0].Run
				want, who := tc.status, first
				if i == 1 && want == "running" {
					want, who = "completed", run.GetRunID()
				}
				t.Logf("execution=%d failed=%t evals=%d saves=%d row=%s original=%t", i+1, failed, evals.Load(), saves.Load(), status, owner == first)
				if status != want || owner != who || evals.Load() != int32(i+1) || saves.Load() != min(tc.lost+1, 3)+int32(i) {
					t.Fatal("unexpected partition receipt")
				}
				if !failed {
					break
				}
			}
		})
	}
}

// Hold Eval until both the root and its attached leaf have closed.
func TestPartitionClose(t *testing.T) {
	for _, mode := range []string{"cancel", "terminate"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			job := scorePartition(t, l, l.queue)
			w := worker.New(l.temporal, l.queue, worker.Options{})
			w.RegisterWorkflow(runtime.Partition)
			w.RegisterActivity(l.RecordPartition)
			entered := make(chan struct{}, 1)
			release := make(chan struct{})
			w.RegisterActivityWithOptions(func(ctx context.Context, child ir.Child, v ir.Value) (hierarchy.Attempt, error) {
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-release:
					return hierarchy.Eval(ctx, child, v)
				case <-ctx.Done():
					return hierarchy.Attempt{}, ctx.Err()
				}
			}, activity.RegisterOptions{Name: "Eval"})
			if err := w.Start(); err != nil {
				t.Fatal(err)
			}
			defer w.Stop()
			defer close(release)
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: l.queue, TaskQueue: l.queue, WorkflowExecutionTimeout: time.Minute}, runtime.Partition, job)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			var leaf, attempt string
			if err := l.DB.QueryRowContext(l.ctx, "SELECT record->>'workflow',record->>'run' FROM partitions WHERE run_id=$1 AND path='0.0'", l.queue).Scan(&leaf, &attempt); err != nil {
				t.Fatal(err)
			}
			status := "canceled"
			if mode == "cancel" {
				err = l.temporal.CancelWorkflow(l.ctx, l.queue, run.GetRunID())
			} else {
				status = "running"
				err = l.temporal.TerminateWorkflow(l.ctx, l.queue, run.GetRunID(), "fixture root lost")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, execution := range []client.WorkflowRun{run, l.temporal.GetWorkflow(l.ctx, leaf, attempt)} {
				err := execution.Get(l.ctx, nil)
				var terminated *temporal.TerminatedError
				if mode == "cancel" && !temporal.IsCanceledError(err) || mode == "terminate" && !errors.As(err, &terminated) {
					t.Fatal(err)
				}
			}
			var count int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM partitions WHERE run_id=$1 AND record->>'status'=$2", l.queue, status).Scan(&count); err != nil || count != 2 {
				t.Fatal(count, err)
			}
			t.Logf("%s: closed root and leaf, %d records still say %s", mode, count, status)
		})
	}
}
