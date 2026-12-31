package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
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

// Terminate a disposable submitting process at the exact RPC boundary.
// Only the test worker polls the test queue.
func TestStartRecovery(t *testing.T) {
	if key := os.Getenv("DURABILITY_START_CHILD"); key != "" {
		if os.Getenv("DURABILITY_INTEGRATION") != "1" || !regexp.MustCompile("^durable[0-9]+$").MatchString(key) {
			t.Fatal("invalid test schema")
		}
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
	for _, stage := range []string{"before", "after"} {
		id := key + stage
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStartRecovery$")
		cmd.Env = append(os.Environ(), "DURABILITY_START_CHILD="+key, "DURABILITY_START_FAULT="+stage)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 71 {
			t.Fatalf("host exit %v: %s", err, out)
		}
		var pending bool
		if err = s.DB.QueryRowContext(ctx, "SELECT start_pending FROM runs WHERE id=$1", id).Scan(&pending); err != nil || !pending {
			t.Fatal(pending, err)
		}
		var accepted string
		if stage == "after" {
			info, err := s.temporal.DescribeWorkflowExecution(ctx, id, "")
			if err != nil {
				t.Fatal(err)
			}
			accepted = info.WorkflowExecutionInfo.Execution.RunId
		}
		if err = s.wake(ctx, id); err != nil {
			t.Fatal(err)
		}
		info, err := s.temporal.DescribeWorkflowExecution(ctx, id, "")
		if err != nil {
			t.Fatal(err)
		}
		if accepted != "" && info.WorkflowExecutionInfo.Execution.RunId != accepted {
			t.Fatal("second execution")
		}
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
		if err := s.wake(ctx, id); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM events e JOIN runs r ON e.run_id=r.id
 WHERE r.id=$1 AND NOT r.start_pending AND r.status='completed' AND e.phase='completed'`, id).Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
	}
}
