package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

func (s *Store) RecordPartition(ctx context.Context, root string, r hierarchy.Record) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO partitions(run_id,step,path,record) VALUES($1,$2,$3,$4)
 ON CONFLICT(run_id,step,path) DO UPDATE SET record=excluded.record
 WHERE partitions.record->>'status'='running'`, root, r.Step, r.Path, body)
	return err
}

func launchPartition(ctx workflow.Context, j hierarchy.Job) workflow.ChildWorkflowFuture {
	opts := workflow.ChildWorkflowOptions{
		WorkflowID:               fmt.Sprintf("%s/step-%d/%s", j.Root, j.Step, j.Path),
		WorkflowExecutionTimeout: 10 * time.Minute,
		WaitForCancellation:      true,
		ParentClosePolicy:        enum.PARENT_CLOSE_POLICY_TERMINATE,
	}
	return workflow.ExecuteChildWorkflow(workflow.WithChildOptions(ctx, opts), Partition, j)
}

func hierarchyCall(ctx workflow.Context, p *ir.Program, r RunV2, c ir.Call) (ir.Value, error) {
	job, err := hierarchy.Plan(p, c, r.ID)
	if err != nil {
		return ir.Value{}, err
	}
	var result hierarchy.Result
	if err = launchPartition(ctx, job).Get(ctx, &result); err != nil {
		return ir.Value{}, err
	}
	return job.Output(result)
}

// Each node owns its descendants. The parent sees one completion per child.
// No result signal can arrive twice or outlive the parent.
func Partition(ctx workflow.Context, j hierarchy.Job) (result hierarchy.Result, err error) {
	opts := workflow.ActivityOptions{StartToCloseTimeout: 15 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3}}
	ctx = workflow.WithActivityOptions(ctx, opts)
	r := j.Record()
	info := workflow.GetInfo(ctx).WorkflowExecution
	r.Workflow, r.Run = info.ID, info.RunID
	var store *Store
	record := func(w workflow.Context) error {
		return workflow.ExecuteActivity(w, store.RecordPartition, j.Root, r).Get(w, nil)
	}
	defer func() {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			r.Status = "failed"
			if ctx.Err() != nil {
				r.Status = "canceled"
			}
			r.Result = &hierarchy.Result{Error: err.Error()}
		}
		done, cancel := workflow.NewDisconnectedContext(ctx)
		defer cancel()
		if save := record(done); err == nil {
			err = save
		}
	}()
	if err = record(ctx); err != nil {
		return result, err
	}
	subs := j.Split()
	parts, err := gather(ctx, subs, j.Slots)
	if err != nil {
		return result, err
	}
	child, input, out := j.Prepare(parts)
	if out.Error == "" {
		// Infrastructure retries cannot hide a failed transform. Recovery is a
		// separate, pinned graph applied only to the failed partition.
		for {
			var a hierarchy.Attempt
			if err = workflow.ExecuteActivity(ctx, hierarchy.Eval, child, input).Get(ctx, &a); err != nil {
				return result, err
			}
			r.Attempts = append(r.Attempts, a)
			if !j.NeedsRecovery(r) {
				break
			}
			child = j.Spec.Recovery
		}
	}
	return j.Finish(&r, out), nil
}

func gather(ctx workflow.Context, subs []hierarchy.Job, slots int) ([]hierarchy.Result, error) {
	if len(subs) == 0 {
		return nil, nil
	}
	work, cancel := workflow.WithCancel(ctx)
	defer cancel()
	// Drain started futures even on cancellation so a terminal trace never
	// races a parent's normal close. Never admit queued work after failure.
	drain, stop := workflow.NewDisconnectedContext(ctx)
	defer stop()
	sel := workflow.NewSelector(drain)
	parts := make([]hierarchy.Result, len(subs))
	active, next := 0, 0
	var failure error
	for {
		for ctx.Err() == nil && failure == nil && active < slots && next < len(subs) {
			i := next
			next++
			active++
			sel.AddFuture(launchPartition(work, subs[i]), func(f workflow.Future) {
				active--
				err := f.Get(drain, &parts[i])
				if failure != nil {
					return
				}
				if err != nil {
					failure = err
				} else if parts[i].Error != "" {
					failure = fmt.Errorf("%s", parts[i].Error)
				}
				if failure != nil {
					cancel()
				}
			})
		}
		if active == 0 {
			break
		}
		sel.Select(drain)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return parts, failure
}
