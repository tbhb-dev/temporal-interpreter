package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

func TestFactoryCancel(t *testing.T) {
	for _, mode := range []string{"silent", "heartbeat", "changed", "writing", "writing-heartbeat", "paired", "paired-wait"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			id := l.queue
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			writing := mode == "writing" || mode == "writing-heartbeat"
			paired := mode == "paired" || mode == "paired-wait"
			heartbeat := mode == "heartbeat" || mode == "writing-heartbeat" || mode == "paired-wait"
			var task context.Context
			var token string
			entered, release := make(chan struct{}), make(chan struct{})
			returned := make(chan error, 1)
			invoke := func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				r, err := review.Execute(ctx, l.DB, id, c, nil, func(context.Context, review.Record) (review.Evidence, error) {
					if c.Activity != "BuildPatch" {
						return review.Evidence{Title: "fixture issue", Body: "fixture", Attempts: 1}, nil
					}
					task, token = ctx, c.Token
					if paired {
						activity.RecordHeartbeat(ctx, token)
					}
					close(entered)
					<-release
					return review.Evidence{Round: review.Round{Source: "late", Digest: "late", Patch: "late"}}, nil
				})
				if c.Activity == "BuildPatch" {
					if r.Superseded != (mode == "changed") {
						returned <- errors.New("unexpected supersession")
					} else {
						returned <- err
					}
				}
				return r, err
			}
			input := ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}
			run := startReservedTurn(t, l, "factory", input, invoke, release)
			select {
			case <-entered:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			var gate *sql.Tx
			if writing {
				var err error
				gate, err = l.DB.BeginTx(l.ctx, nil)
				must(err)
				defer gate.Rollback()
				var pid int
				must(gate.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
				_, err = gate.ExecContext(l.ctx, "LOCK TABLE review_effects IN SHARE MODE")
				must(err)
				must(l.DB.PingContext(l.ctx))
				close(release)
				waitForBlockedWriter(t, l.ctx, gate, pid)
			}
			req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/cancel", nil)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			l.api().ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body.String())
			}
			if err := run.Get(l.ctx, nil); !temporal.IsCanceledError(err) {
				t.Fatal(err)
			}
			var status string
			must(l.DB.QueryRowContext(l.ctx, "SELECT status FROM runs WHERE id=$1", id).Scan(&status))
			if status != "canceled" {
				t.Fatal(status)
			}
			if mode == "changed" {
				ok, err := review.Submit(l.ctx, l.DB, id, review.Change{ID: "push", Version: 2})
				must(err)
				if !ok {
					t.Fatal("missing version change")
				}
			}
			start := time.Now()
			if paired || heartbeat {
				activity.RecordHeartbeat(task, token)
				t.Logf("heartbeat returned after %s, task err=%v", time.Since(start), task.Err())
			}
			if heartbeat {
				select {
				case <-task.Done():
					t.Logf("cancellation observed after %s", time.Since(start))
				case <-time.After(15 * time.Second):
					t.Fatal("heartbeat did not cancel task")
				}
			}
			if !writing {
				close(release)
			}
			if writing && !heartbeat {
				must(gate.Commit())
			}
			select {
			case err := <-returned:
				if heartbeat {
					if !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				} else {
					must(err)
				}
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			if writing && heartbeat {
				must(gate.Commit())
			}
			var receipt bool
			must(l.DB.QueryRowContext(l.ctx, "SELECT EXISTS(SELECT FROM review_effects WHERE run_id=$1 AND token=$2)", id, token).Scan(&receipt))
			var state []byte
			var dirty, eligible bool
			must(l.DB.QueryRowContext(l.ctx, "SELECT state,dirty,EXISTS(SELECT FROM ("+pendingRecords+") q WHERE q.run_id=$1) FROM reviews WHERE run_id=$1", id).Scan(&state, &dirty, &eligible))
			var final review.Record
			must(json.Unmarshal(state, &final))
			f := final.Factory
			t.Logf("stage=%s pending=%t rounds=%d dirty=%t eligible=%t", final.Stage, f.Pending != "", len(f.Rounds), dirty, eligible)
			if eligible {
				t.Fatal("wake after cancellation")
			}
			saved := mode == "silent" || mode == "writing" || mode == "paired"
			if receipt != saved || dirty != (mode == "changed") {
				t.Fatal(receipt, dirty)
			}
			if saved {
				if final.Stage != "Testing" || f.Pending != "" || len(f.Rounds) != 1 || f.Latest().Patch != "late" {
					t.Fatal(final)
				}
			} else if len(f.Rounds) != 0 || f.Pending != token || (heartbeat && final.Stage != "Building") || (mode == "changed" && final.Stage != "Outdated") {
				t.Fatal(final)
			}
		})
	}
}
