package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

type cleanupReport struct {
	Cause   string
	Errors  []string
	Pending []string
}

// Each resource belongs exclusively to one run. Unwind a dependency chain,
// stopping before the parent if a child still needs attention.
func disposableWorkspace(ctx workflow.Context, mode string) (err error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}})
	var undo []string
	defer func() {
		if err == nil {
			return
		}
		detached, stop := workflow.NewDisconnectedContext(ctx)
		defer stop()
		report := cleanupReport{Cause: err.Error(), Pending: undo}
		for len(report.Pending) > 0 {
			op := report.Pending[0]
			var failure error
			for attempt := 1; attempt <= 2; attempt++ {
				failure = workflow.ExecuteActivity(detached, "resource", op, attempt).Get(detached, nil)
				if failure == nil {
					report.Pending = report.Pending[1:]
					break
				}
				report.Errors = append(report.Errors, failure.Error())
			}
			if failure != nil {
				break
			}
		}
		if temporal.IsCanceledError(err) {
			err = temporal.NewCanceledError(report)
			return
		}
		err = temporal.NewNonRetryableApplicationError("workspace setup failed", "Setup", err, report)
	}()
	undo = []string{"rmdir"}
	if err = workflow.ExecuteActivity(ctx, "resource", "mkdir", 1).Get(ctx, nil); err != nil {
		return err
	}
	undo = append([]string{"unlink"}, undo...)
	if mode != "before" {
		if err = workflow.ExecuteActivity(ctx, "resource", "write", 1).Get(ctx, nil); err != nil {
			return err
		}
	}
	// A side-effect-free barrier lets the driver cancel between operations.
	if err = workflow.ExecuteActivity(ctx, "resource", "ready", 1).Get(ctx, nil); err != nil {
		return err
	}
	return workflow.Await(ctx, func() bool { return false })
}

func TestWorkspaceCompensation(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal")
	}
	tc, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	for _, test := range []struct {
		mode, trace, reason string
		failures            int
	}{
		{"before", "mkdir ready unlink rmdir", "", 0},
		{"after", "mkdir write ready unlink rmdir", "", 0},
		{"lost-create", "mkdir write unlink rmdir", "", 0},
		{"lost-unlink", "mkdir write unlink unlink rmdir", "unlink acknowledgment lost", 1},
		{"lost-rmdir", "mkdir write unlink rmdir rmdir", "rmdir acknowledgment lost", 1},
		{"blocked", "mkdir write unlink unlink", "cleanup denied", 2},
		{"cancel-blocked", "mkdir write ready unlink unlink", "cleanup denied", 2},
	} {
		mode := test.mode
		canceled := mode == "before" || mode == "after" || mode == "cancel-blocked"
		blocked := mode == "blocked" || mode == "cancel-blocked"
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			key := fmt.Sprintf("compensation-%d", time.Now().UnixNano())
			dir := filepath.Join(t.TempDir(), "workspace")
			file := filepath.Join(dir, "checkout")
			ready := make(chan struct{}, 1)
			trace := make(chan string, 12)
			w := worker.New(tc, key, worker.Options{})
			w.RegisterWorkflow(disposableWorkspace)
			w.RegisterActivityWithOptions(func(_ context.Context, op string, attempt int) error {
				trace <- op
				switch op {
				case "mkdir":
					return os.Mkdir(dir, 0700)
				case "write":
					if err := os.WriteFile(file, []byte(key), 0600); err != nil {
						return err
					}
					if !canceled {
						return errors.New("create acknowledgment lost")
					}
				case "ready":
					ready <- struct{}{}
				case "unlink", "rmdir":
					path := file
					if op == "rmdir" {
						path = dir
					} else if blocked {
						return errors.New("cleanup denied")
					}
					err := os.Remove(path)
					if errors.Is(err, os.ErrNotExist) {
						return nil
					}
					if err != nil {
						return err
					}
					if mode == "lost-"+op && attempt == 1 {
						return errors.New(op + " acknowledgment lost")
					}
				default:
					return fmt.Errorf("unknown operation %s", op)
				}
				return nil
			}, activity.RegisterOptions{Name: "resource"})
			if err := w.Start(); err != nil {
				t.Fatal(err)
			}
			defer w.Stop()
			run, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: 30 * time.Second}, disposableWorkspace, mode)
			if err != nil {
				t.Fatal(err)
			}

			if canceled {
				select {
				case <-ready:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if err := tc.CancelWorkflow(ctx, key, run.GetRunID()); err != nil {
					t.Fatal(err)
				}
			}
			err = run.Get(ctx, nil)
			var report cleanupReport
			var ce *temporal.CanceledError
			var ae *temporal.ApplicationError
			if canceled {
				if !errors.As(err, &ce) || ce.Details(&report) != nil || !strings.Contains(report.Cause, "canceled") {
					t.Fatal(err, report)
				}
			} else if !errors.As(err, &ae) || ae.Type() != "Setup" || ae.Details(&report) != nil || !strings.Contains(report.Cause, "create acknowledgment lost") {
				t.Fatal(err, report)
			}
			var pending []string
			if blocked {
				pending = []string{"unlink", "rmdir"}
				if data, err := os.ReadFile(file); err != nil || string(data) != key {
					t.Fatal(string(data), err)
				}
			} else {
				if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("workspace survived", err)
				}
			}
			var got []string
			for len(trace) > 0 {
				got = append(got, <-trace)
			}
			if strings.Join(got, " ") != test.trace || !slices.Equal(report.Pending, pending) || len(report.Errors) != test.failures {
				t.Fatal(got, report)
			}
			for _, e := range report.Errors {
				if !strings.Contains(e, test.reason) {
					t.Fatal(e)
				}
			}
			t.Logf("operations=%v errors=%d pending=%v", got, len(report.Errors), report.Pending)
		})
	}
}
