package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

func TestFactoryCancel(t *testing.T) {
	for _, tc := range []struct {
		name, guard                  string
		writing, paired, wait, saved bool
		failures                     int
	}{
		{name: "silent", saved: true},
		{name: "heartbeat", wait: true},
		{name: "changed"},
		{name: "writing", writing: true, saved: true},
		{name: "writing-heartbeat", writing: true, wait: true},
		{name: "paired", paired: true, saved: true},
		{name: "paired-wait", paired: true, wait: true},
		{name: "snapshot", guard: "plain", writing: true, saved: true},
		{name: "key-share", guard: "FOR KEY SHARE", writing: true, saved: true},
		{name: "share", guard: "FOR SHARE", writing: true, saved: true},
		{name: "closed-first", guard: "FOR SHARE"},
		{name: "retry-close", guard: "FOR SHARE", failures: 1},
		{name: "lost-close", guard: "FOR SHARE", failures: 3, saved: true},
	} {
		mode := tc.name
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			id := l.queue
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			writing, paired, heartbeat := tc.writing, tc.paired, tc.wait
			var step int
			var task context.Context
			var token string
			entered, release := make(chan struct{}), make(chan struct{})
			returned := make(chan error, 1)
			invoke := func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				r, err := review.Execute(ctx, l.DB, id, c, nil, func(context.Context, review.Record) (review.Evidence, error) {
					if c.Activity != "BuildPatch" {
						return review.Evidence{Title: "fixture issue", Body: "fixture", Attempts: 1}, nil
					}
					task, token, step = ctx, c.Token, c.Step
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
			// Install only after the reservation, in this test's private schema.
			if tc.failures > 0 {
				l.exec(fmt.Sprintf(`CREATE SEQUENCE close_calls;
 CREATE FUNCTION fail_close() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 IF nextval('close_calls') <= %d THEN RAISE EXCEPTION 'fixture close failure'; END IF;
 RETURN NEW;
 END $$;
 CREATE TRIGGER fail_close BEFORE UPDATE ON runs FOR EACH ROW WHEN (NEW.status='canceled') EXECUTE FUNCTION fail_close()`, tc.failures))
			}
			if tc.guard != "" {
				guard := " " + tc.guard
				if tc.guard == "plain" {
					guard = ""
				}
				l.exec(`CREATE FUNCTION guard_patch() RETURNS trigger LANGUAGE plpgsql AS $$
 DECLARE phase text;
 BEGIN
 SELECT status INTO STRICT phase FROM runs WHERE id=NEW.run_id` + guard + `;
 IF phase='canceled' THEN RAISE EXCEPTION 'fixture closed run'; END IF;
 RETURN NEW;
 END $$;
 CREATE TRIGGER guard_patch BEFORE UPDATE ON reviews FOR EACH ROW EXECUTE FUNCTION guard_patch()`)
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
			if mode == "share" {
				// Receipt waits on the test. Record must now wait on the receipt writer.
				var writer int
				must(gate.QueryRowContext(l.ctx, `SELECT pid FROM pg_locks WHERE relation='review_effects'::regclass AND NOT granted AND mode='RowExclusiveLock'`).Scan(&writer))
				_, err := gate.ExecContext(l.ctx, "SELECT pg_stat_clear_snapshot()")
				must(err)
				waitForBlockedWriter(t, l.ctx, gate, writer)
				must(gate.Commit())
			}
			if err := run.Get(l.ctx, nil); !temporal.IsCanceledError(err) {
				t.Fatal(err)
			}
			var status string
			must(l.DB.QueryRowContext(l.ctx, "SELECT status FROM runs WHERE id=$1", id).Scan(&status))
			if tc.failures > 0 {
				var attempts, events int
				must(l.DB.QueryRowContext(l.ctx, "SELECT last_value,(SELECT count(*) FROM events WHERE run_id=$1 AND phase='canceled') FROM close_calls", id).Scan(&attempts, &events))
				key := fmt.Sprintf("%s/%04d-canceled.json", id, step)
				obj, err := l.Objects.GetObject(l.ctx, "workflow-io", key, minio.GetObjectOptions{})
				must(err)
				defer obj.Close()
				var e runtime.Event
				must(json.NewDecoder(obj).Decode(&e))
				t.Logf("attempts=%d status=%s events=%d object=%s", attempts, status, events, e.Phase)
				wantEvents := 1
				if mode == "lost-close" {
					wantEvents = 0
				}
				if attempts != min(tc.failures+1, 3) || events != wantEvents || e.Phase != "canceled" || e.TemporalRun != run.GetRunID() {
					t.Fatal(attempts, events, e)
				}
			}
			wantStatus := "canceled"
			if mode == "lost-close" {
				wantStatus = "running"
			}
			if status != wantStatus {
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
			if writing && !heartbeat && mode != "share" {
				must(gate.Commit())
			}
			select {
			case err := <-returned:
				if mode == "closed-first" || mode == "retry-close" {
					if err == nil || !strings.Contains(err.Error(), "fixture closed run") {
						t.Fatal(err)
					}
				} else if heartbeat {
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
			saved := tc.saved
			if receipt != saved || dirty != (mode == "changed") {
				t.Fatal(receipt, dirty)
			}
			if saved {
				if final.Stage != "Testing" || f.Pending != "" || len(f.Rounds) != 1 || f.Latest().Patch != "late" {
					t.Fatal(final)
				}
			} else if len(f.Rounds) != 0 || f.Pending != token || (mode != "changed" && final.Stage != "Building") || (mode == "changed" && final.Stage != "Outdated") {
				t.Fatal(final)
			}
			if tc.failures > 0 {
				// Only the builder was meant to be guarded. Restore normal writes before delivery.
				l.exec("DROP TRIGGER guard_patch ON reviews; DROP TRIGGER fail_close ON runs")
				checkVersionWake(t, l, run.GetRunID(), mode == "lost-close")
			}

		})
	}
}

func checkVersionWake(t *testing.T, l *lab, original string, restarted bool) {
	t.Helper()
	s := *l.server
	s.temporal = wakeClient{l.temporal, l.queue}
	var latest string
	for _, fresh := range []bool{true, false} {
		req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+l.queue+"/review", strings.NewReader(`{"id":"push","version":2}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.api().ServeHTTP(rec, req)
		var ack struct {
			Accepted bool `json:"accepted"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &ack) != nil || ack.Accepted != fresh {
			t.Fatal(rec.Code, rec.Body.String())
		}
		desc, err := s.temporal.DescribeWorkflowExecution(l.ctx, l.queue, "")
		if err != nil {
			t.Fatal(err)
		}
		runID := desc.WorkflowExecutionInfo.Execution.RunId
		if (runID != original) != restarted || (!fresh && runID != latest) {
			t.Fatal(original, latest, runID)
		}
		latest = runID
		if fresh && restarted {
			var out ir.Value
			if err := s.temporal.GetWorkflow(l.ctx, l.queue, runID).Get(l.ctx, &out); err != nil || out.Data["stage"] != "Outdated" || out.Data["ready"] != false {
				t.Fatal(out, err)
			}
		}
	}
	var status string
	var dirty bool
	if err := l.DB.QueryRowContext(l.ctx, "SELECT status,dirty FROM runs JOIN reviews ON runs.id=reviews.run_id WHERE runs.id=$1", l.queue).Scan(&status, &dirty); err != nil {
		t.Fatal(err)
	}
	t.Logf("version 2 restarted=%t status=%s dirty=%t", restarted, status, dirty)
	if dirty == restarted || (restarted && status != "completed") || (!restarted && status != "canceled") {
		t.Fatal(status, dirty)
	}
}
