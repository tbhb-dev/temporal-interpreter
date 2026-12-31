package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/failsafe-go/failsafe-go"
	"github.com/failsafe-go/failsafe-go/retrypolicy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

func capacityLoad(ctx workflow.Context, queue string) (int, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{TaskQueue: queue, StartToCloseTimeout: 10 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}})
	var batch [4]workflow.Future
	for i := range batch {
		batch[i] = workflow.ExecuteActivity(ctx, "provider", i)
	}
	failures := 0
	for _, f := range batch {
		if err := f.Get(ctx, nil); err != nil {
			if !temporal.IsTimeoutError(err) {
				return 0, err
			}
			failures++
		}
	}
	return failures, nil
}

func capacityWorker(t *testing.T, c client.Client, queue, url string, s *server) {
	t.Helper()
	w := worker.New(c, queue, worker.Options{MaxConcurrentActivityExecutionSize: 2})
	if s != nil {
		w.RegisterWorkflow(runtime.InterpretV2)
		w.RegisterWorkflow(capacityLoad)
		w.RegisterActivity(s.BeginV2)
		w.RegisterActivity(s.Record)
		w.RegisterActivity(s.InvokeV2)
	}
	busy := errors.New("busy")
	retry := retrypolicy.NewBuilder[any]().HandleErrors(busy).WithMaxAttempts(2).WithDelay(10 * time.Millisecond).Build()
	w.RegisterActivityWithOptions(func(ctx context.Context, i int) error {
		return failsafe.With(retry).WithContext(ctx).Run(func() error {
			req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/%d", url, i), nil)
			if err != nil {
				return err
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			res.Body.Close()
			if res.StatusCode == 503 {
				return busy
			}
			if res.StatusCode != 200 {
				return fmt.Errorf("unexpected response %d", res.StatusCode)
			}
			return nil
		})
	}, activity.RegisterOptions{Name: "provider"})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Stop)
}

// A private activity worker exits without completing either HTTP call.
func TestCapacityChild(t *testing.T) {
	queue := os.Getenv("CAPACITY_CHILD_QUEUE")
	if !strings.HasPrefix(queue, "durable") || !strings.HasPrefix(os.Getenv("CAPACITY_CHILD_URL"), "http://127.0.0.1:") {
		t.Skip("child only")
	}
	c, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	capacityWorker(t, c, queue, os.Getenv("CAPACITY_CHILD_URL"), nil)
	var b [1]byte
	if _, err := os.Stdin.Read(b[:]); err != nil || b[0] != 'x' {
		t.Fatal(err)
	}
	os.Exit(72)
}

func TestProviderCapacity(t *testing.T) {
	for _, mode := range []string{"shared", "isolated", "loss"} {
		t.Run(mode, func(t *testing.T) {
			ctx, s, key := durabilityHost(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			var calls [4]atomic.Int32
			var active, peak atomic.Int32
			entered := make(chan struct{}, 4)
			exited := make(chan struct{}, 4)
			held := make(chan struct{})
			release := sync.OnceFunc(func() { close(held) })
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if len(r.URL.Path) != 2 || r.URL.Path[1] < '0' || r.URL.Path[1] > '3' {
					http.NotFound(w, r)
					return
				}
				i := int(r.URL.Path[1] - '0')
				if calls[i].Add(1) == 1 {
					w.WriteHeader(503)
					return
				}
				n := active.Add(1)
				for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
				}
				defer func() { active.Add(-1); exited <- struct{}{} }()
				entered <- struct{}{}
				select {
				case <-held:
				case <-r.Context().Done():
				}
			}))
			defer srv.Close()
			defer release()
			queue := key + "-provider"
			capacityWorker(t, s.temporal, key, srv.URL, s)
			var crash func()
			switch mode {
			case "shared":
				queue = key
			case "isolated":
				capacityWorker(t, s.temporal, queue, srv.URL, nil)
			case "loss":
				child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCapacityChild$")
				child.Env = append(os.Environ(), "CAPACITY_CHILD_QUEUE="+queue, "CAPACITY_CHILD_URL="+srv.URL)
				in, err := child.StdinPipe()
				must(err)
				defer in.Close()
				must(child.Start())
				crash = func() {
					_, err := in.Write([]byte("x"))
					must(err)
					var exit *exec.ExitError
					if !errors.As(child.Wait(), &exit) || exit.ExitCode() != 72 {
						t.Fatal("unexpected worker exit", exit)
					}
				}
			}
			r := openQuestion(t, ctx, s, key)
			start := func(id string, w any, arg any) client.WorkflowRun {
				run, err := s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: key, WorkflowExecutionTimeout: 60 * time.Second}, w, arg)
				must(err)
				return run
			}
			q := start(key, runtime.InterpretV2, r)
			waitForPhase(t, ctx, s, key, "sleeping", 0)
			load := start(key+"-load", capacityLoad, queue)
			waitTwo := func(ch chan struct{}) {
				for range 2 {
					select {
					case <-ch:
					case <-time.After(15 * time.Second):
						t.Fatal("provider barrier timed out")
					}
				}
			}
			waitTwo(entered)
			if mode == "loss" {
				crash()
				waitTwo(exited)
			}
			before := time.Now()
			fresh, err := question.Submit(ctx, s.DB, key, question.Event{ID: "answer", Kind: "answer", Version: 1, Author: "operator", Text: "fixture", Source: "local", Present: true})
			must(err)
			if !fresh {
				t.Fatal("duplicate answer")
			}
			committed := time.Now()
			must(s.temporal.SignalWorkflow(ctx, key, "", "wake", true))
			if mode == "shared" {
				// Hold both slots after the wake so the queue delay has a known floor.
				for {
					desc, err := s.temporal.DescribeWorkflowExecution(ctx, key, q.GetRunID())
					must(err)
					if len(desc.PendingActivities) > 0 && desc.PendingActivities[0].State == enum.PENDING_ACTIVITY_STATE_SCHEDULED {
						break
					}
					if active.Load() != 2 {
						t.Fatal("load drained before Question queued")
					}
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(time.Second)
				release()
			}
			var out ir.Value
			must(q.Get(ctx, &out))
			elapsed := time.Since(committed)
			if out.Data["stage"] != "Answered" {
				t.Fatal(out)
			}
			if mode == "isolated" && active.Load() != 2 {
				t.Fatal("lost overlap")
			}
			if mode == "loss" {
				capacityWorker(t, s.temporal, queue, srv.URL, nil)
			}
			release()
			var failures int
			must(load.Get(ctx, &failures))
			if (mode == "loss" && failures != 2) || (mode != "loss" && failures != 0) || peak.Load() != 2 {
				t.Fatal(failures, peak.Load())
			}
			for i := range calls {
				if calls[i].Load() != 2 {
					t.Fatal(i, calls[i].Load())
				}
			}
			queueLag := func(run client.WorkflowRun) time.Duration {
				it := s.temporal.GetWorkflowHistory(ctx, run.GetID(), run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
				times := map[int64]time.Time{}
				var maxLag time.Duration
				for it.HasNext() {
					e, err := it.Next()
					must(err)
					if e.GetActivityTaskScheduledEventAttributes() != nil {
						times[e.EventId] = e.EventTime.AsTime()
					}
					if a := e.GetActivityTaskStartedEventAttributes(); a != nil {
						maxLag = max(maxLag, e.EventTime.AsTime().Sub(times[a.ScheduledEventId]))
					}
				}
				return maxLag
			}
			questionLag := queueLag(q)
			if mode == "shared" && questionLag < time.Second {
				t.Fatal("missing queue delay", questionLag)
			}
			t.Logf("commit=%v answer=%v maxQuestionQueue=%v maxProviderQueue=%v peak=%d requests=8 timedOut=%d", committed.Sub(before), elapsed, questionLag, queueLag(load), peak.Load(), failures)
		})
	}
}
