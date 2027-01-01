package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

// Try backfilling a missing terminal event from the original object.
func TestCancelRepair(t *testing.T) {
	for _, mode := range []string{"before", "queued", "three-queued", "begin", "latest-event", "history-only", "after"} {
		t.Run(mode, func(t *testing.T) {
			queued := mode == "queued" || mode == "three-queued"
			during := !queued && mode != "before" && mode != "after"
			l := newLab(t)
			id := l.queue
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			input := openQuestion(t, l.ctx, l.server, id)
			entered, release := make(chan struct{}), make(chan struct{})
			var begins atomic.Int32
			begin := func(ctx context.Context, id string) (int, error) {
				n, err := l.BeginV2(ctx, id)
				if err == nil && begins.Add(1) == 2 && during {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return 0, ctx.Err()
					}
				}
				return n, err
			}
			w := worker.New(l.temporal, id, worker.Options{})
			w.RegisterWorkflow(runtime.InterpretV2)
			w.RegisterActivityWithOptions(begin, activity.RegisterOptions{Name: "BeginV2"})
			w.RegisterActivity(l.Record)
			w.RegisterActivity(l.InvokeV2)
			must(w.Start())
			defer w.Stop()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, runtime.InterpretV2, input)
			must(err)
			step := waitForPhase(t, l.ctx, l.server, id, "sleeping", 0)
			waitForTimer(t, l.ctx, l.temporal, id, run.GetRunID(), enum.EVENT_TYPE_TIMER_STARTED)
			l.exec(`CREATE FUNCTION lose_event() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'lost terminal event'; END $$;
 CREATE TRIGGER lose_event BEFORE INSERT ON events FOR EACH ROW WHEN (NEW.phase='canceled') EXECUTE FUNCTION lose_event()`)
			must(l.temporal.CancelWorkflow(l.ctx, id, run.GetRunID()))
			if err := run.Get(l.ctx, nil); !temporal.IsCanceledError(err) {
				t.Fatal(err)
			}
			l.exec("DROP TRIGGER lose_event ON events")
			obj, err := l.Objects.GetObject(l.ctx, "workflow-io", fmt.Sprintf("%s/%04d-canceled.json", id, step), minio.GetObjectOptions{})
			must(err)
			defer obj.Close()
			var old runtime.Event
			must(json.NewDecoder(obj).Decode(&old))
			if old.TemporalRun != run.GetRunID() || old.Phase != "canceled" || old.Run != id {
				t.Fatal(old)
			}
			fresh, err := question.Submit(l.ctx, l.DB, id, question.Event{ID: "reply", Kind: "answer", Version: 1, Author: "operator", Text: "yes", Source: "local", Present: true})
			must(err)
			if !fresh {
				t.Fatal("missing delivery")
			}
			if mode == "before" {
				must(l.Record(l.ctx, old))
			}
			l.temporal = wakeClient{l.temporal, id}
			if queued {
				count := 1
				if mode == "three-queued" {
					count = 3
				}
				drainCanceledWakes(t, l, old, count)
			} else {
				must(l.server.wake(l.ctx, id))
			}
			desc, err := l.temporal.DescribeWorkflowExecution(l.ctx, id, "")
			must(err)
			current := desc.WorkflowExecutionInfo.Execution.RunId
			if (current == old.TemporalRun) != (mode == "before") {
				t.Fatal(current, old.TemporalRun)
			}
			if during {
				select {
				case <-entered:
				case <-l.ctx.Done():
					t.Fatal(l.ctx.Err())
				}
				if mode == "latest-event" {
					var latest string
					must(l.DB.QueryRowContext(l.ctx, "SELECT payload->>'temporalRun' FROM events WHERE run_id=$1 ORDER BY step DESC LIMIT 1", id).Scan(&latest))
					if latest != old.TemporalRun {
						t.Fatal(latest)
					}
				}
				if mode == "history-only" {
					body, err := json.Marshal(old)
					must(err)
					l.exec("INSERT INTO events(run_id,step,phase,payload) VALUES ($1,$2,$3,$4)", id, step, old.Phase, body)
				} else {
					must(l.Record(l.ctx, old))
				}
				close(release)
			}
			if !queued && mode != "before" {
				must(l.temporal.GetWorkflow(l.ctx, id, current).Get(l.ctx, nil))
			}
			if mode == "after" {
				must(l.Record(l.ctx, old))
			}
			var status, stage string
			var completed, canceled int
			must(l.DB.QueryRowContext(l.ctx, `SELECT status,state->>'stage',
 (SELECT count(*) FROM events WHERE run_id=$1 AND phase='completed' AND payload->>'temporalRun'=$2),
 (SELECT count(*) FROM events WHERE run_id=$1 AND phase='canceled' AND payload->>'temporalRun'=$3)
 FROM runs JOIN questions ON id=run_id WHERE id=$1`, id, current, old.TemporalRun).Scan(&status, &stage, &completed, &canceled))
			t.Logf("status=%s stage=%s completed=%d canceled=%d", status, stage, completed, canceled)
			want := "canceled"
			if mode == "after" || mode == "history-only" {
				want = "completed"
			}
			if canceled != 1 || status != want {
				t.Fatal(status, canceled)
			}
			if queued || mode == "before" {
				var dirty, pending bool
				must(l.DB.QueryRowContext(l.ctx, "SELECT dirty,state->>'pending' FROM questions WHERE run_id=$1", id).Scan(&dirty, &pending))
				if !dirty || !pending || begins.Load() != 1 {
					t.Fatal(dirty, pending, begins.Load())
				}
				if completed != 0 || stage != "Open" {
					t.Fatal(completed, stage)
				}
				return
			}
			if completed != 1 || stage != "Answered" {
				t.Fatal(completed, stage)
			}
			fresh, err = question.Submit(l.ctx, l.DB, id, question.Event{ID: "second", Kind: "answer", Version: 1, Base: 1, Author: "operator", Text: "changed", Source: "local", Present: true})
			must(err)
			var eligible bool
			must(l.DB.QueryRowContext(l.ctx, "SELECT EXISTS(SELECT FROM ("+pendingRecords+") q WHERE run_id=$1)", id).Scan(&eligible))
			if !fresh || eligible != (want == "completed") {
				t.Fatal(fresh, eligible)
			}

		})
	}
}

// Nest the reads so each observer sees a dirty row. Repair once at the
// innermost boundary and deliver each RPC after the preceding run closes.
func drainCanceledWakes(t *testing.T, l *lab, old runtime.Event, count int) {
	t.Helper()
	seen := map[string]bool{old.TemporalRun: true}
	var deliver func(int)
	deliver = func(n int) {
		if n == 0 {
			if err := l.Record(l.ctx, old); err != nil {
				t.Fatal(err)
			}
			return
		}
		s := *l.server
		s.temporal = delayedQuestion{l.temporal, func() { deliver(n - 1) }}
		if err := s.wake(l.ctx, l.queue); err != nil {
			t.Fatal(err)
		}
		d, err := l.temporal.DescribeWorkflowExecution(l.ctx, l.queue, "")
		if err != nil {
			t.Fatal(err)
		}
		run := d.WorkflowExecutionInfo.Execution.RunId
		if seen[run] {
			t.Fatal("reused execution", run)
		}
		seen[run] = true
		if err := l.temporal.GetWorkflow(l.ctx, l.queue, run).Get(l.ctx, nil); !temporal.IsCanceledError(err) {
			t.Fatal(err)
		}
		var events int
		if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM events WHERE run_id=$1 AND payload->>'temporalRun'=$2", l.queue, run).Scan(&events); err != nil || events != 0 {
			t.Fatal(events, err)
		}
	}
	deliver(count)
	t.Logf("late starts=%d", len(seen)-1)
	if len(seen) != count+1 {
		t.Fatal(len(seen))
	}
}
