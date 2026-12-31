package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

const oneStep = `{"version":2,"name":"Start receipt","input":"Empty","types":{"Empty":{"record":{}}},"entry":{"to":"done"},"budget":1,"nodes":[{"id":"done","kind":"end","input":"Empty"}]}`

type crashClient struct {
	client.Client
	queue, crash string
}

func (c crashClient) ExecuteWorkflow(ctx context.Context, opts client.StartWorkflowOptions, w any, args ...any) (client.WorkflowRun, error) {
	opts.TaskQueue = c.queue
	opts.WorkflowExecutionTimeout = 90 * time.Second
	if c.crash == "before" {
		os.Exit(71)
	}
	r, err := c.Client.ExecuteWorkflow(ctx, opts, w, args...)
	if c.crash == "after" && err == nil {
		os.Exit(71)
	}
	return r, err
}

// Hold the RPC until two sweepers have both read the pending receipt.
type overlappingStarts struct {
	client.Client
	arrivals atomic.Int32
	ready    chan struct{}
	ids      chan string
}

func (c *overlappingStarts) ExecuteWorkflow(ctx context.Context, opts client.StartWorkflowOptions, w any, args ...any) (client.WorkflowRun, error) {
	if c.arrivals.Add(1) == 2 {
		close(c.ready)
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ready:
	}
	run, err := c.Client.ExecuteWorkflow(ctx, opts, w, args...)
	if err == nil {
		c.ids <- run.GetRunID()
	}
	return run, err
}

// Terminate a disposable submitting process at the exact RPC boundary.
// Only the test worker polls the test queue.
func TestStartRecovery(t *testing.T) {
	if key := crashSchema(t); key != "" {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		db, err := sql.Open("pgx", "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable&search_path="+key)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		c, err := client.Dial(client.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		stage := os.Getenv("DURABILITY_START_FAULT")
		s := server{Store: &runtime.Store{DB: db}, temporal: crashClient{c, key, stage}}
		rev, err := s.saveRaw(ctx, []byte(oneStep))
		if err != nil {
			t.Fatal(err)
		}
		err = s.startV2(ctx, key+stage, rev, []byte(oneStep), ir.Value{Tag: "Empty", Data: map[string]any{}}, "fixture")
		t.Fatal("expected simulated host loss", err)
	}
	ctx, s, key := durabilityHost(t)
	s.temporal = crashClient{s.temporal, key, ""}
	runs := map[string]string{}
	for _, stage := range []string{"before", "after"} {
		id := key + stage
		crashProcess(t, ctx, key, stage, "TestStartRecovery")
		runs[stage] = recoverStart(t, ctx, s, id, stage)
	}
	w := worker.New(s.temporal.(crashClient).Client, key, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(s.Record)
	w.RegisterActivity(s.BeginV2)
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	for _, stage := range []string{"before", "after"} {
		id := key + stage
		if err := s.temporal.GetWorkflow(ctx, id, "").Get(ctx, nil); err != nil {
			t.Fatal(err)
		}
		checkStartCompleted(t, ctx, s, id, runs[stage])
	}
}

// No poller consumes the target queue until both submissions return.
func recoverStart(t *testing.T, ctx context.Context, s *server, want, stage string) string {
	t.Helper()
	var id string
	if err := s.DB.QueryRowContext(ctx, "SELECT run_id FROM ("+pendingRecords+") pending ORDER BY updated LIMIT 1").Scan(&id); err != nil || id != want {
		t.Fatalf("pending scan found %q, want %q: %v", id, want, err)
	}
	var accepted string
	if stage == "before" {
		var missing *serviceerror.NotFound
		if _, err := s.temporal.DescribeWorkflowExecution(ctx, id, ""); !errors.As(err, &missing) {
			t.Fatal("unexpected execution before dispatch", err)
		}
	} else {
		info, err := s.temporal.DescribeWorkflowExecution(ctx, id, "")
		if err != nil {
			t.Fatal(err)
		}
		accepted = info.WorkflowExecutionInfo.Execution.RunId
	}
	pair := &overlappingStarts{Client: s.temporal, ready: make(chan struct{}), ids: make(chan string, 2)}
	restarted := server{Store: s.Store, temporal: pair}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- restarted.wake(ctx, id) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	info, err := s.temporal.DescribeWorkflowExecution(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	actual := info.WorkflowExecutionInfo.Execution.RunId
	if len(pair.ids) != 2 || <-pair.ids != actual || <-pair.ids != actual || (accepted != "" && actual != accepted) {
		t.Fatal("sweepers did not converge on a single execution")
	}
	return actual
}

func checkStartCompleted(t *testing.T, ctx context.Context, s *server, id, run string) {
	t.Helper()
	if err := s.wake(ctx, id); err != nil {
		t.Fatal(err)
	}
	info, err := s.temporal.DescribeWorkflowExecution(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if info.WorkflowExecutionInfo.Execution.RunId != run {
		t.Fatal("a late sweep started another run")
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM events e JOIN runs r ON e.run_id=r.id
 WHERE r.id=$1 AND NOT r.start_pending AND r.status='completed' AND e.phase='completed'`, id).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func crashSchema(t *testing.T) string {
	t.Helper()
	key := os.Getenv("DURABILITY_START_CHILD")
	if key != "" && (os.Getenv("DURABILITY_INTEGRATION") != "1" || !regexp.MustCompile("^durable[0-9]+$").MatchString(key)) {
		t.Fatal("invalid test schema")
	}
	return key
}

func crashProcess(t *testing.T, ctx context.Context, key, stage, test string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+test+"$")
	cmd.Env = append(os.Environ(), "DURABILITY_START_CHILD="+key, "DURABILITY_START_FAULT="+stage)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 71 {
		t.Fatalf("host exit %v: %s", err, out)
	}
}

// A canceled start must stay canceled even if a submitter already read
// the pending row and its RPC reaches Temporal after our cancellation.
func TestCancelStart(t *testing.T) {
	ctx, s, key := durabilityHost(t)
	w := worker.New(s.temporal, key, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(s.Record)
	w.RegisterActivity(s.BeginV2)
	w.RegisterActivity(s.CancelBeginV2)
	s.temporal = crashClient{s.temporal, key, ""}
	for _, stage := range []string{"before", "after"} {
		id := key + stage
		crashProcess(t, ctx, key, stage, "TestStartRecovery")
		for range 2 {
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/cancel", nil)
			req.Header.Set("Content-Type", "application/json")
			s.api().ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("%s: %d %s", stage, rec.Code, rec.Body.String())
			}
			if err := s.wake(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		if stage == "before" {
			_, err := s.temporal.DescribeWorkflowExecution(ctx, id, "")
			var missing *serviceerror.NotFound
			if !errors.As(err, &missing) {
				t.Fatalf("sweep started canceled run: %v", err)
			}
			r := runtime.RunV2{ID: id, Definition: []byte(oneStep), Input: ir.Value{Tag: "Empty", Data: map[string]any{}}}
			if _, err = s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id}, runtime.InterpretV2, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	for _, stage := range []string{"before", "after"} {
		id := key + stage
		if err := s.temporal.GetWorkflow(ctx, id, "").Get(ctx, nil); !temporal.IsCanceledError(err) {
			t.Fatal(stage, err)
		}
		var canceled bool
		if err := s.DB.QueryRowContext(ctx, `SELECT status='canceled' AND NOT start_pending AND NOT EXISTS
(SELECT FROM events WHERE run_id=$1) FROM runs WHERE id=$1`, id).Scan(&canceled); err != nil || !canceled {
			t.Fatal(stage, canceled, err)
		}
	}
}

func TestCancelDuringBegin(t *testing.T) {
	ctx, s, key := durabilityHost(t)
	w := worker.New(s.temporal, key, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(s.Record)
	w.RegisterActivity(s.CancelBeginV2)
	committed := make(chan struct{}, 1)
	release := make(chan struct{})
	w.RegisterActivityWithOptions(func(task context.Context, id string) (int, error) {
		offset, err := s.BeginV2(task, id)
		if err != nil {
			return 0, err
		}
		committed <- struct{}{}
		<-release
		return offset, nil
	}, activity.RegisterOptions{Name: "BeginV2"})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	defer close(release)
	s.temporal = crashClient{s.temporal, key, ""}
	raw := []byte(oneStep)
	rev, err := s.saveRaw(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.startV2(ctx, key, rev, raw, ir.Value{Tag: "Empty", Data: map[string]any{}}, "fixture"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-committed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err = s.cancelRun(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err = s.temporal.GetWorkflow(ctx, key, "").Get(ctx, nil); !temporal.IsCanceledError(err) {
		t.Fatal(err)
	}
	var status string
	var steps int
	err = s.DB.QueryRowContext(ctx, `SELECT status,(SELECT count(*) FROM events WHERE run_id=$1 AND step>0) FROM runs WHERE id=$1`, key).Scan(&status, &steps)
	if err != nil || status != "canceled" || steps != 0 {
		t.Fatal("Temporal canceled, projection:", status, steps, err)
	}
}
