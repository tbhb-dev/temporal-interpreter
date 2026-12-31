package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/tbhb-dev/temporal-interpreter/examples"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Nothing consumes the Studio queue or modifies its tables. All activities
// in these tests use the same disposable schema as the submitting server.
func durabilityHost(t *testing.T) (context.Context, *server, string) {
	t.Helper()
	return durabilityHostFor(t, 100*time.Second)
}

func durabilityHostFor(t *testing.T, timeout time.Duration) (context.Context, *server, string) {
	t.Helper()
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("set DURABILITY_INTEGRATION=1 with local Compose running")
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)
	key := fmt.Sprintf("durable%d", time.Now().UnixNano())
	s := connectDurability(t, ctx, key)
	db := s.DB
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DROP SCHEMA " + key + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	if err := goose.Up(db, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	return ctx, s, key
}

// A disposable worker process can attach to a schema owned by the test.
func connectDurability(t *testing.T, ctx context.Context, key string) *server {
	t.Helper()
	st, err := runtime.Open(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	st.DB.Close()
	t.Cleanup(st.NATS.Close)
	db, err := sql.Open("pgx", "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable&search_path="+key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st.DB = db
	c, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return &server{Store: st, temporal: c}
}

func openQuestion(t *testing.T, ctx context.Context, s *server, id string) runtime.RunV2 {
	t.Helper()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = question.Open(ctx, tx, id, "durability", "Wait for a fixture command"); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err = tx.QueryRowContext(ctx, "SELECT input FROM runs WHERE id=$1", id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r := runtime.RunV2{ID: id, Definition: examples.Question}
	if err = ir.Decode(raw, &r.Input); err != nil {
		t.Fatal(err)
	}
	return r
}

func waitForPhase(t *testing.T, ctx context.Context, s *server, id, phase string, after int) int {
	t.Helper()
	for {
		var step int
		if err := s.DB.QueryRowContext(ctx, "SELECT coalesce(max(step),0) FROM events WHERE run_id=$1 AND phase=$2", id, phase).Scan(&step); err != nil {
			t.Fatal(err)
		}
		if step > after {
			return step
		}
		select {
		case <-ctx.Done():
			t.Fatal("no matching phase", phase, id, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Build two changes the first command. Its marker has to precede the old
// wait in history, otherwise an old instance could opt in on its next wake.
func questionBuild(build string, markers bool) func(workflow.Context, runtime.RunV2) (string, error) {
	return func(ctx workflow.Context, r runtime.RunV2) (string, error) {
		semantics := build
		if markers && build == "two" && workflow.GetVersion(ctx, "question-delay", workflow.DefaultVersion, 1) == workflow.DefaultVersion {
			semantics = "one"
		}
		if semantics == "two" {
			if err := workflow.Sleep(ctx, time.Second); err != nil {
				return "", err
			}
		}
		v, err := runtime.InterpretV2(ctx, r)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s/%s/%v", build, semantics, v.Data["stage"]), nil
	}
}

func TestQuestionUpgrade(t *testing.T) {
	for _, mode := range []string{"marker", "pinned"} {
		t.Run(mode, func(t *testing.T) {
			ctx, s, key := durabilityHost(t)
			start := func(build string) worker.Worker {
				var opts worker.Options
				if mode == "pinned" {
					opts.DeploymentOptions = worker.DeploymentOptions{UseVersioning: true, Version: worker.WorkerDeploymentVersion{DeploymentName: key, BuildID: build}, DefaultVersioningBehavior: workflow.VersioningBehaviorPinned}
				}
				w := worker.New(s.temporal, key, opts)
				w.RegisterWorkflowWithOptions(questionBuild(build, mode == "marker"), workflow.RegisterOptions{Name: "QuestionUpgrade"})
				w.RegisterActivity(s.BeginV2)
				w.RegisterActivity(s.Record)
				w.RegisterActivity(s.InvokeV2)
				if err := w.Start(); err != nil {
					t.Fatal(err)
				}
				if mode == "pinned" {
					t.Cleanup(w.Stop)
					h := s.temporal.WorkerDeploymentClient().GetHandle(key)
					// Registration follows the first worker poll.
					var err error
					for i := 0; i < 24; i++ {
						_, err = h.SetCurrentVersion(ctx, client.WorkerDeploymentSetCurrentVersionOptions{BuildID: build})
						if err == nil {
							break
						}
						time.Sleep(500 * time.Millisecond)
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				return w
			}
			begin := func(suffix string) client.WorkflowRun {
				id := key + suffix
				r := openQuestion(t, ctx, s, id)
				run, err := s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: key, WorkflowExecutionTimeout: 90 * time.Second}, "QuestionUpgrade", r)
				if err != nil {
					t.Fatal(err)
				}
				waitForPhase(t, ctx, s, id, "sleeping", 0)
				return run
			}
			finish := func(run client.WorkflowRun, want string) {
				id := run.GetID()
				if _, err := question.Submit(ctx, s.DB, id, question.Event{ID: "drop", Kind: "withdraw"}); err != nil {
					t.Fatal(err)
				}
				if err := s.temporal.SignalWorkflow(ctx, id, "", "wake", true); err != nil {
					t.Fatal(err)
				}
				var got string
				if err := run.Get(ctx, &got); err != nil {
					t.Fatal(err)
				}
				if got != want+"/Withdrawn" {
					t.Fatalf("got %s expected %s", got, want)
				}
				t.Log(id, got)
			}
			one := start("one")
			old := begin("-old")
			if mode == "marker" {
				one.Stop()
			}
			two := start("two")
			if mode == "marker" {
				defer two.Stop()
			}
			fresh := begin("-new")
			if mode == "marker" {
				finish(old, "two/one")
			} else {
				finish(old, "one/one")
			}
			finish(fresh, "two/two")
		})
	}
}
